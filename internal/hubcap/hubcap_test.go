package hubcap

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const testKey = "smm_" + "0123456789abcdef"

func testLua() string {
	return `-- 1091500's Lua and Manifest Created by Hubcap Manifest
-- Cyberpunk 2077
addappid(1091500, 1, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
setManifestid(1091501, "8257246828900712620", 100)
setManifestid(1091502, "4322679916578826653", 200)
`
}

func testZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("1091500.lua")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(testLua())); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"1091501_8257246828900712620.manifest", "1091502_4322679916578826653.manifest"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("manifest-bytes-" + name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestServer(t *testing.T, zipBytes []byte) (*httptest.Server, *[]string) {
	t.Helper()
	var authHeaders []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		switch {
		case r.URL.Path == "/api/v1/library":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success", "total_count": 178846, "limit": 2,
				"games": []map[string]any{
					{"game_id": "1091500", "game_name": "Cyberpunk 2077", "header_image": "https://cdn.test/1091500.jpg", "manifest_available": true, "app_type": "game"},
					{"game_id": "1245620", "game_name": "ELDEN RING", "header_image": "https://cdn.test/1245620.jpg", "manifest_available": true, "app_type": "game"},
				},
			})
		case r.URL.Path == "/api/v1/manifest/1091500/contents":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"app_id": "1091500", "zip_exists": true, "manifest_count": 2, "file_size": len(zipBytes),
				"manifests": []map[string]string{
					{"depot_id": "1091501", "manifest_id": "8257246828900712620", "filename": "1091501_8257246828900712620.manifest"},
				},
			})
		case r.URL.Path == "/api/v1/manifest/1091500":
			if r.URL.Query().Get("content") != "" && r.URL.Query().Get("content") != "basegame" {
				http.Error(w, "bad content filter", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Length", strconv.Itoa(len(zipBytes)))
			_, _ = w.Write(zipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &authHeaders
}

func TestClientSearchContentsAndDownload(t *testing.T) {
	zipBytes := testZip(t)
	srv, auth := newTestServer(t, zipBytes)
	c := New(testKey)
	c.BaseURL = srv.URL

	games, total, err := c.Search(context.Background(), SearchParams{Query: "Cyberpunk", SortBy: "popular", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 178846 || len(games) != 2 || games[0].GameID != "1091500" {
		t.Fatalf("unexpected search result: total=%d games=%+v", total, games)
	}

	contents, err := c.Contents(context.Background(), "1091500")
	if err != nil {
		t.Fatal(err)
	}
	if !contents.ZipExists || contents.ManifestCount != 2 || len(contents.Manifests) != 1 {
		t.Fatalf("unexpected contents: %+v", contents)
	}

	var buf bytes.Buffer
	var lastDone, lastTotal int64
	if err := c.Download(context.Background(), "1091500", "basegame", &buf, func(done, total int64) {
		lastDone, lastTotal = done, total
	}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf.Bytes(), zipBytes) || lastDone != int64(len(zipBytes)) || lastTotal != lastDone {
		t.Fatalf("download mismatch: got %d bytes, progress %d/%d", buf.Len(), lastDone, lastTotal)
	}
	if len(*auth) == 0 {
		t.Fatal("no authenticated requests were sent")
	}
}

func TestClientRejectsBadKeyAndContent(t *testing.T) {
	zipBytes := testZip(t)
	srv, _ := newTestServer(t, zipBytes)
	c := New("bad-key")
	c.BaseURL = srv.URL
	if _, _, err := c.Search(context.Background(), SearchParams{}); err == nil || !strings.Contains(err.Error(), "API key rejected") {
		t.Fatalf("expected key rejection, got %v", err)
	}
	c.Key = testKey
	var buf bytes.Buffer
	if err := c.Download(context.Background(), "1091500", "evil", &buf, nil); err == nil {
		t.Fatal("expected content filter validation error")
	}
}

func TestInstallPublishesManifestLayoutAndUninstalls(t *testing.T) {
	zipBytes := testZip(t)
	srv, _ := newTestServer(t, zipBytes)
	c := New(testKey)
	c.BaseURL = srv.URL

	home := t.TempDir()
	t.Setenv("HOME", home)
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	slsDir := filepath.Join(home, ".config", "SLSsteam")
	opts := InstallOptions{SteamRoot: steamRoot, SLSDir: slsDir}

	res, err := Install(context.Background(), c, "1091500", opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.ManifestCount != 2 || res.LuaPath != filepath.Join(steamRoot, "config", "stplug-in", "1091500.lua") {
		t.Fatalf("unexpected install result: %+v", res)
	}
	lua, err := os.ReadFile(res.LuaPath)
	if err != nil || !strings.Contains(string(lua), "addappid(1091500") {
		t.Fatalf("lua not published: %v", err)
	}
	manifest, err := os.ReadFile(filepath.Join(slsDir, "manifests", "1091501_8257246828900712620.manifest"))
	if err != nil || !strings.Contains(string(manifest), "manifest-bytes") {
		t.Fatalf("manifest not published: %v", err)
	}
	pin, err := os.ReadFile(filepath.Join(slsDir, "manifests", ".preferred_1091501"))
	if err != nil || strings.TrimSpace(string(pin)) != "8257246828900712620" {
		t.Fatalf("preferred pin not published: %q %v", pin, err)
	}
	cfg, err := os.ReadFile(filepath.Join(slsDir, "config.yaml"))
	if err != nil || !strings.Contains(string(cfg), "ManifestPins:") || !strings.Contains(string(cfg), `1091501: "8257246828900712620"`) {
		t.Fatalf("config.yaml pin missing: %q %v", cfg, err)
	}

	// reinstall must replace the block, not stack another one
	if _, err := Install(context.Background(), c, "1091500", opts); err != nil {
		t.Fatal(err)
	}
	cfg, _ = os.ReadFile(filepath.Join(slsDir, "config.yaml"))
	if strings.Count(string(cfg), "ManifestPins:") != 1 || strings.Count(string(cfg), "  1091500:") != 1 {
		t.Fatalf("reinstall duplicated ManifestPins block:\n%s", cfg)
	}

	if err := Uninstall("1091500", opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(res.LuaPath); !os.IsNotExist(err) {
		t.Fatal("lua still present after uninstall")
	}
	cfg, _ = os.ReadFile(filepath.Join(slsDir, "config.yaml"))
	if strings.Contains(string(cfg), "1091500:") {
		t.Fatalf("ManifestPins block left after uninstall:\n%s", cfg)
	}
}

func TestUninstallKeepsPreferredPinStillUsedByAnotherLua(t *testing.T) {
	home := t.TempDir()
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	stplug := filepath.Join(steamRoot, "config", "stplug-in")
	if err := os.MkdirAll(stplug, 0o755); err != nil {
		t.Fatal(err)
	}
	slsDir := filepath.Join(home, ".config", "SLSsteam")
	manifestDir := filepath.Join(slsDir, "manifests")
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stplug, "1091500.lua"), []byte(testLua()), 0o644); err != nil {
		t.Fatal(err)
	}
	// second app shares depot 1091501 but not 1091502
	other := `addappid(2246340, 1, "bbbb")
setManifestid(1091501, "8257246828900712620", 100)
`
	if err := os.WriteFile(filepath.Join(stplug, "2246340.lua"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, depot := range []string{"1091501", "1091502"} {
		if err := os.WriteFile(filepath.Join(manifestDir, ".preferred_"+depot), []byte("gid\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	opts := InstallOptions{SteamRoot: steamRoot, SLSDir: slsDir}
	if err := Uninstall("1091500", opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(manifestDir, ".preferred_1091501")); err != nil {
		t.Fatalf("shared depot preferred pin was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(manifestDir, ".preferred_1091502")); !os.IsNotExist(err) {
		t.Fatalf("unshared depot preferred pin remains: %v", err)
	}
}

func TestRegistryProvider(t *testing.T) {
	r := NewRegistry(filepath.Join(t.TempDir(), "hubcap.json"))
	if err := r.Load(); err != nil {
		t.Fatal(err)
	}
	game := InstalledGame{AppID: "1091500", Name: "Cyberpunk 2077", HeaderImage: "https://cdn.test/1091500.jpg", ManifestSize: 1234}
	if err := r.Add(game); err != nil {
		t.Fatal(err)
	}
	r2 := NewRegistry(r.path)
	if err := r2.Load(); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(r2)
	if p.Store() != "hubcap" || !p.Found() {
		t.Fatal("provider identity mismatch")
	}
	list, err := p.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %v %+v", err, list)
	}
	g := list[0]
	if g.ID != "1091500" || g.Runner != "steam" || g.Artwork.Cover != game.HeaderImage || !g.Installed {
		t.Fatalf("unexpected game: %+v", g)
	}
	got, err := p.Get(context.Background(), "1091500")
	if err != nil || got.Title != "Cyberpunk 2077" {
		t.Fatalf("get: %v %+v", err, got)
	}
	if err := r2.Remove("1091500"); err != nil {
		t.Fatal(err)
	}
	list, _ = p.List(context.Background())
	if len(list) != 0 {
		t.Fatal("game still in registry after remove")
	}
}

func TestSearchNumericQueryUsesAppIDsThenFallsBack(t *testing.T) {
	var queries []url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("app_ids") == "460760" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success", "total_count": 1,
				"games": []map[string]any{{"game_id": "460760", "game_name": "Exact"}},
			})
			return
		}
		if r.URL.Query().Get("search") == "1999" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success", "total_count": 1,
				"games": []map[string]any{{"game_id": "1999000", "game_name": "1999"}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "total_count": 0, "games": []map[string]any{}})
	}))
	defer srv.Close()
	c := New(testKey)
	c.BaseURL = srv.URL

	games, _, err := c.Search(context.Background(), SearchParams{Query: "460760"})
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].GameID != "460760" {
		t.Fatalf("expected exact app id match, got %+v", games)
	}
	if len(queries) != 1 || queries[0].Get("app_ids") != "460760" || queries[0].Get("search") != "" {
		t.Fatalf("expected app_ids lookup, got %v", queries)
	}

	// numeric query with no matching app id falls back to title search
	c2 := New(testKey)
	c2.BaseURL = srv.URL
	queries = nil
	games, _, err = c2.Search(context.Background(), SearchParams{Query: "1999"})
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].Name != "1999" {
		t.Fatalf("expected title match fallback, got %+v", games)
	}
	if len(queries) != 2 || queries[0].Get("app_ids") != "1999" || queries[1].Get("search") != "1999" {
		t.Fatalf("expected fallback to search, got %v", queries)
	}
}

func TestValidateAppIDRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	victim := filepath.Join(dir, "victim.lua")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := InstallOptions{
		SteamRoot: filepath.Join(dir, "steam"),
		SLSDir:    filepath.Join(dir, "sls"),
	}
	for _, bad := range []string{"", "abc", "../victim", "../../victim", "123/456"} {
		if err := Uninstall(bad, opts); err == nil {
			t.Errorf("Uninstall(%q) succeeded, want error", bad)
		}
		if _, err := Install(context.Background(), New(testKey), bad, opts); err == nil {
			t.Errorf("Install(%q) succeeded, want error", bad)
		}
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("traversal uninstall touched victim file: %v", err)
	}
}

func TestPinManifestsHandlesInlineEmptyMapping(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg, []byte("API: yes\nManifestPins: {}\nOther: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := pinManifests(cfg, "1091500", map[string]string{"1091501": "825724"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	if strings.Contains(got, "ManifestPins: {}") {
		t.Fatalf("inline empty mapping was left behind:\n%s", got)
	}
	want := "API: yes\nManifestPins:\n  1091500:\n    locked: true\n    depots:\n      1091501: \"825724\"\nOther: true\n"
	if got != want {
		t.Fatalf("config.yaml mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestInstallMultipleLuaFilesPrefersAppIDAndRejectsAmbiguous(t *testing.T) {
	makeCustomZip := func(files map[string]string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for name, body := range files {
			w, err := zw.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	home := t.TempDir()
	opts := InstallOptions{
		SteamRoot: filepath.Join(home, "steam"),
		SLSDir:    filepath.Join(home, "sls"),
	}

	// Prefers <appID>.lua even when another .lua appears later.
	zip1 := makeCustomZip(map[string]string{
		"1091500.lua": `setManifestid(1091501, "111", 10)`,
		"zzz.lua":     `setManifestid(9999999, "222", 10)`,
	})
	srv1, _ := newTestServer(t, zip1)
	c1 := New(testKey)
	c1.BaseURL = srv1.URL
	res, err := Install(context.Background(), c1, "1091500", opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Depots["1091501"] != "111" || res.Depots["9999999"] != "" {
		t.Fatalf("wrong lua selected: %+v", res.Depots)
	}

	// Ambiguous multiple .lua files without <appID>.lua returns an error.
	zip2 := makeCustomZip(map[string]string{
		"a.lua": `setManifestid(1, "111", 10)`,
		"b.lua": `setManifestid(2, "222", 10)`,
	})
	srv2, _ := newTestServer(t, zip2)
	c2 := New(testKey)
	c2.BaseURL = srv2.URL
	if _, err := Install(context.Background(), c2, "1091500", opts); err == nil || !strings.Contains(err.Error(), "multiple .lua files") {
		t.Fatalf("expected ambiguous lua error, got %v", err)
	}
}

func TestSplitLinesHandlesLongLines(t *testing.T) {
	longLine := "LongKey: " + strings.Repeat("a", 128*1024)
	lines := splitLines("First: 1\r\n" + longLine + "\nLast: 3\n")
	if len(lines) != 3 || lines[1] != longLine || lines[2] != "Last: 3" {
		t.Fatalf("splitLines truncated/corrupted: len=%d line1len=%d", len(lines), len(lines[1]))
	}
	if got := splitLines(""); len(got) != 0 {
		t.Fatalf("splitLines(\"\") = %v, want empty", got)
	}
}

func TestParseManifestsIgnoresComments(t *testing.T) {
	lua := `
-- setManifestid(111, "999", 10)
local note = "-- keep me"
setManifestid(222, "333", 10) -- inline comment setManifestid(444, "555", 10)
--[[
setManifestid(666, "777", 10)
]]
--[=[
setManifestid(888, "999", 10)
]=]
setManifestid(1000, '2000', 10)
`
	got := ParseManifests(lua)
	if len(got) != 2 || got["222"] != "333" || got["1000"] != "2000" {
		t.Fatalf("ParseManifests = %+v, want only 222->333 and 1000->2000", got)
	}
}

func TestUnzipLimitsAndDuplicateNames(t *testing.T) {
	makeZipFile := func(entries []struct{ name, body string }) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		for _, e := range entries {
			w, err := zw.Create(e.name)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte(e.body))
		}
		_ = zw.Close()
		p := filepath.Join(t.TempDir(), "test.zip")
		if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	origEntry, origTotal := maxZipEntryBytes, maxZipTotalBytes
	maxZipEntryBytes, maxZipTotalBytes = 10, 15
	t.Cleanup(func() {
		maxZipEntryBytes, maxZipTotalBytes = origEntry, origTotal
	})

	tooBig := makeZipFile([]struct{ name, body string }{{"a.lua", strings.Repeat("x", 11)}})
	if _, err := unzip(tooBig, t.TempDir()); err == nil {
		t.Fatal("expected per-entry zip size error")
	}

	totalBig := makeZipFile([]struct{ name, body string }{
		{"a.lua", strings.Repeat("x", 9)},
		{"b.lua", strings.Repeat("y", 9)},
	})
	if _, err := unzip(totalBig, t.TempDir()); err == nil {
		t.Fatal("expected total zip size error")
	}

	maxZipEntryBytes, maxZipTotalBytes = 100, 100
	dups := makeZipFile([]struct{ name, body string }{
		{"dir1/a.lua", "first"},
		{"dir2/a.lua", "second"},
	})
	if _, err := unzip(dups, t.TempDir()); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("expected duplicate zip entry error, got %v", err)
	}
}

func TestInstallDLCPreservesBaseLuaAndPinsAndUninstallCleansBoth(t *testing.T) {
	makeZipPayload := func(lua, manifestName string) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("1091500.lua")
		_, _ = w.Write([]byte(lua))
		w, _ = zw.Create(manifestName)
		_, _ = w.Write([]byte("manifest"))
		_ = zw.Close()
		return buf.Bytes()
	}
	baseZip := makeZipPayload(`setManifestid(1091501, "111", 10)`, "1091501_111.manifest")
	dlcZip := makeZipPayload(`setManifestid(1091502, "222", 10)`, "1091502_222.manifest")
	baseUpdatedZip := makeZipPayload(`setManifestid(1091501, "333", 10)`, "1091501_333.manifest")
	var serveBase = baseZip

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("content") == "dlc" {
			_, _ = w.Write(dlcZip)
			return
		}
		_, _ = w.Write(serveBase)
	}))
	defer srv.Close()

	c := New(testKey)
	c.BaseURL = srv.URL
	home := t.TempDir()
	opts := InstallOptions{
		SteamRoot: filepath.Join(home, "steam"),
		SLSDir:    filepath.Join(home, "sls"),
	}

	if _, err := Install(context.Background(), c, "1091500", opts); err != nil {
		t.Fatal(err)
	}
	dlcOpts := opts
	dlcOpts.Content = "dlc"
	dlcRes, err := Install(context.Background(), c, "1091500", dlcOpts)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(dlcRes.LuaPath) != "1091500_dlc.lua" {
		t.Fatalf("DLC lua path = %s, want 1091500_dlc.lua", dlcRes.LuaPath)
	}
	baseLua, err := os.ReadFile(filepath.Join(opts.SteamRoot, "config", "stplug-in", "1091500.lua"))
	if err != nil || !strings.Contains(string(baseLua), "1091501") {
		t.Fatalf("DLC install overwrote base lua: %q %v", baseLua, err)
	}
	cfg, _ := os.ReadFile(filepath.Join(opts.SLSDir, "config.yaml"))
	if !strings.Contains(string(cfg), `1091501: "111"`) || !strings.Contains(string(cfg), `1091502: "222"`) {
		t.Fatalf("DLC install wiped base ManifestPins:\n%s", cfg)
	}

	// Reinstalling/updating basegame must keep DLC depot pins in config.yaml.
	serveBase = baseUpdatedZip
	if _, err := Install(context.Background(), c, "1091500", opts); err != nil {
		t.Fatal(err)
	}
	cfg, _ = os.ReadFile(filepath.Join(opts.SLSDir, "config.yaml"))
	if !strings.Contains(string(cfg), `1091501: "333"`) || !strings.Contains(string(cfg), `1091502: "222"`) {
		t.Fatalf("basegame update wiped DLC ManifestPins:\n%s", cfg)
	}

	if err := Uninstall("1091500", opts); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{
		filepath.Join(opts.SteamRoot, "config", "stplug-in", "1091500.lua"),
		filepath.Join(opts.SteamRoot, "config", "stplug-in", "1091500_dlc.lua"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s remained after Uninstall", p)
		}
	}
}

