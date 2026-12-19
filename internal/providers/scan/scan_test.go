package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"hikari/internal/library"
)

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
}

func find(games []library.Game, store, id string) (library.Game, bool) {
	for _, g := range games {
		if g.Store == store && g.ID == id {
			return g, true
		}
	}
	return library.Game{}, false
}

func TestLegendaryInstalled(t *testing.T) {
	games := legendaryIn("testdata/legendary")
	g, ok := find(games, library.StoreEpic, "b1a2c3d4e5f6g7h8i9j0")
	if !ok {
		t.Fatalf("legendary game not found: %+v", games)
	}
	if !g.Installed || g.Title != "Sushi Racer" || g.Runner != library.RunnerLegendary {
		t.Fatalf("bad legendary game: %+v", g)
	}
	if g.InstallPath != "/home/tester/Games/SushiRacer" || g.Executable != "SushiRacer/Bin/Racer.exe" {
		t.Fatalf("bad install info: %+v", g)
	}
	if g.Source != library.SourceScanImport {
		t.Fatalf("source: %q", g.Source)
	}
	if _, ok := find(games, library.StoreEpic, "dlc-entry-skip-me"); ok {
		t.Fatal("a DLC must not be imported as a game")
	}
}

func TestTwinTailInstalls(t *testing.T) {
	games := twintailIn("testdata/twintail")
	g, ok := find(games, library.StoreLocal, "twintail-i1")
	if !ok {
		t.Fatalf("twintail game not found: %+v", games)
	}
	if !g.Installed || g.Title != "Genshin Impact" || g.Platform != "Windows" {
		t.Fatalf("bad twintail game: %+v", g)
	}
	if g.Executable != "/home/tester/Games/Genshin/GenshinImpact.exe" {
		t.Fatalf("exe not joined from the manifest: %q", g.Executable)
	}
	if g.Metadata["wine_prefix"] != "/home/tester/Games/Genshin-prefix/pfx" {
		t.Fatalf("prefix: %q", g.Metadata["wine_prefix"])
	}
	if _, ok := find(games, library.StoreLocal, "twintail-i2"); ok {
		t.Fatal("a Steam-imported install must not be listed again")
	}
}

func TestLutrisInstalled(t *testing.T) {
	games := lutrisIn("testdata/lutris/pga.db")
	g, ok := find(games, library.StoreLocal, "lutris-1")
	if !ok {
		t.Fatalf("lutris game not found: %+v", games)
	}
	if !g.Installed || g.Title != "OpenTTD" || g.Platform != "Linux" {
		t.Fatalf("bad lutris game: %+v", g)
	}
	if g.Metadata["args"] != `["lutris:rungameid/1"]` {
		t.Fatalf("launch args: %q", g.Metadata["args"])
	}
	if _, ok := find(games, library.StoreLocal, "lutris-2"); ok {
		t.Fatal("an uninstalled game must not be listed")
	}
	if _, ok := find(games, library.StoreLocal, "lutris-3"); ok {
		t.Fatal("a Steam-runner game is left to the Steam provider")
	}
}

func TestBottlesPrograms(t *testing.T) {
	games := bottlesIn("testdata/bottles/Grim-Dawn/bottle.yml")
	g, ok := find(games, library.StoreLocal, "bottles-d907daf0-af13-45ac-85bc-3b10d512397e")
	if !ok {
		t.Fatalf("bottles program not found: %+v", games)
	}
	if !g.Installed || g.Title != "Grim Dawn" || g.Platform != "Windows" {
		t.Fatalf("bad bottles program: %+v", g)
	}
	if g.Metadata["wine_prefix"] != "testdata/bottles/Grim-Dawn" {
		t.Fatalf("prefix should be the bottle dir: %q", g.Metadata["wine_prefix"])
	}
	if _, ok := find(games, library.StoreLocal, "bottles-removed-program-id"); ok {
		t.Fatal("a removed program must not be listed")
	}
}

