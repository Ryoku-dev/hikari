package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"hikari/internal/api"
	"hikari/internal/config"
	"hikari/internal/library"
)

const scanFixture = "../../internal/providers/scan/testdata"

func copyFixture(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func listGames(t *testing.T, client interface {
	Call(string, any, any) error
}) []library.Game {
	t.Helper()
	var res struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", nil, &res); err != nil {
		t.Fatal(err)
	}
	return res.Games
}

func hasGame(games []library.Game, store, id string) bool {
	for _, g := range games {
		if g.Store == store && g.ID == id {
			return true
		}
	}
	return false
}

// The Settings row reads the source list; the demo daemon reports its sample
// sources without touching any real launcher files.
func TestScanSourcesDemo(t *testing.T) {
	_, client := startDemoDaemon(t)
	var res struct {
		Sources []struct {
			ID      string `json:"id"`
			Found   bool   `json:"found"`
			Enabled bool   `json:"enabled"`
		} `json:"sources"`
	}
	if err := client.Call("scan.sources", nil, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Sources) != 6 {
		t.Fatalf("want 6 sources, got %+v", res.Sources)
	}
	byID := map[string]bool{}
	for _, s := range res.Sources {
		byID[s.ID] = s.Enabled
	}
	for _, id := range []string{"steam", "heroic", "legendary", "twintail", "lutris", "bottles"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("missing source %q", id)
		}
	}
}

// A scanned game shows up installed, and turning its source off removes it and
// persists the toggle; turning it back on brings it back.
func TestScanToggle(t *testing.T) {
	d, client := startDaemon(t)
	home := os.Getenv("HOME")
	copyFixture(t, filepath.Join(scanFixture, "lutris", "pga.db"),
		filepath.Join(home, ".local", "share", "lutris", "pga.db"))

	if !hasGame(listGames(t, client), library.StoreLocal, "lutris-1") {
		t.Fatal("scanned lutris game not listed")
	}

	if err := client.Call("scan.set", map[string]any{"source": "lutris", "enabled": false}, nil); err != nil {
		t.Fatal(err)
	}
	if hasGame(listGames(t, client), library.StoreLocal, "lutris-1") {
		t.Fatal("lutris game still listed after the source was turned off")
	}
	if d.sourceEnabled("lutris") {
		t.Fatal("toggle not applied")
	}
	b, err := os.ReadFile(d.paths.Settings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "lutris = false") {
		t.Fatalf("toggle not persisted: %s", b)
	}

	if err := client.Call("scan.set", map[string]any{"source": "lutris", "enabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	if !hasGame(listGames(t, client), library.StoreLocal, "lutris-1") {
		t.Fatal("lutris game not back after the source was turned on")
	}
}

// The same Epic title reported by Heroic and by a standalone legendary appears
// once in the merged library.
func TestScanEpicDedupe(t *testing.T) {
	_, client := startDaemon(t)
	home := os.Getenv("HOME")
	// Standalone legendary.
	copyFixture(t, filepath.Join(scanFixture, "legendary", "installed.json"),
		filepath.Join(home, ".config", "legendary", "installed.json"))
	// Heroic's legendary cache with the same app id.
	heroicRoot := os.Getenv("HIKARI_HEROIC_CONFIG")
	cache := `[{"app_name":"b1a2c3d4e5f6g7h8i9j0","runner":"legendary","title":"Sushi Racer","is_installed":true,"install":{"install_path":"/games/SushiRacer","platform":"Windows"}}]`
	if err := os.MkdirAll(filepath.Join(heroicRoot, "store_cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(heroicRoot, "store_cache", "legendary_library.json"), []byte(cache), 0o600); err != nil {
		t.Fatal(err)
	}

	games := listGames(t, client)
	count := 0
	for _, g := range games {
		if g.Store == library.StoreEpic && g.ID == "b1a2c3d4e5f6g7h8i9j0" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("epic title reported twice: %d copies", count)
	}
}

// The launch pipeline picks up the Wine prefix a scanned game carries.
func TestScanGamePrefix(t *testing.T) {
	d, _ := startDaemon(t)
	g := library.Game{
		Store:  library.StoreLocal,
		ID:     "twintail-x",
		Title:  "Some Anime Game",
		Source: library.SourceScanImport,
		Metadata: map[string]string{
			"wine_prefix": "/games/anime-prefix/pfx",
		},
	}
	s := d.settingsFor(g)
	if s.WinePrefix != "/games/anime-prefix/pfx" {
		t.Fatalf("scanned prefix not applied: %q", s.WinePrefix)
	}
}

// HubcapDB is off by default and persisted when toggled via scan.set.
func TestHubcapToggleDefaultsOffAndPersists(t *testing.T) {
	d, client := startDaemon(t)
	if d.sourceEnabled("hubcap") {
		t.Fatal("hubcap should default to off")
	}
	var scanRes struct {
		Hubcap bool `json:"hubcap"`
	}
	if err := client.Call("scan.sources", nil, &scanRes); err != nil {
		t.Fatal(err)
	}
	if scanRes.Hubcap {
		t.Fatal("scan.sources reported hubcap=true by default")
	}
	var statusRes struct {
		HubcapEnabled bool `json:"hubcap_enabled"`
	}
	if err := client.Call("daemon.status", nil, &statusRes); err != nil {
		t.Fatal(err)
	}
	if statusRes.HubcapEnabled {
		t.Fatal("daemon.status reported hubcap_enabled=true by default")
	}

	if err := client.Call("scan.set", map[string]any{"source": "hubcap", "enabled": true}, nil); err != nil {
		t.Fatal(err)
	}
	if !d.sourceEnabled("hubcap") {
		t.Fatal("hubcap toggle was not applied")
	}
	b, err := os.ReadFile(d.paths.Settings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "hubcap = true") {
		t.Fatalf("hubcap toggle not persisted: %s", b)
	}
	if err := client.Call("daemon.status", nil, &statusRes); err != nil {
		t.Fatal(err)
	}
	if !statusRes.HubcapEnabled {
		t.Fatal("daemon.status did not reflect hubcap_enabled=true")
	}
}

// Regression: concurrent scan.set calls released scanMu before SaveSettings,
// allowing an older snapshot to overwrite a newer one on disk.
func TestScanSetConcurrentNoRace(t *testing.T) {
	d, _ := startDaemon(t)
	srv := api.NewServer(d.log)
	d.registerScan(srv)
	sources := []string{"steam", "heroic", "legendary", "twintail", "lutris", "bottles", "hubcap"}
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		src := sources[i%len(sources)]
		enabled := i%2 == 0
		wg.Add(1)
		go func(s string, en bool) {
			defer wg.Done()
			raw, _ := json.Marshal(map[string]any{"source": s, "enabled": en})
			if _, err := srv.Invoke(context.Background(), "scan.set", raw); err != nil {
				t.Errorf("scan.set(%s, %v): %v", s, en, err)
			}
		}(src, enabled)
	}
	wg.Wait()

	saved, err := config.LoadSettings(d.paths)
	if err != nil {
		t.Fatalf("saved settings.toml unreadable: %v", err)
	}
	d.scanMu.Lock()
	live := d.settings
	d.scanMu.Unlock()
	if saved.Scan != live.Scan || saved.Library.ImportHeroic != live.Library.ImportHeroic {
		t.Fatalf("persisted scan settings drifted from live state: saved=%+v (heroic=%v) live=%+v (heroic=%v)",
			saved.Scan, saved.Library.ImportHeroic, live.Scan, live.Library.ImportHeroic)
	}
}