func TestUninstallMissingLuaStillUnpinsAndCleansExtraPins(t *testing.T) {
	home := t.TempDir()
	slsDir := filepath.Join(home, "sls")
	manifestDir := filepath.Join(slsDir, "manifests")
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(slsDir, "config.yaml")
	if err := pinManifests(cfg, "1091500", map[string]string{"1091501": "111"}); err != nil {
		t.Fatal(err)
	}
	pref := filepath.Join(manifestDir, ".preferred_1091501")
	if err := os.WriteFile(pref, []byte("111\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := InstallOptions{
		SteamRoot: filepath.Join(home, "steam"),
		SLSDir:    slsDir,
		ExtraPins: map[string]string{"1091501": "111"},
	}
	if err := Uninstall("1091500", opts); err != nil {
		t.Fatalf("Uninstall with manually deleted .lua failed: %v", err)
	}
	b, _ := os.ReadFile(cfg)
	if strings.Contains(string(b), "1091500:") {
		t.Fatalf("ManifestPins block left behind:\n%s", b)
	}
	if _, err := os.Stat(pref); !os.IsNotExist(err) {
		t.Fatalf(".preferred_1091501 left behind: %v", err)
	}
}

func TestPinManifestsYAMLVariantsAndMode(t *testing.T) {
	for _, header := range []string{"ManifestPins: null", "ManifestPins: ~", "ManifestPins: # inline note"} {
		cfg := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(cfg, []byte(header+"\n# top comment\nOther: true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := pinManifests(cfg, "1091500", map[string]string{"1091501": "825"}); err != nil {
			t.Fatal(err)
		}
		st, err := os.Stat(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %o, want 0600", st.Mode().Perm())
		}
		b, _ := os.ReadFile(cfg)
		if !strings.Contains(string(b), `1091501: "825"`) || !strings.Contains(string(b), "# top comment") {
			t.Fatalf("unexpected yaml for %q:\n%s", header, b)
		}
	}

	// 4-space indentation and quoted app IDs.
	cfg := filepath.Join(t.TempDir(), "config4.yaml")
	content := "ManifestPins:\n    '1091500':\n        locked: true\n        depots:\n            1091501: \"111\"\n    '2000':\n        locked: true\n        depots:\n            2001: \"222\"\n# keep me\n"
	if err := os.WriteFile(cfg, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pinManifestsWithMerge(cfg, "1091500", map[string]string{"1091502": "333"}, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg)
	got := string(b)
	if !strings.Contains(got, `1091501: "111"`) || !strings.Contains(got, `1091502: "333"`) || !strings.Contains(got, "'2000':") || !strings.Contains(got, "# keep me") {
		t.Fatalf("4-space quoted merge failed:\n%s", got)
	}
	if err := unpinManifests(cfg, "1091500"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(cfg)
	if strings.Contains(string(b), "1091500") || !strings.Contains(string(b), "'2000':") || !strings.Contains(string(b), "# keep me") {
		t.Fatalf("unpin broke neighbor or comment:\n%s", b)
	}
}
