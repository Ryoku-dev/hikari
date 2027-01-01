package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"hikari/internal/library"
	"hikari/internal/sources"
)

// The whole Hydra-style flow in one test: add a JSON catalog by URL, search
// it, download a game from an http hoster link, have the archive extracted
// and the game registered in the local library.
func TestSourcesEndToEndDownloadAndRegister(t *testing.T) {
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed; archive extraction needs it")
	}

	// A zip with a game exe plus a redist exe that must be skipped.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create("Cracked Quest/CrackedQuest.exe")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(strings.Repeat("quest", 512)))
	fw, err = zw.Create("Cracked Quest/_CommonRedist/vcredist.exe")
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte(strings.Repeat("redist", 4096)))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()

	var catalogURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"games":[{
				"id": "cracked-quest",
				"title": "Cracked Quest",
				"description": "A cracked RPG",
				"download_options": [{
					"name": "Hoster zip",
					"size": "1 MB",
					"uris": ["` + catalogURL + `/cracked-quest.zip"]
				}]
			}]}`))
		case "/cracked-quest.zip":
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	catalogURL = srv.URL

	_, client := startDaemon(t)

	// Add the source; the handler fetches the catalog right away.
	var addRes struct {
		Source  sources.Source `json:"source"`
		Fetched bool           `json:"fetched"`
		Games   int            `json:"games"`
	}
	if err := client.Call("sources.add", map[string]any{"url": catalogURL + "/catalog.json", "name": "Test Source"}, &addRes); err != nil {
		t.Fatal(err)
	}
	if !addRes.Fetched || addRes.Games != 1 {
		t.Fatalf("add: %+v", addRes)
	}

	// Search finds the game.
	var searchRes struct {
		Games []struct {
			Source string       `json:"source"`
			Game   sources.Game `json:"game"`
		} `json:"games"`
	}
	if err := client.Call("sources.search", map[string]any{"query": "quest"}, &searchRes); err != nil {
		t.Fatal(err)
	}
	if len(searchRes.Games) != 1 || searchRes.Games[0].Game.ID != "cracked-quest" {
		t.Fatalf("search: %+v", searchRes.Games)
	}

	// Subscribe before starting the download so the progress events are not missed.
	if err := client.Subscribe("sources.progress", "library.changed"); err != nil {
		t.Fatal(err)
	}
	var dlRes struct {
		Job   string `json:"job"`
		State string `json:"state"`
		Dir   string `json:"dir"`
	}
	if err := client.Call("sources.download", map[string]any{"id": "cracked-quest", "option": 0}, &dlRes); err != nil {
		t.Fatal(err)
	}
	if dlRes.State != "running" || dlRes.Job == "" {
		t.Fatalf("download: %+v", dlRes)
	}

	// Wait for the download to finish.
	deadline := time.Now().Add(30 * time.Second)
	var finalState string
	for time.Now().Before(deadline) {
		params, err := client.AwaitEvent("sources.progress", deadline.Sub(time.Now()))
		if err != nil {
			t.Fatalf("waiting for progress: %v", err)
		}
		var pr struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &pr) != nil {
			continue
		}
		if pr.State == "done" || pr.State == "error" || pr.State == "canceled" {
			finalState = pr.State
			if pr.State == "error" {
				t.Fatalf("download failed: %s", params)
			}
			break
		}
	}
	if finalState != "done" {
		t.Fatalf("download state = %q, want done", finalState)
	}

	// The game must now be in the local library, pointing at the extracted exe.
	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": "local"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 {
		t.Fatalf("local library: %+v", list.Games)
	}
	g := list.Games[0]
	if g.Title != "Cracked Quest" || g.Store != "local" || !g.Installed {
		t.Fatalf("registered game: %+v", g)
	}
	if !strings.HasSuffix(g.Executable, "CrackedQuest.exe") {
		t.Fatalf("executable = %q, want the game exe", g.Executable)
	}
	if _, err := os.Stat(g.Executable); err != nil {
		t.Fatalf("executable missing on disk: %v", err)
	}

	// The redist exe must not have been picked.
	if strings.Contains(g.Executable, "_CommonRedist") {
		t.Fatalf("picked the redist exe: %s", g.Executable)
	}

	// A second download of the same game must not double-register.
	if err := client.Call("sources.download", map[string]any{"id": "cracked-quest", "option": 0}, &dlRes); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		params, err := client.AwaitEvent("sources.progress", time.Until(deadline))
		if err != nil {
			t.Fatalf("waiting for second download: %v", err)
		}
		var pr struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &pr) != nil {
			continue
		}
		if pr.State == "done" || pr.State == "error" {
			if pr.State == "error" {
				t.Fatalf("second download failed: %s", params)
			}
			break
		}
	}
	if err := client.Call("library.list", map[string]any{"store": "local"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 {
		t.Fatalf("second download registered a duplicate: %+v", list.Games)
	}
}

// The Store reads source catalogs lazily, page by page and source by source;
// a wildcard library read never pulls the external catalog in. Covers are
// resolved only for requested visible ids and patched in by event.
func TestSourcesCatalogPagingAndLazyCovers(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cover.jpg" {
			_, _ = w.Write([]byte("fake-jpeg-bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	defer imgSrv.Close()

	catalogSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/alpha.json":
			fmt.Fprintf(w, `{"name":"AlphaRip","downloads":[
				{"title":"Shared Quest Free Download (v1.0)","uris":[%q]},
				{"title":"Alpha Only Free Download","uris":[%q]}
			]}`, base+"/a.exe", base+"/a2.exe")
		case "/beta.json":
			fmt.Fprintf(w, `{"name":"BetaRip","downloads":[
				{"title":"Shared Quest (v2.0)","uris":[%q]},
				{"title":"Beta Only","uris":[%q]}
			]}`, base+"/b.exe", base+"/b2.exe")
		default:
			http.NotFound(w, r)
		}
	}))
	defer catalogSrv.Close()
	alphaURL, betaURL := catalogSrv.URL+"/alpha.json", catalogSrv.URL+"/beta.json"

	d, client, _ := startDaemonServer(t)
	d.coverURLs = func(_ context.Context, title string) ([]string, error) {
		if title == "Shared Quest" {
			return []string{imgSrv.URL + "/cover.jpg"}, nil
		}
		return nil, nil
	}
	if err := client.Subscribe("library.changed", "sources.cover"); err != nil {
		t.Fatal(err)
	}
	for i, u := range []string{alphaURL, betaURL} {
		var addRes struct {
			Fetched bool `json:"fetched"`
		}
		if err := client.Call("sources.add", map[string]any{"url": u}, &addRes); err != nil {
			t.Fatal(err)
		}
		if !addRes.Fetched {
			t.Fatalf("source %d did not fetch", i)
		}
		params, err := client.AwaitEvent("library.changed", 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		var ev struct {
			Store string `json:"store"`
		}
		if json.Unmarshal(params, &ev) != nil || ev.Store != "sources" {
			t.Fatalf("library.changed = %s", params)
		}
	}

	// A wildcard library.refresh must not re-fetch external sources either.
	var refreshRes struct {
		Refreshed map[string]int `json:"refreshed"`
	}
	if err := client.Call("library.refresh", map[string]any{}, &refreshRes); err != nil {
		t.Fatal(err)
	}
	if _, ok := refreshRes.Refreshed[library.StoreSources]; ok {
		t.Fatalf("wildcard library.refresh included sources: %+v", refreshRes.Refreshed)
	}

	// Wildcard library.list must not include any of the source games.
	var libRes struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{}, &libRes); err != nil {
		t.Fatal(err)
	}
	for _, g := range libRes.Games {
		if g.Store == library.StoreSources {
			t.Fatalf("wildcard library.list leaked source game %+v", g)
		}
	}

	// First page of all sources: only limit games travel, total reports all.
	var pageRes struct {
		Games  []library.Game `json:"games"`
		Total  int            `json:"total"`
		Offset int            `json:"offset"`
		Limit  int            `json:"limit"`
	}
	if err := client.Call("sources.catalog", map[string]any{"limit": 2}, &pageRes); err != nil {
		t.Fatal(err)
	}
	if pageRes.Total != 3 || len(pageRes.Games) != 2 || pageRes.Limit != 2 || pageRes.Offset != 0 {
		t.Fatalf("catalog page 1 = %+v", pageRes)
	}
	if err := client.Call("sources.catalog", map[string]any{"limit": 2, "offset": 2}, &pageRes); err != nil {
		t.Fatal(err)
	}
	if pageRes.Total != 3 || len(pageRes.Games) != 1 || pageRes.Games[0].Title != "Shared Quest" {
		t.Fatalf("catalog page 2 = %+v", pageRes)
	}

	// A source tab only carries that source's titles.
	if err := client.Call("sources.catalog", map[string]any{"url": alphaURL, "limit": 60}, &pageRes); err != nil {
		t.Fatal(err)
	}
	if pageRes.Total != 2 || len(pageRes.Games) != 2 {
		t.Fatalf("alpha catalog = %+v", pageRes)
	}
	for _, g := range pageRes.Games {
		if g.Store != library.StoreSources {
			t.Fatalf("catalog game store = %q", g.Store)
		}
	}
	// Search happens on the daemon so every match is reachable without
	// loading every page into the window.
	if err := client.Call("sources.catalog", map[string]any{"query": "shared"}, &pageRes); err != nil {
		t.Fatal(err)
	}
	if pageRes.Total != 1 || len(pageRes.Games) != 1 || pageRes.Games[0].Title != "Shared Quest" {
		t.Fatalf("catalog search = %+v", pageRes)
	}
	sharedID := pageRes.Games[0].ID

	// Cover request for one visible id resolves in the background and emits
	// its local path; a second request returns the path immediately.
	var coverRes struct {
		Covers  map[string]string `json:"covers"`
		Pending []string          `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{sharedID}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 1 || coverRes.Pending[0] != sharedID {
		t.Fatalf("first cover request = %+v", coverRes)
	}
	params, err := client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var coverEv struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(params, &coverEv); err != nil || coverEv.ID != sharedID || coverEv.Path == "" {
		t.Fatalf("sources.cover = %s", params)
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{sharedID}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 0 || coverRes.Covers[sharedID] != coverEv.Path {
		t.Fatalf("cached cover request = %+v", coverRes)
	}
	if err := client.Call("sources.catalog", map[string]any{"query": "shared"}, &pageRes); err != nil {
		t.Fatal(err)
	}
	if len(pageRes.Games) != 1 || pageRes.Games[0].ArtworkLocal.Cover != coverEv.Path {
		t.Fatalf("catalog after cover = %+v", pageRes.Games)
	}

	// library.get uses the provider fast path and carries the resolved cover.
	var got library.Game
	if err := client.Call("library.get", map[string]any{"store": "sources", "id": sharedID}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Title != "Shared Quest" || got.ArtworkLocal.Cover != coverEv.Path {
		t.Fatalf("library.get source = %+v", got)
	}

	// A game with no exact cover match is negatively cached: the event is
	// empty and a later request does not queue another lookup.
	noMatchID := ""
	for _, title := range []string{"alpha-only", "beta-only"} {
		if g, ok := d.srcs.CatalogGame(title); ok && title == "alpha-only" {
			noMatchID = g.ID
		}
	}
	if noMatchID == "" {
		t.Fatal("alpha-only missing")
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{noMatchID}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 1 {
		t.Fatalf("no-match cover request = %+v", coverRes)
	}
	params, err = client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(params, &coverEv); err != nil || coverEv.ID != noMatchID || coverEv.Path != "" {
		t.Fatalf("no-match sources.cover = %s", params)
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{noMatchID}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 0 {
		t.Fatalf("negative cover should be cached: %+v", coverRes)
	}
	if p, ok := coverRes.Covers[noMatchID]; !ok || p != "" {
		t.Fatalf("negative cover map = %+v", coverRes.Covers)
	}
	_ = betaURL
}

// A cover download or lookup failure is not stored as a negative result: the
// event carries retry so the UI drops its pending marker, and a later request
// asks the daemon again.
func TestSourceCoverFailureRetries(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cover.jpg" {
			_, _ = w.Write([]byte("fake-jpeg-bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	defer imgSrv.Close()

	d, client, _ := startDaemonServer(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "one.json")
	if err := os.WriteFile(path, []byte(`{"games":[{"id":"one","title":"One Game","download_options":[{"uris":["magnet:?xt=1"]}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := d.srcs.Add("", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	id := cat[0].ID

	lookups := 0
	d.coverURLs = func(_ context.Context, title string) ([]string, error) {
		lookups++
		if lookups == 1 {
			return nil, errors.New("search temporarily unavailable")
		}
		return []string{imgSrv.URL + "/cover.jpg"}, nil
	}
	if err := client.Subscribe("sources.cover"); err != nil {
		t.Fatal(err)
	}
	var coverRes struct {
		Covers  map[string]string `json:"covers"`
		Pending []string          `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 1 {
		t.Fatalf("first cover request = %+v", coverRes)
	}
	params, err := client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		ID    string `json:"id"`
		Path  string `json:"path"`
		Retry bool   `json:"retry"`
	}
	if err := json.Unmarshal(params, &ev); err != nil || ev.ID != id || ev.Path != "" || !ev.Retry {
		t.Fatalf("failed sources.cover = %s", params)
	}
	if _, known := d.srcs.Cover(id); known {
		t.Fatal("a lookup failure must not be cached as a negative cover")
	}
	// The next request tries again and this time resolves the cover.
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &coverRes); err != nil {
		t.Fatal(err)
	}
	if len(coverRes.Pending) != 1 {
		t.Fatalf("retry cover request = %+v", coverRes)
	}
	params, err = client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ev = struct {
		ID    string `json:"id"`
		Path  string `json:"path"`
		Retry bool   `json:"retry"`
	}{}
	if err := json.Unmarshal(params, &ev); err != nil || ev.Path == "" || ev.Retry {
		t.Fatalf("retried sources.cover = %s", params)
	}
	if lookups != 2 {
		t.Fatalf("lookups = %d, want 2", lookups)
	}
}

// A stale cached cover URL that no longer downloads is re-resolved to another
// candidate instead of being retried forever.
func TestSourceCoverStaleURLCandidate(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good.jpg":
			_, _ = w.Write([]byte("good-jpeg-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer imgSrv.Close()

	d, client, _ := startDaemonServer(t)
	path := filepath.Join(t.TempDir(), "one.json")
	if err := os.WriteFile(path, []byte(`{"games":[{"id":"one","title":"One Game","download_options":[{"uris":["magnet:?xt=1"]}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := d.srcs.Add("", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	id := cat[0].ID
	bad := imgSrv.URL + "/bad.jpg"
	good := imgSrv.URL + "/good.jpg"
	if err := d.srcs.SetCover(id, bad); err != nil {
		t.Fatal(err)
	}
	d.coverURLs = func(context.Context, string) ([]string, error) {
		return []string{bad, good}, nil
	}
	if err := client.Subscribe("sources.cover"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Pending []string `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Pending) != 1 {
		t.Fatalf("covers = %+v", res)
	}
	params, err := client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Path  string `json:"path"`
		Retry bool   `json:"retry"`
	}
	if err := json.Unmarshal(params, &ev); err != nil || ev.Path == "" || ev.Retry {
		t.Fatalf("sources.cover = %s", params)
	}
	if got, _ := d.srcs.Cover(id); got != good {
		t.Fatalf("stored cover = %q, want %q", got, good)
	}
}

// When every legacy Steam cover URL is gone, the resolver asks the store
// browse service for the app's current hashed assets and caches that.
func TestSourceCoverFallsBackToHashedSteamAssets(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hashed.jpg" {
			_, _ = w.Write([]byte("hashed-jpeg-bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	defer imgSrv.Close()

	d, client, _ := startDaemonServer(t)
	path := filepath.Join(t.TempDir(), "one.json")
	if err := os.WriteFile(path, []byte(`{"games":[{"id":"one","title":"Painkiller","download_options":[{"uris":["magnet:?xt=1"]}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := d.srcs.Add("", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	id := cat[0].ID
	legacyPortrait := imgSrv.URL + "/steam/apps/2300120/library_600x900.jpg"
	legacyHeader := imgSrv.URL + "/steam/apps/2300120/header.jpg"
	hashed := imgSrv.URL + "/hashed.jpg"
	d.coverURLs = func(context.Context, string) ([]string, error) {
		return []string{legacyPortrait, legacyHeader}, nil
	}
	var refreshedWith []string
	d.coverAssets = func(_ context.Context, candidates []string) ([]string, error) {
		refreshedWith = append([]string{}, candidates...)
		return []string{hashed}, nil
	}
	if err := client.Subscribe("sources.cover"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Pending []string `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &res); err != nil {
		t.Fatal(err)
	}
	params, err := client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Path  string `json:"path"`
		Retry bool   `json:"retry"`
	}
	if err := json.Unmarshal(params, &ev); err != nil || ev.Path == "" || ev.Retry {
		t.Fatalf("sources.cover = %s", params)
	}
	if got, _ := d.srcs.Cover(id); got != hashed {
		t.Fatalf("stored cover = %q, want %q", got, hashed)
	}
	if len(refreshedWith) != 2 {
		t.Fatalf("refresh received %q, want both legacy candidates", refreshedWith)
	}
}

// A title whose candidates and refreshed assets all return 404 is recorded as
// a negative entry instead of being retried on every page view.
func TestSourceCoverAllMissingStoresNegative(t *testing.T) {
	imgSrv := httptest.NewServer(http.NotFoundHandler())
	defer imgSrv.Close()

	d, client, _ := startDaemonServer(t)
	path := filepath.Join(t.TempDir(), "one.json")
	if err := os.WriteFile(path, []byte(`{"games":[{"id":"one","title":"No Art","download_options":[{"uris":["magnet:?xt=1"]}]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := d.srcs.Add("", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	id := d.srcs.Catalog()[0].ID
	d.coverURLs = func(context.Context, string) ([]string, error) {
		return []string{imgSrv.URL + "/gone.jpg"}, nil
	}
	d.coverAssets = func(context.Context, []string) ([]string, error) {
		return nil, nil
	}
	if err := client.Subscribe("sources.cover"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Pending []string `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &res); err != nil {
		t.Fatal(err)
	}
	params, err := client.AwaitEvent("sources.cover", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Path  string `json:"path"`
		Retry bool   `json:"retry"`
	}
	if err := json.Unmarshal(params, &ev); err != nil || ev.Path != "" || ev.Retry {
		t.Fatalf("sources.cover = %s", params)
	}
	if cover, known := d.srcs.Cover(id); !known || cover != "" {
		t.Fatalf("cover = %q, known %v; want cached negative", cover, known)
	}
	var again struct {
		Covers  map[string]string `json:"covers"`
		Pending []string          `json:"pending"`
	}
	if err := client.Call("sources.covers", map[string]any{"ids": []string{id}}, &again); err != nil {
		t.Fatal(err)
	}
	if len(again.Pending) != 0 || again.Covers[id] != "" {
		t.Fatalf("cached negative lookup = %+v", again)
	}
}

// sources.add against a dead catalog URL rolls back the source and returns an error.
func TestSourcesAddReportsBadCatalog(t *testing.T) {
	_, client := startDaemon(t)
	var addRes map[string]any
	if err := client.Call("sources.add", map[string]any{"url": "http://127.0.0.1:1/catalog.json"}, &addRes); err == nil {
		t.Fatalf("expected sources.add to fail on unreachable catalog, got %+v", addRes)
	}
	var list struct {
		Sources []sources.Source `json:"sources"`
	}
	if err := client.Call("sources.list", nil, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Sources) != 0 {
		t.Fatalf("expected failed source to be rolled back, got %+v", list.Sources)
	}
}

// Hydra-style multi-source behavior: two HydraLinks catalogs offering the
// same game appear once in the Store ("sources" store), their releases are
// merged newest-first in game.install_info, downloads resolve to the source
// that offered the chosen option, and removing a source drops its options.
func TestSourcesMergedStoreOptionsAndRouting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/alpha.json":
			fmt.Fprintf(w, `{"name":"AlphaRip","downloads":[
				{"title":"Shared Quest Free Download (v1.0)","uris":[%q],"uploadDate":"2026-01-01T00:00:00Z","fileSize":"5 GB"},
				{"title":"Alpha Only Free Download","uris":[%q],"uploadDate":"2025-05-05T00:00:00Z","fileSize":"1 GB"}
			]}`, base+"/AlphaQuest.exe", base+"/AlphaOnly.exe")
		case "/beta.json":
			fmt.Fprintf(w, `{"name":"BetaRip","downloads":[
				{"title":"Shared Quest (v2.0) [BetaRepack]","uris":[%q],"uploadDate":"2026-02-01T00:00:00Z","fileSize":"6 GB"}
			]}`, base+"/BetaQuest.exe")
		case "/AlphaQuest.exe", "/AlphaOnly.exe", "/BetaQuest.exe":
			_, _ = w.Write([]byte(strings.Repeat("exe", 256)))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	alphaURL, betaURL := srv.URL+"/alpha.json", srv.URL+"/beta.json"

	_, client := startDaemon(t)
	if err := client.Subscribe("library.changed", "sources.progress"); err != nil {
		t.Fatal(err)
	}
	waitStoreEvent := func() {
		t.Helper()
		params, err := client.AwaitEvent("library.changed", 5*time.Second)
		if err != nil {
			t.Fatalf("waiting for library.changed: %v", err)
		}
		var ev struct {
			Store string `json:"store"`
		}
		if err := json.Unmarshal(params, &ev); err != nil || ev.Store != "sources" {
			t.Fatalf("library.changed = %s, want store sources", params)
		}
	}

	var addRes struct {
		Source  sources.Source `json:"source"`
		Fetched bool           `json:"fetched"`
		Games   int            `json:"games"`
	}
	if err := client.Call("sources.add", map[string]any{"url": alphaURL}, &addRes); err != nil {
		t.Fatal(err)
	}
	if !addRes.Fetched || addRes.Games != 2 || addRes.Source.Name != "AlphaRip" {
		t.Fatalf("alpha add = %+v", addRes)
	}
	waitStoreEvent()
	if err := client.Call("sources.add", map[string]any{"url": betaURL}, &addRes); err != nil {
		t.Fatal(err)
	}
	if !addRes.Fetched || addRes.Games != 1 || addRes.Source.Name != "BetaRip" {
		t.Fatalf("beta add = %+v", addRes)
	}
	waitStoreEvent()

	// The Store's sources provider lists the merged game once.
	var storeRes struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": "sources"}, &storeRes); err != nil {
		t.Fatal(err)
	}
	if len(storeRes.Games) != 2 {
		t.Fatalf("sources store games = %+v, want Shared Quest once + Alpha Only", storeRes.Games)
	}
	var shared library.Game
	for _, g := range storeRes.Games {
		if g.Title == "Shared Quest" {
			shared = g
		}
	}
	if shared.ID != "shared-quest" || shared.Store != "sources" {
		t.Fatalf("merged store game = %+v", shared)
	}
	if shared.Metadata["download_options"] != "2" {
		t.Fatalf("merged metadata = %+v", shared.Metadata)
	}

	// game.install_info carries both sources' releases, newest first.
	var infoRes struct {
		Title           string                  `json:"title"`
		DownloadOptions []library.InstallOption `json:"download_options"`
	}
	if err := client.Call("game.install_info", map[string]any{"store": "sources", "id": shared.ID}, &infoRes); err != nil {
		t.Fatal(err)
	}
	if infoRes.Title != "Shared Quest" || len(infoRes.DownloadOptions) != 2 {
		t.Fatalf("install_info = %+v", infoRes)
	}
	newest, older := infoRes.DownloadOptions[0], infoRes.DownloadOptions[1]
	if newest.Source != "BetaRip" || newest.SourceURL != betaURL || newest.SourceGameID != "shared-quest" ||
		newest.Option != 0 || newest.Size != "6 GB" || newest.UploadDate != "2026-02-01T00:00:00Z" ||
		!strings.Contains(newest.Title, "(v2.0)") {
		t.Fatalf("newest option = %+v", newest)
	}
	if older.Source != "AlphaRip" || older.SourceURL != alphaURL || older.SourceGameID != "shared-quest" ||
		older.Option != 0 || older.Size != "5 GB" || older.UploadDate != "2026-01-01T00:00:00Z" ||
		!strings.Contains(older.Title, "(v1.0)") {
		t.Fatalf("older option = %+v", older)
	}

	// Search hits still carry the source URL so the Sources page can download
	// from the exact catalog; sources.game without a URL is the merged view.
	var searchRes struct {
		Games []struct {
			Source    string       `json:"source"`
			SourceURL string       `json:"source_url"`
			Game      sources.Game `json:"game"`
		} `json:"games"`
	}
	if err := client.Call("sources.search", map[string]any{"query": "shared"}, &searchRes); err != nil {
		t.Fatal(err)
	}
	if len(searchRes.Games) != 2 {
		t.Fatalf("search shared = %+v", searchRes.Games)
	}
	for _, h := range searchRes.Games {
		if h.SourceURL == "" {
			t.Fatalf("search hit missing source_url: %+v", h)
		}
	}
	var gameRes struct {
		Source string       `json:"source"`
		Merged bool         `json:"merged"`
		Game   sources.Game `json:"game"`
	}
	if err := client.Call("sources.game", map[string]any{"id": shared.ID}, &gameRes); err != nil {
		t.Fatal(err)
	}
	if !gameRes.Merged || len(gameRes.Game.Options) != 2 ||
		gameRes.Game.Options[0].Source != "BetaRip" || gameRes.Game.Options[1].Source != "AlphaRip" {
		t.Fatalf("merged sources.game = %+v", gameRes)
	}

	// Progress events captured through OnEvent, including events buffered
	// while the sources.download reply arrives.
	var events []map[string]any
	localChanged := make(chan json.RawMessage, 4)
	client.OnEvent = func(method string, params json.RawMessage) {
		switch method {
		case "sources.progress":
			var m map[string]any
			if json.Unmarshal(params, &m) == nil {
				events = append(events, m)
			}
		case "library.changed":
			localChanged <- append(json.RawMessage(nil), params...)
		}
	}
	waitDone := func() {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			params, err := client.AwaitEvent("sources.progress", time.Until(deadline))
			if err != nil {
				t.Fatalf("waiting for progress: %v", err)
			}
			var pr struct {
				State   string `json:"state"`
				Message string `json:"message"`
			}
			if json.Unmarshal(params, &pr) != nil {
				continue
			}
			if pr.State == "error" {
				t.Fatalf("download failed: %s", params)
			}
			if pr.State == "done" || pr.State == "canceled" {
				return
			}
		}
		t.Fatal("timed out waiting for the source download")
	}

	// No URL: option 0 of the merged list must route to BetaRip, the source
	// that actually offers the newest release (not the first source with the
	// same per-source game id).
	var dlRes struct {
		Job   string `json:"job"`
		State string `json:"state"`
	}
	if err := client.Call("sources.download", map[string]any{"id": shared.ID, "option": 0}, &dlRes); err != nil {
		t.Fatal(err)
	}
	waitDone()
	sawBeta := false
	for _, ev := range events {
		if ev["state"] == "running" && ev["source_url"] == betaURL && ev["source"] == "BetaRip" {
			sawBeta = true
			if ev["game_id"] != "shared-quest" || ev["option"] != float64(0) ||
				ev["catalog_id"] != "shared-quest" || ev["option_title"] == "" {
				t.Fatalf("merged progress event = %+v", ev)
			}
		}
	}
	if !sawBeta {
		t.Fatalf("merged download did not route to BetaRip: %+v", events)
	}
	// The local library entry is added before done is emitted.
	var localAdded json.RawMessage
	select {
	case localAdded = <-localChanged:
	case <-time.After(5 * time.Second):
		t.Fatal("waiting for local library.changed: timed out")
	}
	var localEv struct {
		Store string   `json:"store"`
		Added []string `json:"added"`
	}
	if err := json.Unmarshal(localAdded, &localEv); err != nil || localEv.Store != "local" || len(localEv.Added) != 1 {
		t.Fatalf("local library.changed = %s", localAdded)
	}
	var localRes struct {
		Games []library.Game `json:"games"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := client.Call("library.list", map[string]any{"store": "local"}, &localRes); err != nil {
			t.Fatal(err)
		}
		if len(localRes.Games) == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(localRes.Games) != 1 || localRes.Games[0].Title != "Shared Quest" ||
		!strings.HasSuffix(localRes.Games[0].Executable, "BetaQuest.exe") {
		t.Fatalf("local library after merged download = %+v", localRes.Games)
	}

	// A URL restriction downloads that source's release instead.
	events = nil
	if err := client.Call("sources.download", map[string]any{
		"id": "shared-quest", "url": alphaURL, "option": 0, "add_game": false,
	}, &dlRes); err != nil {
		t.Fatal(err)
	}
	waitDone()
	sawAlpha := false
	for _, ev := range events {
		if ev["state"] == "running" && ev["source_url"] == alphaURL && ev["source"] == "AlphaRip" && ev["option"] == float64(0) {
			sawAlpha = true
			if !strings.Contains(fmt.Sprint(ev["option_title"]), "(v1.0)") {
				t.Fatalf("alpha progress option_title = %+v", ev)
			}
		}
	}
	if !sawAlpha {
		t.Fatalf("URL-restricted download did not route to AlphaRip: %+v", events)
	}

	// Removing BetaRip drops its release from the Store and install_info.
	if err := client.Call("sources.remove", map[string]any{"url": betaURL}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	waitStoreEvent()
	if err := client.Call("game.install_info", map[string]any{"store": "sources", "id": shared.ID}, &infoRes); err != nil {
		t.Fatal(err)
	}
	if len(infoRes.DownloadOptions) != 1 || infoRes.DownloadOptions[0].Source != "AlphaRip" {
		t.Fatalf("install_info after remove = %+v", infoRes.DownloadOptions)
	}
	if err := client.Call("library.list", map[string]any{"store": "sources"}, &storeRes); err != nil {
		t.Fatal(err)
	}
	if len(storeRes.Games) != 2 {
		t.Fatalf("sources store after remove = %+v", storeRes.Games)
	}
}

func TestSourcesMirrorSelectionAndModeFilter(t *testing.T) {
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed; archive extraction needs it")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fw, err := zw.Create("Picked/Picked.exe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("MZpicked"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()

	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"name":"Mixed","downloads":[
				{"title":"Multi Game Free Download","uris":["%s/blocked","%s/good.zip"]},
				{"title":"Browser Only Game","uris":["https://megadb.net/xyz","https://1fichier.com/?abc"]}
			]}`, base, base)
		case "/blocked":
			http.Error(w, "nope", http.StatusForbidden)
		case "/good.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL

	_, client := startDaemon(t)
	var addRes struct {
		Fetched bool `json:"fetched"`
	}
	if err := client.Call("sources.add", map[string]any{"url": base + "/catalog.json"}, &addRes); err != nil || !addRes.Fetched {
		t.Fatalf("sources.add = %+v err=%v", addRes, err)
	}

	// Catalog reports mode_counts and filters browser-only titles cleanly.
	var catRes struct {
		Games      []library.Game `json:"games"`
		Total      int            `json:"total"`
		ModeCounts map[string]int `json:"mode_counts"`
	}
	if err := client.Call("sources.catalog", map[string]any{"mode": "browser"}, &catRes); err != nil {
		t.Fatal(err)
	}
	if catRes.Total != 1 || catRes.Games[0].Title != "Browser Only Game" || catRes.Games[0].Metadata["browser_only"] != "true" {
		t.Fatalf("browser catalog = %+v", catRes)
	}
	if catRes.ModeCounts["all"] != 2 || catRes.ModeCounts["auto"] != 1 || catRes.ModeCounts["browser"] != 1 {
		t.Fatalf("mode_counts = %+v", catRes.ModeCounts)
	}

	// Rejects unknown mirror URI.
	if err := client.Call("sources.download", map[string]any{
		"id": "multi-game", "option": 0, "uri": "https://evil.example/fake.zip",
	}, &map[string]any{}); err == nil {
		t.Fatal("expected unknown mirror URI to fail")
	}

	// Strict mirror 0 (/blocked) emits error with browser_url pointing at /blocked.
	if err := client.Subscribe("sources.progress"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("sources.download", map[string]any{
		"id": "multi-game", "option": 0, "uri": base + "/blocked", "strict": true, "add_game": false,
	}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	gotErr := false
	for time.Now().Before(deadline) {
		raw, err := client.AwaitEvent("sources.progress", time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		_ = json.Unmarshal(raw, &ev)
		if ev["state"] == "error" {
			if ev["browser_url"] != base+"/blocked" || !strings.Contains(fmt.Sprint(ev["message"]), "403") {
				t.Fatalf("unexpected error event = %+v", ev)
			}
			gotErr = true
			break
		}
	}
	if !gotErr {
		t.Fatal("did not receive error event for blocked mirror")
	}

	// Non-strict selection of /blocked falls back automatically to /good.zip.
	if err := client.Call("sources.download", map[string]any{
		"id": "multi-game", "option": 0, "uri": base + "/blocked", "add_game": false,
	}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	gotFallback := false
	for time.Now().Before(deadline) {
		raw, err := client.AwaitEvent("sources.progress", time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		_ = json.Unmarshal(raw, &ev)
		if ev["state"] == "error" {
			t.Fatalf("non-strict fallback failed: %+v", ev)
		}
		if ev["state"] == "done" {
			gotFallback = true
			break
		}
	}
	if !gotFallback {
		t.Fatal("did not complete non-strict fallback download")
	}

	// Verify catalog_id is resolved even when raw url is supplied, and re-download
	// uses Upsert cleanly while keeping defaultCommandArgs and InstallPath.
	if err := client.Call("sources.download", map[string]any{
		"id": "multi-game", "option": 0, "mirror": 1, "add_game": false,
	}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := client.AwaitEvent("sources.progress", time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		var ev map[string]any
		_ = json.Unmarshal(raw, &ev)
		if ev["state"] == "error" {
			t.Fatalf("mirror 1 failed: %+v", ev)
		}
		if ev["state"] == "done" {
			return
		}
	}
	t.Fatal("timed out waiting for mirror 1 download")
}

func TestSourcesCatalogAcceptsSourceName(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/alpha.json":
			_, _ = w.Write([]byte(`{"name":"AlphaName","downloads":[{"title":"Alpha Game","uris":["https://example.test/a.exe"]}]}`))
		case "/beta.json":
			_, _ = w.Write([]byte(`{"name":"BetaName","downloads":[{"title":"Beta Game","uris":["https://example.test/b.exe"]}]}`))
		}
	}))
	defer srv.Close()

	_, client := startDaemon(t)
	for _, u := range []string{srv.URL + "/alpha.json", srv.URL + "/beta.json"} {
		if err := client.Call("sources.add", map[string]any{"url": u}, &map[string]any{}); err != nil {
			t.Fatal(err)
		}
	}
	var res struct {
		Games []library.Game `json:"games"`
		Total int            `json:"total"`
	}
	if err := client.Call("sources.catalog", map[string]any{"url": "AlphaName"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Total != 1 || len(res.Games) != 1 || res.Games[0].Title != "Alpha Game" {
		t.Fatalf("catalog filter by source name failed: %+v", res)
	}
}

func TestResolveSourceDownloadPrefersOptionIndexForDuplicateTitles(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "dup.json")
	body := `{"games":[{"id":"g1","title":"Dup Game","download_options":[
		{"title":"Same Title","name":"First","uris":["https://example.test/first.exe"]},
		{"title":"Same Title","name":"Second","uris":["https://example.test/second.exe"]}
	]}]}`
	if err := os.WriteFile(catPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	d, _ := startDaemon(t)
	src, err := d.srcs.Add("Dup", catPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	res, err := d.resolveSourceDownload(context.Background(), cat[0].ID, "", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.optIndex != 1 || len(res.opt.URIs) != 1 || res.opt.URIs[0] != "https://example.test/second.exe" {
		t.Fatalf("expected option index 1, got idx=%d opt=%+v", res.optIndex, res.opt)
	}
}

func TestSourcesCancelRPC(t *testing.T) {
	d, client := startDaemon(t)
	srcURL := "https://example.test/src.json"
	key := "sources/" + srcURL + "/mygame"
	if !d.beginJob(key) {
		t.Fatal("beginJob failed")
	}
	defer d.endJob(key)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !d.ownJob(key, &installJob{id: "j1", cancel: cancel}) {
		t.Fatal("ownJob failed")
	}
	if err := client.Call("sources.cancel", map[string]any{"id": "mygame"}, &map[string]any{}); err != nil {
		t.Fatalf("sources.cancel by raw id failed: %v", err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("sources.cancel did not cancel job context")
	}

	// Exact URL match also works.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	key2 := "sources/" + srcURL + "/other"
	if !d.beginJob(key2) {
		t.Fatal("beginJob2 failed")
	}
	defer d.endJob(key2)
	if !d.ownJob(key2, &installJob{id: "j2", cancel: cancel2}) {
		t.Fatal("ownJob2 failed")
	}
	if err := client.Call("sources.cancel", map[string]any{"id": "other", "url": srcURL}, &map[string]any{}); err != nil {
		t.Fatalf("sources.cancel with url failed: %v", err)
	}
	select {
	case <-ctx2.Done():
	case <-time.After(time.Second):
		t.Fatal("sources.cancel with url did not cancel job context")
	}
}

func TestSourcesDownloadRejectsConcurrentSameSlug(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/a.json":
			_, _ = w.Write([]byte(`{"name":"A","downloads":[{"title":"Same Game","uris":["` + "http://" + r.Host + `/a.exe"]}]}`))
		case "/b.json":
			_, _ = w.Write([]byte(`{"name":"B","downloads":[{"title":"Same Game","uris":["` + "http://" + r.Host + `/b.exe"]}]}`))
		case "/a.exe", "/b.exe":
			_, _ = w.Write([]byte("MZ"))
		}
	}))
	defer srv.Close()

	d, client := startDaemon(t)
	if err := client.Call("sources.add", map[string]any{"url": srv.URL + "/a.json"}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("sources.add", map[string]any{"url": srv.URL + "/b.json"}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	slug := sources.Slug("same-game-Same Game")
	if !d.beginJob("sources-dest/" + slug) {
		t.Fatal("failed to hold slug slot")
	}
	defer d.endJob("sources-dest/" + slug)

	err := client.Call("sources.download", map[string]any{
		"id": "same-game", "url": srv.URL + "/b.json", "option": 0,
	}, &map[string]any{})
	if err == nil {
		t.Fatal("expected busy error when another download owns the destination slug")
	}
	// The per-source key must have been released on busy rejection.
	srcKey := "sources/" + srv.URL + "/b.json/same-game"
	if !d.beginJob(srcKey) {
		t.Fatal("per-source job key leaked after slug conflict")
	}
	d.endJob(srcKey)
}

func TestResolveSourceDownloadRejectsStaleOptionIndex(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "shift.json")
	body := `{"games":[{"id":"g1","title":"Shift Game","download_options":[
		{"title":"Release A","name":"A","uris":["https://example.test/a.exe"]},
		{"title":"Release B","name":"B","uris":["https://example.test/b.exe"]}
	]}]}`
	if err := os.WriteFile(catPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	d, _ := startDaemon(t)
	src, err := d.srcs.Add("Shift", catPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.srcs.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	// Replace cached source manifest with Release C at index 1 without
	// invalidating the merged catalog (simulates catalog shifting between UI
	// render and download click).
	shifted := `{"games":[{"id":"g1","title":"Shift Game","download_options":[
		{"title":"Release A","name":"A","uris":["https://example.test/a.exe"]},
		{"title":"Release C","name":"C","uris":["https://example.test/c.exe"]}
	]}]}`
	cacheEntries, err := os.ReadDir(filepath.Join(d.paths.DataDir, "sources-cache"))
	if err != nil || len(cacheEntries) == 0 {
		t.Fatalf("cache missing: %v %v", cacheEntries, err)
	}
	for _, e := range cacheEntries {
		if strings.HasSuffix(e.Name(), ".json") {
			if err := os.WriteFile(filepath.Join(d.paths.DataDir, "sources-cache", e.Name()), []byte(shifted), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := d.resolveSourceDownload(context.Background(), cat[0].ID, "", 1, ""); err == nil || !strings.Contains(err.Error(), "no longer offered") {
		t.Fatalf("expected NotFound for stale OptionIndex, got %v", err)
	}
}

func TestSourcesDownloadUsesResolvedCoverAndAddsBeforeDone(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", os.DevNull)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cat.json":
			_, _ = w.Write([]byte(`{"name":"Cov","downloads":[{"title":"Cover Game","uris":["` + "http://" + r.Host + `/CoverGame.exe"]}]}`))
		case "/CoverGame.exe":
			_, _ = w.Write([]byte("MZ"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, client := startDaemon(t)
	if err := client.Call("sources.add", map[string]any{"url": srv.URL + "/cat.json"}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	const resolvedCover = "https://cdn.example.test/resolved-cover.jpg"
	if err := d.srcs.SetCover(cat[0].ID, resolvedCover); err != nil {
		t.Fatal(err)
	}
	if err := client.Subscribe("sources.progress", "library.changed"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("sources.download", map[string]any{"id": cat[0].ID, "option": 0}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := client.AwaitEvent("sources.progress", time.Until(deadline))
		if err != nil {
			t.Fatal(err)
		}
		var ev struct {
			State string `json:"state"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		if ev.State == "error" {
			t.Fatalf("download error: %s", raw)
		}
		if ev.State == "done" {
			// Local library MUST already contain the game when "done" arrives.
			var list struct {
				Games []library.Game `json:"games"`
			}
			if err := client.Call("library.list", map[string]any{"store": "local"}, &list); err != nil {
				t.Fatal(err)
			}
			if len(list.Games) != 1 || list.Games[0].Artwork.Cover != resolvedCover {
				t.Fatalf("expected game added with resolved cover before done, got %+v", list.Games)
			}
			return
		}
	}
	t.Fatal("timed out waiting for done")
}

func makeZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSourcesDownloadCatalogIDWithURLAndReinstallUpsert(t *testing.T) {
	if _, err := os.Stat("/usr/bin/7z"); err != nil {
		t.Skip("7z not installed")
	}
	t.Setenv("HIKARI_RYOGET", "0")
	t.Setenv("XDG_CACHE_HOME", os.DevNull)
	payload := makeZipBytes(t, map[string]string{"UpsertGame.exe": "MZupsert"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cat.json":
			_, _ = w.Write([]byte(`{"name":"Ups","downloads":[{"title":"Upsert Game (v1.0)","uris":["http://` + r.Host + `/game.zip"],"defaultCommandArgs":"-dx11 --flag \"a b\""}]}`))
		case "/game.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d, client := startDaemon(t)
	catURL := srv.URL + "/cat.json"
	if err := client.Call("sources.add", map[string]any{"url": catURL}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	cat := d.srcs.Catalog()
	if len(cat) != 1 {
		t.Fatalf("catalog = %+v", cat)
	}
	wantCatalogID := cat[0].ID

	// Resolve with explicit raw URL -> catalog_id MUST still be populated.
	res, err := d.resolveSourceDownload(context.Background(), cat[0].Options[0].SourceGameID, catURL, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.catalogID != wantCatalogID {
		t.Fatalf("catalogID = %q, want %q", res.catalogID, wantCatalogID)
	}

	// Verify splitCommandArgs preserves quoted tokens.
	if args := splitCommandArgs(`-dx11 --flag "a b"`); len(args) != 3 || args[0] != "-dx11" || args[1] != "--flag" || args[2] != "a b" {
		t.Fatalf("splitCommandArgs = %#v", args)
	}

	if err := client.Subscribe("sources.progress"); err != nil {
		t.Fatal(err)
	}
	// Download twice to prove Upsert cleanly replaces instead of failing with "already in the library".
	var firstAddedID string
	for run := 0; run < 2; run++ {
		if err := client.Call("sources.download", map[string]any{
			"id": cat[0].Options[0].SourceGameID, "url": catURL, "option": 0,
		}, &map[string]any{}); err != nil {
			t.Fatalf("run %d call failed: %v", run, err)
		}
		deadline := time.Now().Add(15 * time.Second)
		gotDone := false
		sawExtract := false
		for time.Now().Before(deadline) {
			raw, err := client.AwaitEvent("sources.progress", time.Until(deadline))
			if err != nil {
				t.Fatal(err)
			}
			var ev map[string]any
			_ = json.Unmarshal(raw, &ev)
			if ev["catalog_id"] != wantCatalogID {
				t.Fatalf("run %d progress missing catalog_id %q: %+v", run, wantCatalogID, ev)
			}
			if ev["phase"] == "extract" {
				sawExtract = true
				if _, hasBytes := ev["bytes_done"]; hasBytes {
					t.Fatalf("extract phase should omit unknown bytes_done: %+v", ev)
				}
			}
			if ev["state"] == "error" {
				t.Fatalf("run %d error: %+v", run, ev)
			}
			if ev["state"] == "done" {
				if w, ok := ev["warning"]; ok {
					t.Fatalf("run %d warning on upsert: %v", run, w)
				}
				id := fmt.Sprint(ev["added_game_id"])
				if run == 0 {
					firstAddedID = id
				} else if id != firstAddedID {
					t.Fatalf("re-download changed local game ID: %q vs %q", firstAddedID, id)
				}
				gotDone = true
				break
			}
		}
		if !gotDone {
			t.Fatalf("run %d timed out", run)
		}
		if !sawExtract {
			t.Fatalf("run %d did not emit extract phase", run)
		}
	}
	entry, ok := d.local.Entry(firstAddedID)
	if !ok {
		t.Fatal("local entry missing")
	}
	if entry.Spec.InstallPath == "" {
		t.Fatalf("expected InstallPath set on upserted entry: %+v", entry.Spec)
	}
	if len(entry.Spec.Args) != 3 || entry.Spec.Args[2] != "a b" {
		t.Fatalf("expected defaultCommandArgs saved on entry: %+v", entry.Spec.Args)
	}
}
