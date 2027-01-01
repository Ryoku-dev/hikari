package sources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseManifestShapes(t *testing.T) {
	bare := []byte(`[
		{"id": "b", "title": "Brave", "download_options": [{"uris": ["magnet:?xt=1"]}]},
		{"id": "a", "title": "Asset", "download_options": [{"uris": ["https://x/a.zip"]}]}
	]`)
	mf, err := parseManifest(bare)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 2 || mf.Games[0].Title != "Asset" || mf.Games[1].Title != "Brave" {
		t.Fatalf("bare array not parsed/sorted: %+v", mf.Games)
	}

	wrapped := []byte(`{"name": "Pack", "games": [{"title": "Only", "download_options": [{"uris": ["https://x/only.zip"]}]}]}`)
	mf, err = parseManifest(wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 1 || mf.Games[0].ID != "game-1" {
		t.Fatalf("wrapped games not parsed: %+v", mf.Games)
	}

	nested := []byte(`{"sources": [
		{"name": "s1", "games": [{"id": "x", "title": "X", "download_options": [{"uris": ["magnet:?xt=urn:btih:1"]}]}]},
		{"name": "s2", "games": [{"id": "y", "title": "Y", "download_options": [{"uris": ["https://x/y.zip"]}]}]}
	]}`)
	mf, err = parseManifest(nested)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 2 {
		t.Fatalf("nested sources not merged: %+v", mf.Games)
	}

	bom := append([]byte{0xEF, 0xBB, 0xBF}, wrapped...)
	if _, err := parseManifest(bom); err != nil {
		t.Fatalf("BOM not trimmed: %v", err)
	}

	if _, err := parseManifest([]byte(``)); err == nil {
		t.Fatal("empty manifest should fail")
	}
	if _, err := parseManifest([]byte(`{"other": 1}`)); err == nil {
		t.Fatal("manifest without games should fail")
	}
}

func TestNormalizeGamesDedupesIDs(t *testing.T) {
	mf, err := parseManifest([]byte(`[
		{"id": "dup", "title": "One", "download_options": [{"uris": ["magnet:?xt=urn:btih:1"]}]},
		{"id": "dup", "title": "Two", "download_options": [{"uris": ["magnet:?xt=urn:btih:2"]}]},
		{"id": "DUP", "title": "Three", "download_options": [{"uris": ["magnet:?xt=urn:btih:3"]}]}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, g := range mf.Games {
		if seen[g.ID] {
			t.Fatalf("duplicate id %q", g.ID)
		}
		seen[g.ID] = true
	}
}

func TestStoreAddRemoveList(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))

	src, err := store.Add("", "https://packs.example.com/games.json")
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "games" {
		t.Fatalf("fallback name = %q", src.Name)
	}
	if _, err := store.Add("", "https://packs.example.com/games.json"); err == nil {
		t.Fatal("duplicate url should fail")
	}
	if _, err := store.Add("Other", "notaurl"); err == nil {
		t.Fatal("bad url should fail")
	}

	// A fresh store reads the same file back.
	fresh := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	if err := fresh.Load(); err != nil {
		t.Fatal(err)
	}
	if len(fresh.List()) != 1 {
		t.Fatalf("persistence failed: %+v", fresh.List())
	}
	if _, ok := fresh.Get("games"); !ok {
		t.Fatal("lookup by name failed")
	}
	if _, ok := fresh.Get("https://packs.example.com/games.json"); !ok {
		t.Fatal("lookup by url failed")
	}

	if err := fresh.Remove("games"); err != nil {
		t.Fatal(err)
	}
	if len(fresh.List()) != 0 {
		t.Fatal("remove failed")
	}
	if err := fresh.Remove("games"); err == nil {
		t.Fatal("removing twice should fail")
	}
}

func TestFetchManifestHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"games": [{"id": "g1", "title": "Gone", "download_options": [{"name": "Zip", "uris": ["https://h/gone.zip"]}]}]}`))
	}))
	defer srv.Close()

	mf, err := FetchManifest(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 1 || mf.Games[0].ID != "g1" {
		t.Fatalf("unexpected manifest: %+v", mf.Games)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", 500)
	}))
	defer bad.Close()
	if _, err := FetchManifest(context.Background(), bad.URL); err == nil {
		t.Fatal("500 should fail")
	}
}