// seedHome lays the fixtures out under a temp home the way the real launchers
// store them, so Provider.List exercises the full path resolution.
func seedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	copyTree(t, "testdata/legendary", filepath.Join(home, ".config", "legendary"))
	copyTree(t, "testdata/twintail", filepath.Join(home, ".local", "share", "twintaillauncher"))
	if err := os.MkdirAll(filepath.Join(home, ".local", "share", "lutris"), 0o755); err != nil {
		t.Fatal(err)
	}
	copyTree(t, "testdata/lutris", filepath.Join(home, ".local", "share", "lutris"))
	copyTree(t, "testdata/bottles", filepath.Join(home, ".local", "share", "bottles", "bottles"))
	return home
}

func TestListAcrossSources(t *testing.T) {
	p := New(seedHome(t), nil)
	games, err := p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct{ store, id string }{
		{library.StoreEpic, "b1a2c3d4e5f6g7h8i9j0"},
		{library.StoreLocal, "twintail-i1"},
		{library.StoreLocal, "lutris-1"},
		{library.StoreLocal, "bottles-d907daf0-af13-45ac-85bc-3b10d512397e"},
	} {
		if _, ok := find(games, want.store, want.id); !ok {
			t.Errorf("missing %s/%s in %+v", want.store, want.id, games)
		}
	}
}

// A broken file in one launcher must not stop the others.
func TestCorruptSourceDoesNotStopOthers(t *testing.T) {
	home := seedHome(t)
	// Corrupt the Lutris database and the legendary installed.json.
	if err := os.WriteFile(filepath.Join(home, ".local", "share", "lutris", "pga.db"), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".config", "legendary", "installed.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := New(home, nil).List(context.Background())
	if err != nil {
		t.Fatalf("a corrupt source must not be fatal: %v", err)
	}
	if _, ok := find(games, library.StoreLocal, "twintail-i1"); !ok {
		t.Error("twintail lost after other sources went corrupt")
	}
	if _, ok := find(games, library.StoreLocal, "bottles-d907daf0-af13-45ac-85bc-3b10d512397e"); !ok {
		t.Error("bottles lost after other sources went corrupt")
	}
	if _, ok := find(games, library.StoreLocal, "lutris-1"); ok {
		t.Error("a corrupt database must yield no game")
	}
}

func TestSourceToggle(t *testing.T) {
	home := seedHome(t)
	enabled := func(source string) bool { return source != SourceLutris && source != SourceBottles }
	games, err := New(home, enabled).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := find(games, library.StoreLocal, "lutris-1"); ok {
		t.Error("lutris is switched off but still listed")
	}
	if _, ok := find(games, library.StoreLocal, "bottles-d907daf0-af13-45ac-85bc-3b10d512397e"); ok {
		t.Error("bottles is switched off but still listed")
	}
	if _, ok := find(games, library.StoreLocal, "twintail-i1"); !ok {
		t.Error("twintail is on but missing")
	}
	if _, ok := find(games, library.StoreEpic, "b1a2c3d4e5f6g7h8i9j0"); !ok {
		t.Error("legendary is on but missing")
	}
}

func TestSourcesDetection(t *testing.T) {
	p := New(seedHome(t), nil)
	byID := map[string]SourceInfo{}
	for _, s := range p.Sources() {
		byID[s.ID] = s
	}
	for _, id := range []string{SourceLegendary, SourceTwinTail, SourceLutris, SourceBottles} {
		if !byID[id].Found {
			t.Errorf("%s should be found: %+v", id, byID[id])
		}
		if !byID[id].Enabled {
			t.Errorf("%s should default to enabled", id)
		}
	}
	if byID[SourceSteam].Found {
		t.Error("no Steam root in the temp home")
	}
}

func TestDefaultSettingsPrefix(t *testing.T) {
	p := New("", nil)
	g := library.Game{Metadata: map[string]string{"wine_prefix": "/prefix/pfx"}}
	s, ok := p.DefaultSettings(g)
	if !ok || s.WinePrefix != "/prefix/pfx" {
		t.Fatalf("prefix settings: %+v %v", s, ok)
	}
	if _, ok := p.DefaultSettings(library.Game{}); ok {
		t.Error("a game with no prefix should have no settings")
	}
}

func TestMissingHomeIsEmpty(t *testing.T) {
	games, err := New(filepath.Join(t.TempDir(), "absent"), nil).List(context.Background())
	if err != nil || len(games) != 0 {
		t.Fatalf("absent home: %+v %v", games, err)
	}
}
