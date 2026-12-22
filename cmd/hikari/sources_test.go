package main

import (
	"strings"
	"testing"
)

// `sources add --json` must hit sources.add once and print the daemon's raw
// reply: a second call would try to add the same source again.
func TestSourcesAddJSONCallsOnce(t *testing.T) {
	d := startStubDaemon(t)
	out, err := captureStdout(t, func() error {
		return dispatch("sources", []string{"add", "--socket", d.path, "--name", "My Catalog", "--json", "http://example.test/catalog.json"})
	})
	if err != nil {
		t.Fatalf("sources add: %v", err)
	}
	if !strings.Contains(out, "{") {
		t.Fatalf("sources add --json printed %q, want JSON", out)
	}
	d.mu.Lock()
	calls := 0
	for _, c := range d.calls {
		if c.method == "sources.add" {
			calls++
		}
	}
	d.mu.Unlock()
	if calls != 1 {
		t.Fatalf("sources.add called %d times, want 1", calls)
	}
	call, _ := d.find("sources.add")
	if call.params["url"] != "http://example.test/catalog.json" || call.params["name"] != "My Catalog" {
		t.Fatalf("sources.add params = %v", call.params)
	}
}

func TestSourcesListJSONCallsOnce(t *testing.T) {
	d := startStubDaemon(t)
	out, err := captureStdout(t, func() error {
		return dispatch("sources", []string{"list", "--socket", d.path, "--json"})
	})
	if err != nil {
		t.Fatalf("sources list: %v", err)
	}
	if !strings.Contains(out, "{") {
		t.Fatalf("sources list --json printed %q, want JSON", out)
	}
	d.mu.Lock()
	calls := 0
	for _, c := range d.calls {
		if c.method == "sources.list" {
			calls++
		}
	}
	d.mu.Unlock()
	if calls != 1 {
		t.Fatalf("sources.list called %d times, want 1", calls)
	}
}

// Flags after the game id reach the daemon as the right fields.
func TestSourcesDownloadForwardsFlags(t *testing.T) {
	d := startStubDaemon(t)
	if err := dispatch("sources", []string{"download", "--socket", d.path, "cracked-quest", "--option", "2", "--no-add", "--url", "http://example.test/catalog.json"}); err != nil {
		t.Fatalf("sources download: %v", err)
	}
	call, ok := d.find("sources.download")
	if !ok {
		t.Fatal("sources.download was never called")
	}
	if call.params["id"] != "cracked-quest" {
		t.Fatalf("id = %v", call.params["id"])
	}
	if call.params["option"] != float64(2) {
		t.Fatalf("option = %v, want 2", call.params["option"])
	}
	if call.params["add_game"] != false {
		t.Fatalf("add_game = %v, want false", call.params["add_game"])
	}
	if call.params["url"] != "http://example.test/catalog.json" {
		t.Fatalf("url = %v", call.params["url"])
	}
}

func TestSourcesDownloadFollowFailsOnError(t *testing.T) {
	d := startStubDaemon(t)
	d.replyAfter("sources.download", `{"jsonrpc":"2.0","method":"sources.progress","params":{"state":"error","message":"hoster returned 404"}}`)
	err := dispatch("sources", []string{"download", "--socket", d.path, "cracked-quest", "--follow"})
	if err == nil {
		t.Fatal("sources download --follow returned success after the download failed")
	}
	if !strings.Contains(err.Error(), "hoster returned 404") {
		t.Fatalf("error = %v", err)
	}
}

func TestSourcesDownloadFollowDoneIsSuccess(t *testing.T) {
	d := startStubDaemon(t)
	d.replyAfter("sources.download", `{"jsonrpc":"2.0","method":"sources.progress","params":{"state":"done","percent":100}}`)
	if err := dispatch("sources", []string{"download", "--socket", d.path, "cracked-quest", "--follow"}); err != nil {
		t.Fatalf("sources download --follow done = %v, want nil", err)
	}
}