func TestStoreFetchCaches(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id": "c1", "title": "Cached", "download_options": [{"uris": ["magnet:?xt=urn:btih:c1"]}]}]`))
	}))
	defer srv.Close()

	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	src, err := store.Add("Cached Pack", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	mf, ok := store.Cached(src)
	if !ok || len(mf.Games) != 1 {
		t.Fatalf("cache miss: %+v", mf)
	}

	// A fresh store reading sources.json reports the game count from the
	// cached manifest instead of 0.
	reloaded := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	if err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	list := reloaded.List()
	if len(list) != 1 || list[0].GameCount != 1 {
		t.Fatalf("reloaded sources = %+v, want game_count 1", list)
	}
}

func TestSearch(t *testing.T) {
	mf := Manifest{Games: []Game{
		{ID: "hl2", Title: "Half-Life 2"},
		{ID: "portal", Title: "Portal"},
	}}
	if got := Search(mf, "half"); len(got) != 1 || got[0].ID != "hl2" {
		t.Fatalf("search half: %+v", got)
	}
	if got := Search(mf, "PORTAL"); len(got) != 1 {
		t.Fatalf("case-insensitive search failed: %+v", got)
	}
	if got := Search(mf, ""); len(got) != 2 {
		t.Fatalf("empty query should return all: %+v", got)
	}
	if got := Search(mf, "zzz"); len(got) != 0 {
		t.Fatalf("no match: %+v", got)
	}
}

func TestParseHydraLinksManifest(t *testing.T) {
	data := []byte(`{
		"name": "DemoRip",
		"downloads": [
			{"title": "Test Game Free Download (v1.2)", "uris": ["magnet:?xt=1"], "uploadDate": "2026-01-02T00:00:00Z", "fileSize": "10 GB"},
			{"title": "Test Game Free Download (v1.3)", "uris": ["magnet:?xt=2"], "uploadDate": "2026-03-02T00:00:00Z", "fileSize": "11 GB"},
			{"title": "Other Game [DODI Repack]", "uris": ["https://h/other.zip"], "uploadDate": "2025-05-05", "uriGroups": [["https://mirror/a.zip"]]}
		]
	}`)
	mf, err := parseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if mf.Name != "DemoRip" || len(mf.Games) != 2 {
		t.Fatalf("manifest = %+v, want name DemoRip and 2 games", mf)
	}
	var testGame, other *Game
	for i := range mf.Games {
		switch mf.Games[i].Title {
		case "Test Game":
			testGame = &mf.Games[i]
		case "Other Game":
			other = &mf.Games[i]
		}
	}
	if testGame == nil || other == nil {
		t.Fatalf("games = %+v, want Test Game and Other Game", mf.Games)
	}
	if len(testGame.Options) != 2 {
		t.Fatalf("Test Game options = %+v, want 2 releases grouped", testGame.Options)
	}
	if testGame.Options[0].Size != "11 GB" || testGame.Options[0].Title != "Test Game Free Download (v1.3)" {
		t.Fatalf("first option should be the newest release with raw title/size: %+v", testGame.Options[0])
	}
	if len(other.Options) != 1 || len(other.Options[0].URIs) != 1 || other.Options[0].URIs[0] != "https://h/other.zip" {
		t.Fatalf("Other Game options = %+v", other.Options)
	}
	if len(other.Options[0].URIGroups) != 1 || other.Options[0].URIGroups[0][0] != "https://mirror/a.zip" {
		t.Fatalf("uriGroups not preserved: %+v", other.Options[0].URIGroups)
	}
}

