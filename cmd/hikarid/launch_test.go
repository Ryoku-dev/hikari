package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hikari/internal/config"
	"hikari/internal/launch"
	"hikari/internal/library"
	"hikari/internal/opti"
)

// A typo in the executable is invisible until the game refuses to start, so
// saving one has to refuse it, and clearing the field has to stay allowed.
func TestSettingsCheckTheChosenExecutable(t *testing.T) {
	_, client := startDaemon(t)
	root := t.TempDir()
	exe := filepath.Join(root, "bin", "x64", "game.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}

	var game library.Game
	if err := client.Call("game.add_local", map[string]any{
		"title": "Rip", "executable": exe, "platform": "Windows",
	}, &game); err != nil {
		t.Fatal(err)
	}
	set := func(target string) error {
		return client.Call("game.settings.set", map[string]any{
			"store": "local", "id": game.ID,
			"settings": map[string]any{"target_exe": target},
		}, nil)
	}

	// A local entry's install path is the executable's folder, which is what a
	// relative target is resolved against at launch too.
	if err := set("game.exe"); err != nil {
		t.Fatalf("a relative executable the game does have should save: %v", err)
	}
	err := set(filepath.Join(root, "bin", "x64", "missing.exe"))
	if err == nil {
		t.Fatal("a missing executable was accepted")
	}
	if !strings.Contains(err.Error(), "no executable at") {
		t.Fatalf("error = %v", err)
	}
	if err := set(""); err != nil {
		t.Fatalf("clearing the field must always work: %v", err)
	}
}

func TestGameStopSkipsSharedPrefix(t *testing.T) {
	d, client := startDaemon(t)
	sharedPrefix := t.TempDir()
	binDir := t.TempDir()
	wineBin := filepath.Join(binDir, "wine")
	wsMarker := filepath.Join(binDir, "wineserver.ran")
	wsBin := filepath.Join(binDir, "wineserver")
	if err := os.WriteFile(wineBin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wsBin, []byte("#!/bin/sh\ntouch "+wsMarker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	addWin := func(title string) library.Game {
		exe := filepath.Join(t.TempDir(), "game.exe")
		if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
			t.Fatal(err)
		}
		var g library.Game
		if err := client.Call("game.add_local", map[string]any{
			"title": title, "executable": exe, "platform": "Windows",
		}, &g); err != nil {
			t.Fatal(err)
		}
		if err := client.Call("game.settings.set", map[string]any{
			"store": "local", "id": g.ID,
			"settings": map[string]any{
				"wine_prefix":  sharedPrefix,
				"wine_version": map[string]any{"type": "wine", "bin": wineBin},
			},
		}, nil); err != nil {
			t.Fatal(err)
		}
		return g
	}

	g1 := addWin("Game One")
	g2 := addWin("Game Two")

	// Start both games as running sessions sharing the same prefix.
	plan := &launch.Plan{Argv: []string{"/bin/sh", "-c", "sleep 30"}, Prefix: sharedPrefix}
	if err := d.games.Launch(t.Context(), g1.Store, g1.ID, plan, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.games.Launch(t.Context(), g2.Store, g2.ID, plan, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = d.games.Stop(g1.Key())
		_ = d.games.Stop(g2.Key())
	})

	// Stopping g1 while g2 is still running must NOT run wineserver -k.
	if err := client.Call("game.stop", map[string]any{"store": g1.Store, "id": g1.ID}, nil); err != nil {
		t.Fatalf("game.stop g1: %v", err)
	}
	if _, err := os.Stat(wsMarker); !os.IsNotExist(err) {
		t.Fatal("game.stop killed the shared prefix while sibling game was running")
	}

	// Once g2 is the last game on that prefix, game.stop SHOULD run wineserver -k.
	if err := client.Call("game.stop", map[string]any{"store": g2.Store, "id": g2.ID}, nil); err != nil {
		t.Fatalf("game.stop g2: %v", err)
	}
	if _, err := os.Stat(wsMarker); err != nil {
		t.Fatalf("game.stop did not shut down the prefix when last game stopped: %v", err)
	}
}

func TestSteamLaunchRecordsPlayCount(t *testing.T) {
	d, client := startDaemon(t)
	// Inject a fake steam binary so RunnerSteam launches immediately and exits cleanly.
	binDir := t.TempDir()
	steamBin := filepath.Join(binDir, "steam")
	if err := os.WriteFile(steamBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	// Wait for Steam provider or add a fake game with RunnerSteam via local config?
	// Easier: register a steam game directly in the daemon's state/library test fixture.
	// Check if startDaemon has a steamapps dir: write a minimal appmanifest into HOME/.local/share/Steam/steamapps.
	steamApps := filepath.Join(os.Getenv("HOME"), ".local", "share", "Steam", "steamapps")
	if err := os.MkdirAll(filepath.Join(steamApps, "common", "TestGame"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `"AppState" { "appid" "440" "name" "Test Steam Game" "StateFlags" "4" "installdir" "TestGame" }`
	if err := os.WriteFile(filepath.Join(steamApps, "appmanifest_440.acf"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	// Refresh library so Steam provider sees 440.
	_, _ = d.library.List(t.Context(), "", true)
	if _, err := d.library.Get(t.Context(), library.StoreSteam, "440"); err != nil {
		t.Skipf("steam provider did not pick up synthetic appmanifest: %v", err)
	}

	if err := client.Call("game.launch", map[string]any{"store": "steam", "id": "440"}, nil); err != nil {
		t.Fatalf("steam launch: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		e := d.state.Entry(library.StoreSteam, "440")
		if e != nil && e.PlayCount == 1 && !e.LastPlayed.IsZero() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	e := d.state.Entry(library.StoreSteam, "440")
	if e == nil {
		t.Fatal("steam launch did not create a state entry with play count/last_played")
	}
	t.Fatalf("steam launch did not record play count/last_played: %+v", config.GameEntry{PlayCount: e.PlayCount, LastPlayed: e.LastPlayed})
}

func TestOptiHookOverrideMergedOnNonSteamDryRunLaunch(t *testing.T) {
	_, client := startDaemon(t)
	binDir := t.TempDir()
	wineBin := filepath.Join(binDir, "wine")
	if err := os.WriteFile(wineBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gameDir := t.TempDir()
	exe := filepath.Join(gameDir, "game.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, opti.ManifestFile), []byte(`{"version":"v1","injection_dll":"dxgi.dll"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var g library.Game
	if err := client.Call("game.add_local", map[string]any{
		"title": "OptiGame", "executable": exe, "platform": "Windows",
	}, &g); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("game.settings.set", map[string]any{
		"store": "local", "id": g.ID,
		"settings": map[string]any{
			"wine_prefix":  t.TempDir(),
			"wine_version": map[string]any{"type": "wine", "bin": wineBin},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Plan launch.Plan `json:"plan"`
	}
	if err := client.Call("game.launch", map[string]any{
		"store": "local", "id": g.ID, "dry_run": true,
	}, &res); err != nil {
		t.Fatalf("dry run launch: %v", err)
	}
	if !strings.Contains(res.Plan.Env["WINEDLLOVERRIDES"], "dxgi=n,b") {
		t.Fatalf("expected dxgi=n,b in WINEDLLOVERRIDES, got %q", res.Plan.Env["WINEDLLOVERRIDES"])
	}

	// .asi hooks must not be added to WINEDLLOVERRIDES.
	if err := os.WriteFile(filepath.Join(gameDir, opti.ManifestFile), []byte(`{"version":"v1","injection_dll":"OptiScaler.asi"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("game.launch", map[string]any{
		"store": "local", "id": g.ID, "dry_run": true,
	}, &res); err != nil {
		t.Fatalf("dry run launch asi: %v", err)
	}
	if strings.Contains(strings.ToLower(res.Plan.Env["WINEDLLOVERRIDES"]), "optiscaler") {
		t.Fatalf("expected .asi hook omitted from WINEDLLOVERRIDES, got %q", res.Plan.Env["WINEDLLOVERRIDES"])
	}
}