func TestHumanBytes(t *testing.T) {
	cases := []struct {
		n    int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{5 << 20, "5.0 MiB"},
		{3 << 30, "3.0 GiB"},
	}
	for _, c := range cases {
		if got := humanBytes(c.n); got != c.want {
			t.Errorf("humanBytes(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// sources show renders the merged Hydra-style option list: raw repack title,
// size, source and upload date, plus each option's URIs.
func TestSourcesShowMergedOptionsFormatted(t *testing.T) {
	d := startStubDaemon(t)
	d.replyResult("sources.game", `{"merged":true,"source":"","game":{
		"id":"shared-quest","title":"Shared Quest","download_options":[
			{"title":"Shared Quest (v2.0) [BetaRip]","name":"Shared Quest (v2.0) [BetaRip]","size":"6 GB",
			 "source":"BetaRip","upload_date":"2026-02-01T00:00:00Z","uris":["https://beta.test/quest.exe"]},
			{"title":"Shared Quest Free Download (v1.0)","name":"(v1.0)","size":"5 GB",
			 "source":"AlphaRip","upload_date":"2026-01-01T00:00:00Z","uris":["https://alpha.test/quest.exe"]}
		]}}`)
	out, err := captureStdout(t, func() error {
		return dispatch("sources", []string{"show", "--socket", d.path, "shared-quest"})
	})
	if err != nil {
		t.Fatalf("sources show: %v", err)
	}
	for _, want := range []string{
		"Shared Quest (shared-quest)",
		"sources: all sources",
		"[0] Shared Quest (v2.0) [BetaRip] (6 GB, BetaRip, 2026-02-01)",
		"    https://beta.test/quest.exe",
		"[1] Shared Quest Free Download (v1.0) (5 GB, AlphaRip, 2026-01-01)",
		"    https://alpha.test/quest.exe",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("sources show output missing %q:\n%s", want, out)
		}
	}
	call, ok := d.find("sources.game")
	if !ok || call.params["id"] != "shared-quest" || call.params["url"] != nil {
		t.Fatalf("sources.game params = %+v", call.params)
	}
}

func TestSourcesCatalogAndCovers(t *testing.T) {
	d := startStubDaemon(t)
	d.replyResult("sources.catalog", `{"games":[
		{"id":"hades","title":"Hades"}
	],"total":10029,"offset":60,"limit":60}`)
	out, err := captureStdout(t, func() error {
		return dispatch("sources", []string{"catalog", "--socket", d.path, "--url", "https://x/s.json", "--offset", "60", "--limit", "60", "hades"})
	})
	if err != nil {
		t.Fatalf("sources catalog: %v", err)
	}
	if !strings.Contains(out, "hades") || !strings.Contains(out, "of 10029") {
		t.Fatalf("catalog output:\n%s", out)
	}
	call, ok := d.find("sources.catalog")
	if !ok || call.params["query"] != "hades" || call.params["url"] != "https://x/s.json" ||
		call.params["offset"] != float64(60) || call.params["limit"] != float64(60) {
		t.Fatalf("sources.catalog params = %+v", call.params)
	}

	d2 := startStubDaemon(t)
	d2.replyResult("sources.covers", `{"covers":{"hades":"/tmp/hades.jpg"},"pending":["other"]}`)
	out, err = captureStdout(t, func() error {
		return dispatch("sources", []string{"covers", "--socket", d2.path, "hades", "other"})
	})
	if err != nil {
		t.Fatalf("sources covers: %v", err)
	}
	if !strings.Contains(out, "/tmp/hades.jpg") || !strings.Contains(out, "queued") {
		t.Fatalf("covers output:\n%s", out)
	}
	call, ok = d2.find("sources.covers")
	ids, _ := call.params["ids"].([]any)
	if !ok || len(ids) != 2 || ids[0] != "hades" || ids[1] != "other" {
		t.Fatalf("sources.covers params = %+v", call.params)
	}
}

// sources search prefers the HydraLinks raw release title over the cleaned
// label stored in name.
func TestSourcesSearchPrefersOptionTitle(t *testing.T) {
	d := startStubDaemon(t)
	d.replyResult("sources.search", `{"query":"quest","games":[{
		"source":"SteamRip","source_url":"https://hydralinks.cloud/sources/steamrip.json",
		"game":{"id":"cracked-quest","title":"Cracked Quest","download_options":[
			{"title":"Cracked Quest Free Download (v1.2)","name":"(v1.2)","size":"2 GB","uris":["magnet:?xt=1"]}
		]}}]}`)
	out, err := captureStdout(t, func() error {
		return dispatch("sources", []string{"search", "--socket", d.path, "quest"})
	})
	if err != nil {
		t.Fatalf("sources search: %v", err)
	}
	if !strings.Contains(out, "[0] Cracked Quest Free Download (v1.2) (2 GB)") {
		t.Fatalf("sources search output did not use the release title:\n%s", out)
	}
	call, ok := d.find("sources.search")
	if !ok || call.params["query"] != "quest" {
		t.Fatalf("sources.search params = %+v", call.params)
	}
}