func TestCleanTitle(t *testing.T) {
	cases := []struct {
		raw        string
		aggressive bool
		want       string
	}{
		{"Hollow Knight: Silksong Free Download (v1.0.2)", false, "Hollow Knight: Silksong"},
		{"VOID/BREAKER Free Downoad (v0.10.10)", false, "VOID/BREAKER"},
		{"11-11 Memories Retold [v 1.0 + DLC+ MULTi9] - [DODI Repack]", false, "11-11 Memories Retold"},
		{"A Plague Tale: Innocence [DLC + MULTi11] – [DODI Repack]", false, "A Plague Tale: Innocence"},
		{"1428: Shadows over Silesia – Deluxe Edition, v1.2.23 + 3 DLCs/Bonuses", false, "1428: Shadows over Silesia – Deluxe Edition"},
		{"1428: Shadows over Silesia v1.1.34+2DLC", false, "1428: Shadows over Silesia"},
		{"1000 Deaths (Thousand Deaths) – v1.0.5.20250809", false, "1000 Deaths (Thousand Deaths)"},
		{"11F + Windows 7 Fix", false, "11F"},
		{"Call of Duty: Modern Warfare III Free Download [v10.4 (Campaign) | v10.24 (Zombies/Multiplayer with Bots)]", false, "Call of Duty: Modern Warfare III"},
		{"Cyberpunk 2077 Build 23102026Версия модификации:  0.2.2-beta", true, "Cyberpunk 2077"},
		{"63 Days 11237", true, "63 Days"},
		{"20XX 1.42.12.b0", true, "20XX"},
		{"Finals Week 2810_12_2.3", true, "Finals Week"},
		{"7 Days To Die 1.0.b333", true, "7 Days To Die"},
		{"Meltdown Crew 192", true, "Meltdown Crew"},
	}
	for _, tc := range cases {
		got, _ := cleanTitle(tc.raw, tc.aggressive)
		if got != tc.want {
			t.Errorf("cleanTitle(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
	if key := titleKey("Hollow Knight: Silksong – Deluxe Edition"); key != titleKey("Hollow Knight Silksong") {
		t.Errorf("titleKey should merge edition tails: %q vs %q", key, titleKey("Hollow Knight Silksong"))
	}
	if key := titleKey("Castlevania: Belmont’s Curse – Midnight Edition"); key != titleKey("Castlevania Belmonts Curse") {
		t.Errorf("titleKey should fold accents/punctuation: %q", key)
	}
}

func writeCatalog(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Two sources offering the same game must merge into one Store entry whose
// download options come from both sources, newest first, and removing a
// source must drop its options from the cached catalogue.
func TestCatalogMergesSourcesLikeHydra(t *testing.T) {
	dir := t.TempDir()
	alpha := writeCatalog(t, dir, "alpha.json", `{
		"name": "AlphaRip",
		"downloads": [
			{"title": "Shared Quest Free Download (v1.0)", "uris": ["magnet:?xt=alpha"], "uploadDate": "2026-01-01T00:00:00Z", "fileSize": "5 GB"},
			{"title": "Alpha Only Free Download", "uris": ["magnet:?xt=only"], "uploadDate": "2025-01-01T00:00:00Z"}
		]
	}`)
	beta := writeCatalog(t, dir, "beta.json", `{
		"name": "BetaRip",
		"downloads": [
			{"title": "Shared Quest (v2.0) [Beta Repack]", "uris": ["magnet:?xt=beta"], "uploadDate": "2026-02-01T00:00:00Z", "fileSize": "6 GB"}
		]
	}`)

	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	a, err := store.Add("", alpha)
	if err != nil {
		t.Fatal(err)
	}
	b, err := store.Add("", beta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), b); err != nil {
		t.Fatal(err)
	}

	// Auto-named sources adopt the catalog's own name.
	list := store.List()
	if len(list) != 2 || list[0].Name != "AlphaRip" || list[0].GameCount != 2 || list[1].Name != "BetaRip" || list[1].GameCount != 1 {
		t.Fatalf("sources after fetch = %+v", list)
	}

	cat := store.Catalog()
	if len(cat) != 2 {
		t.Fatalf("catalog = %d games, want 2 merged: %+v", len(cat), cat)
	}
	var shared *Game
	for i := range cat {
		if cat[i].Title == "Shared Quest" {
			shared = &cat[i]
		}
	}
	if shared == nil {
		t.Fatalf("Shared Quest missing from merged catalog: %+v", cat)
	}
	if len(shared.Options) != 2 {
		t.Fatalf("Shared Quest options = %+v, want both sources", shared.Options)
	}
	newest, older := shared.Options[0], shared.Options[1]
	if newest.Source != "BetaRip" || newest.SourceURL != beta || newest.SourceGameID != "shared-quest" || newest.OptionIndex != 0 {
		t.Fatalf("newest option metadata = %+v", newest)
	}
	if older.Source != "AlphaRip" || older.SourceURL != alpha || older.SourceGameID != "shared-quest" || older.Size != "5 GB" {
		t.Fatalf("older option metadata = %+v", older)
	}
	if newest.URIs[0] != "magnet:?xt=beta" || older.URIs[0] != "magnet:?xt=alpha" {
		t.Fatalf("option uris = %+v / %+v", newest.URIs, older.URIs)
	}
	if got, ok := store.CatalogGame(shared.ID); !ok || got.Title != "Shared Quest" || len(got.Options) != 2 {
		t.Fatalf("CatalogGame(%q) = %+v, %v", shared.ID, got, ok)
	}
	if again := store.Catalog(); len(again) != 2 || again[0].ID != cat[0].ID || again[1].ID != cat[1].ID {
		t.Fatalf("catalog not stable/cached: %+v vs %+v", again, cat)
	}

	if err := store.Remove(beta); err != nil {
		t.Fatal(err)
	}
	after := store.Catalog()
	shared = nil
	for i := range after {
		if after[i].Title == "Shared Quest" {
			shared = &after[i]
		}
	}
	if shared == nil || len(shared.Options) != 1 || shared.Options[0].Source != "AlphaRip" {
		t.Fatalf("after remove, Shared Quest = %+v", shared)
	}
	if _, ok := store.CatalogGame("shared-quest"); !ok {
		t.Fatal("merged game id should stay stable after remove")
	}
}

func TestFetchKeepsCustomSourceName(t *testing.T) {
	dir := t.TempDir()
	path := writeCatalog(t, dir, "custom.json", `{"name": "Catalog Name", "downloads": [{"title": "One", "uris": ["magnet:?xt=1"]}]}`)
	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	src, err := store.Add("My Custom", path)
	if err != nil {
		t.Fatal(err)
	}
	mf, err := store.Fetch(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if mf.Name != "My Custom" || store.List()[0].Name != "My Custom" {
		t.Fatalf("custom source name overwritten: %q / %+v", mf.Name, store.List())
	}
}

// The Store tabs page through the merged catalogue one source at a time and
// search on the daemon, so no client ever asks for ten thousand games at once.
func TestCatalogPageBySourceAndQuery(t *testing.T) {
	dir := t.TempDir()
	alpha := writeCatalog(t, dir, "alpha.json", `{"name":"AlphaRip","downloads":[
		{"title":"Shared Quest Free Download (v1.0)","uris":["magnet:?xt=alpha"]},
		{"title":"Alpha Only Free Download","uris":["magnet:?xt=alphaonly"]}
	]}`)
	beta := writeCatalog(t, dir, "beta.json", `{"name":"BetaRip","downloads":[
		{"title":"Shared Quest (v2.0)","uris":["magnet:?xt=beta"]},
		{"title":"Beta Only","uris":["magnet:?xt=betaonly"]}
	]}`)
	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	a, _ := store.Add("", alpha)
	b, _ := store.Add("", beta)
	if _, err := store.Fetch(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), b); err != nil {
		t.Fatal(err)
	}

	all, total := store.CatalogPage("", "", 0, 2)
	if total != 3 || len(all) != 2 || all[0].Title != "Alpha Only" || all[1].Title != "Beta Only" {
		t.Fatalf("all page 1 = %+v total %d", all, total)
	}
	next, total := store.CatalogPage("", "", 2, 2)
	if total != 3 || len(next) != 1 || next[0].Title != "Shared Quest" {
		t.Fatalf("all page 2 = %+v total %d", next, total)
	}

	// Each source tab only lists the titles that source offers.
	alphaPage, alphaTotal := store.CatalogPage("", a.URL, 0, 60)
	if alphaTotal != 2 || len(alphaPage) != 2 {
		t.Fatalf("alpha tab = %+v total %d", alphaPage, alphaTotal)
	}
	for _, g := range alphaPage {
		if !gameHasSource(g, a.URL) {
			t.Fatalf("alpha tab leaked a game it does not offer: %+v", g)
		}
	}
	betaPage, betaTotal := store.CatalogPage("", b.URL, 0, 60)
	if betaTotal != 2 || len(betaPage) != 2 {
		t.Fatalf("beta tab = %+v total %d", betaPage, betaTotal)
	}

	found, foundTotal := store.CatalogPage("shared", "", 0, 60)
	if foundTotal != 1 || len(found) != 1 || found[0].Title != "Shared Quest" || len(found[0].Options) != 2 {
		t.Fatalf("search page = %+v total %d", found, foundTotal)
	}
	if none, noneTotal := store.CatalogPage("zzz", "", 0, 60); noneTotal != 0 || len(none) != 0 {
		t.Fatalf("empty search = %+v total %d", none, noneTotal)
	}
}

func TestCoverCachePersistsAndOverlaysCatalog(t *testing.T) {
	dir := t.TempDir()
	path := writeCatalog(t, dir, "one.json", `{"name":"Rip","downloads":[
		{"title":"Hades Free Download","uris":["magnet:?xt=1"]},
		{"title":"No Cover Game","uris":["magnet:?xt=2"]}
	]}`)
	cfg, data := filepath.Join(dir, "config"), filepath.Join(dir, "data")
	store := NewStore(cfg, data)
	src, _ := store.Add("", path)
	if _, err := store.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	cat := store.Catalog()
	if len(cat) != 2 {
		t.Fatalf("catalog = %+v", cat)
	}
	var hades, noCover string
	for _, g := range cat {
		if g.Title == "Hades" {
			hades = g.ID
		} else {
			noCover = g.ID
		}
	}
	if _, known := store.Cover(hades); known {
		t.Fatal("cover should be unknown before lookup")
	}
	const cover = "https://cdn.example.test/hades.jpg"
	if err := store.SetCover(hades, cover); err != nil {
		t.Fatal(err)
	}
	if err := store.SetCover(noCover, ""); err != nil {
		t.Fatal(err)
	}
	if got, ok := store.CatalogGame(hades); !ok || got.Cover != cover {
		t.Fatalf("CatalogGame cover = %+v %v", got, ok)
	}
	page, _ := store.CatalogPage("", "", 0, 1)
	if len(page) != 1 || page[0].ID != hades || page[0].Cover != cover {
		t.Fatalf("CatalogPage cover overlay = %+v", page)
	}

	// A fresh daemon reads the same resolved covers and negative result.
	fresh := NewStore(cfg, data)
	if err := fresh.Load(); err != nil {
		t.Fatal(err)
	}
	if got, ok := fresh.Cover(hades); !ok || got != cover {
		t.Fatalf("persisted cover = %q %v", got, ok)
	}
	if got, ok := fresh.Cover(noCover); !ok || got != "" {
		t.Fatalf("persisted negative cover = %q %v", got, ok)
	}
	got, ok := fresh.CatalogGame(hades)
	if !ok || got.Cover != cover {
		t.Fatalf("fresh CatalogGame cover = %+v %v", got, ok)
	}
}

func TestCoverNegativeCacheRetriesAfterTTLAndLegacy(t *testing.T) {
	dir := t.TempDir()
	cfg, data := filepath.Join(dir, "config"), filepath.Join(dir, "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	// An old cache file stored bare strings and no check timestamp. A bare
	// empty string must be treated as stale so upgrades retry those titles.
	legacy := map[string]any{
		"old-empty": "",
		"old-cover": "https://cdn.example.test/old.jpg",
	}
	raw, _ := json.Marshal(legacy)
	coversPath := filepath.Join(data, "source-covers.json")
	if err := os.WriteFile(coversPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	store := NewStore(cfg, data)
	if got, known := store.Cover("old-cover"); !known || got != legacy["old-cover"] {
		t.Fatalf("legacy cover = %q %v", got, known)
	}
	if got, known := store.Cover("old-empty"); known || got != "" {
		t.Fatalf("legacy empty negative must be retried: %q %v", got, known)
	}
	// A fresh negative with a timestamp is trusted until the TTL passes.
	if err := store.SetCover("fresh-empty", ""); err != nil {
		t.Fatal(err)
	}
	fresh := NewStore(cfg, data)
	if got, known := fresh.Cover("fresh-empty"); !known || got != "" {
		t.Fatalf("fresh negative = %q %v", got, known)
	}
	// Rewrite it as expired; a new daemon must retry it.
	expired := map[string]map[string]any{
		"fresh-empty": {"checked": time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339Nano)},
	}
	raw, _ = json.Marshal(expired)
	if err := os.WriteFile(coversPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	again := NewStore(cfg, data)
	if got, known := again.Cover("fresh-empty"); known || got != "" {
		t.Fatalf("expired negative must be retried: %q %v", got, known)
	}
	if err := again.SetCover("fresh-empty", ""); err != nil {
		t.Fatal(err)
	}
	// SetCover rewrites a stale negative with a fresh timestamp.
	reopened := NewStore(cfg, data)
	if got, known := reopened.Cover("fresh-empty"); !known || got != "" {
		t.Fatalf("refreshed negative = %q %v", got, known)
	}
}

func TestStoreLocalFileSource(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "local.json")
	data, _ := json.Marshal([]Game{{ID: "l1", Title: "Local One", Options: []DownloadOption{{URIs: []string{"https://x/l1.zip"}}}}})
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	mf, err := FetchManifest(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 1 {
		t.Fatalf("local fetch failed: %+v", mf.Games)
	}
}

func TestFiltersGamesWithoutValidDownloads(t *testing.T) {
	raw := []byte(`{"games":[
		{"id":"empty","title":"No Opts","download_options":[]},
		{"id":"bad","title":"Bad URIs","download_options":[{"uris":["","javascript:alert(1)","ftp://x/a","magnet:"]}]},
		{"id":"good","title":"Good","download_options":[
			{"uris":["javascript:bad"]},
			{"uris":["https://pixeldrain.com/u/abc123","https://bzzhr.to/xyz"]}
		]}
	]}`)
	mf, err := parseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 1 || mf.Games[0].ID != "good" {
		t.Fatalf("expected only valid game 'good', got %+v", mf.Games)
	}
	if len(mf.Games[0].Options) != 1 || len(mf.Games[0].Options[0].Mirrors) != 2 {
		t.Fatalf("expected 1 valid option with 2 mirrors, got %+v", mf.Games[0].Options)
	}

	// Legacy cached manifests with empty games must also be filtered by buildCatalog.
	cat := buildCatalog([]Source{{Name: "Legacy", URL: "https://legacy.test/c.json"}}, func(Source) (Manifest, bool) {
		return Manifest{Games: []Game{
			{ID: "ghost", Title: "Ghost Game"},
			{ID: "real", Title: "Real Game", Options: []DownloadOption{{URIs: []string{"magnet:?xt=urn:btih:ok"}}}},
		}}, true
	})
	if len(cat) != 1 || cat[0].Title != "Real Game" {
		t.Fatalf("buildCatalog leaked empty game: %+v", cat)
	}
}

func TestCatalogPageFilteredModes(t *testing.T) {
	dir := t.TempDir()
	path := writeCatalog(t, dir, "modes.json", `{"name":"Mix","downloads":[
		{"title":"Torrent Game","uris":["magnet:?xt=urn:btih:1"]},
		{"title":"API Game","uris":["https://gofile.io/d/abc"]},
		{"title":"Browser Game","uris":["https://megadb.net/a","https://datanodes.to/b"]},
		{"title":"Hybrid Game","uris":["magnet:?xt=urn:btih:2","https://pixeldrain.com/u/p1"]}
	]}`)
	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	src, _ := store.Add("", path)
	if _, err := store.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	_, total, counts := store.CatalogPageFiltered("", "", "all", 0, 60)
	if total != 4 || counts["auto"] != 3 || counts["torrent"] != 2 || counts["direct"] != 2 || counts["browser"] != 1 {
		t.Fatalf("mode counts mismatch: total=%d counts=%+v", total, counts)
	}
	browser, btotal, _ := store.CatalogPageFiltered("", "", "browser", 0, 60)
	if btotal != 1 || browser[0].Title != "Browser Game" {
		t.Fatalf("browser filter = %+v total %d", browser, btotal)
	}
	auto, atotal, _ := store.CatalogPageFiltered("", "", "auto", 0, 60)
	if atotal != 3 || len(auto) != 3 {
		t.Fatalf("auto filter = %+v total %d", auto, atotal)
	}
}

func TestStoreAddRemoveDoNotMutateOnWriteFailure(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	data := filepath.Join(dir, "data")
	store := NewStore(cfg, data)
	src, err := store.Add("Good", "https://packs.example.com/good.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(store.cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.cachePath(src), []byte(`[]`), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replace sources.json with a directory so atomicfile.Write fails.
	if err := os.Remove(store.path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(store.path, 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Add("Bad", "https://packs.example.com/bad.json"); err == nil {
		t.Fatal("expected Add to fail when writeList fails")
	}
	if got := store.List(); len(got) != 1 || got[0].URL != src.URL {
		t.Fatalf("failed Add mutated in-memory list: %+v", got)
	}

	if err := store.Remove(src.URL); err == nil {
		t.Fatal("expected Remove to fail when writeList fails")
	}
	if got := store.List(); len(got) != 1 || got[0].URL != src.URL {
		t.Fatalf("failed Remove mutated in-memory list: %+v", got)
	}
	if _, err := os.Stat(store.cachePath(src)); err != nil {
		t.Fatalf("failed Remove deleted cache file: %v", err)
	}
}

func TestFetchManifestRejectsOversizedCatalog(t *testing.T) {
	orig := maxManifestBytes
	maxManifestBytes = 64
	t.Cleanup(func() { maxManifestBytes = orig })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"games":[{"id":"a","title":"` + strings.Repeat("x", 100) + `"}]}`))
	}))
	defer srv.Close()

	if _, err := FetchManifest(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversized manifest error, got %v", err)
	}
}

func TestStoreFetchReturnsCacheWriteErrorAndKeepsCatalog(t *testing.T) {
	dir := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":"g1","title":"One","download_options":[{"uris":["magnet:?xt=urn:btih:1"]}]}]`))
	}))
	defer srv.Close()

	store := NewStore(filepath.Join(dir, "config"), filepath.Join(dir, "data"))
	src, err := store.Add("Pack", srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), src); err != nil {
		t.Fatal(err)
	}
	if got := store.Catalog(); len(got) != 1 {
		t.Fatalf("expected 1 cached game, got %+v", got)
	}
	// Make the cache path a directory so atomicfile.Write fails.
	cp := store.cachePath(src)
	if err := os.Remove(cp); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cp, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Fetch(context.Background(), src); err == nil {
		t.Fatal("expected Fetch to return cache write error")
	}
	// Catalog must not have been invalidated when the cache write failed.
	store.mu.Lock()
	ready := store.catalogReady
	store.mu.Unlock()
	if !ready {
		t.Fatal("Fetch invalidated catalog cache despite cache write failure")
	}
}

func TestGamesFromHydraLinksNonASCIIUniqueKeys(t *testing.T) {
	data := []byte(`{
		"name": "JP",
		"downloads": [
			{"title": "ドラゴンボール", "uris": ["magnet:?xt=urn:btih:1"]},
			{"title": "ファイナルファンタジー", "uris": ["magnet:?xt=urn:btih:2"]}
		]
	}`)
	mf, err := parseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(mf.Games) != 2 {
		t.Fatalf("non-ASCII games collapsed into %d entry: %+v", len(mf.Games), mf.Games)
	}
	if mf.Games[0].ID == mf.Games[1].ID {
		t.Fatalf("non-ASCII games share ID %q", mf.Games[0].ID)
	}
}

func TestCleanURIsDecodesHTMLEntitiesAndHydraFields(t *testing.T) {
	data := []byte(`{
		"name": "HydraPack",
		"downloads": [
			{
				"title": "Action Game (2024)",
				"uris": ["magnet:?xt=urn:btih:abc&#038;dn=Action"],
				"filePassword": "pw123",
				"defaultCommandArgs": "-dx11 -windowed",
				"tags": ["repack", "multi"],
				"shop": "steam",
				"objectId": "99999"
			}
		]
	}`)
	mf, err := parseManifest(data)
	if err != nil {
		t.Fatal(err)
	}
	opt := mf.Games[0].Options[0]
	if opt.URIs[0] != "magnet:?xt=urn:btih:abc&dn=Action" {
		t.Fatalf("HTML entities not decoded: %q", opt.URIs[0])
	}
	if opt.FilePassword != "pw123" || opt.DefaultCommandArgs != "-dx11 -windowed" || len(opt.Tags) != 2 || opt.Shop != "steam" || opt.ObjectID != "99999" {
		t.Fatalf("extended HydraLinks fields missing: %+v", opt)
	}
}

func TestValidateLocationNormalizationAndTitleYears(t *testing.T) {
	got, err := validateLocation("https://github.com/owner/repo/blob/main/sources.json?utm_source=x&fbclid=1&keep=yes#frag")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://raw.githubusercontent.com/owner/repo/main/sources.json?keep=yes" {
		t.Fatalf("normalized github url = %q", got)
	}

	got2, err := validateLocation("https://example.com/feed.json/?gclid=1&si=2&ref=3&ref_src=4")
	if err != nil {
		t.Fatal(err)
	}
	if got2 != "https://example.com/feed.json" {
		t.Fatalf("normalized tracking url = %q", got2)
	}

	if titleKey("Resident Evil 4 (2005)") == titleKey("Resident Evil 4 (2023)") {
		t.Fatalf("release years should NOT collapse together: %q", titleKey("Resident Evil 4 (2005)"))
	}
	if titleKey("Game (v1.2)") != titleKey("Game [FitGirl Repack]") {
		t.Fatalf("edition/repack tags should still strip: %q vs %q", titleKey("Game (v1.2)"), titleKey("Game [FitGirl Repack]"))
	}
}

func TestFetchManifestSendsUAAndLimitsLocalFile(t *testing.T) {
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`[{"id":"g1","title":"One","download_options":[{"uris":["https://x/1.zip"]}]}]`))
	}))
	defer srv.Close()
	if _, err := FetchManifest(context.Background(), srv.URL); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotUA, "Mozilla/5.0") {
		t.Fatalf("FetchManifest did not send browser UA: %q", gotUA)
	}

	orig := maxManifestBytes
	maxManifestBytes = 32
	t.Cleanup(func() { maxManifestBytes = orig })
	local := filepath.Join(t.TempDir(), "big.json")
	if err := os.WriteFile(local, []byte(`{"games":[{"title":"`+strings.Repeat("x", 100)+`"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchManifest(context.Background(), local); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected oversized local manifest error, got %v", err)
	}
}
