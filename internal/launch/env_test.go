package launch

import (
	"strings"
	"testing"

	"hikari/internal/config"
	"hikari/internal/library"
)

// Mods that ship a proxy DLL (CET's version.dll, MelonLoader's winmm.dll) only
// load when Wine is told to prefer the native copy; without this the game
// starts and the mod silently never appears.
func TestModOverridesReachTheLaunchEnv(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary", "gogdl", "nile")
	eng, paths := testManager(t)
	opts := Options{ModOverrides: map[string]string{
		"version": "native,builtin",
		"winmm":   "native,builtin",
	}}
	plan, err := Build(epicGame(), protonSettings(), paths, eng, opts)
	if err != nil {
		t.Fatal(err)
	}
	want := "version=native,builtin;winmm=native,builtin"
	if plan.Env["WINEDLLOVERRIDES"] != want {
		t.Fatalf("WINEDLLOVERRIDES = %q, want %q", plan.Env["WINEDLLOVERRIDES"], want)
	}
}

func TestModOverridesKeepWhatTheGameAlreadyAskedFor(t *testing.T) {
	env := map[string]string{"WINEDLLOVERRIDES": "mshtml=d;version=builtin"}
	MergeDLLOverrides(env, map[string]string{"version": "native,builtin"})
	if env["WINEDLLOVERRIDES"] != "mshtml=d;version=native,builtin" {
		t.Fatalf("WINEDLLOVERRIDES = %q", env["WINEDLLOVERRIDES"])
	}
	empty := map[string]string{}
	MergeDLLOverrides(empty, nil)
	if _, ok := empty["WINEDLLOVERRIDES"]; ok {
		t.Fatal("no overrides should not invent WINEDLLOVERRIDES")
	}
}

// A local game started with a relative target exe belongs in its own folder;
// running it from the daemon's directory left wine caches and crash dumps
// wherever the daemon happened to be started.
func TestLocalGameRunsInItsOwnDirectory(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary", "gogdl", "nile")
	eng, paths := testManager(t)
	game := library.Game{
		Store: library.StoreLocal, ID: "local-abc", Title: "Rip",
		Platform: "Windows", Installed: true, Runner: library.RunnerLocal,
		InstallPath: "/games/rip",
	}
	settings := protonSettings()
	settings.TargetExe = "bin/x64/rip.exe"
	plan, err := Build(game, settings, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Cwd != "/games/rip/bin/x64" {
		t.Fatalf("cwd = %q", plan.Cwd)
	}
	if !strings.HasSuffix(plan.Argv[len(plan.Argv)-1], "/games/rip/bin/x64/rip.exe") {
		t.Fatalf("argv = %q", plan.Argv)
	}
}

func TestMergeDLLOverridesMixedCase(t *testing.T) {
	env := map[string]string{"WINEDLLOVERRIDES": "mshtml=d;Version=builtin"}
	MergeDLLOverrides(env, map[string]string{"VERSION": "native,builtin", "WinMM": "n,b"})
	want := "mshtml=d;version=native,builtin;winmm=n,b"
	if env["WINEDLLOVERRIDES"] != want {
		t.Fatalf("WINEDLLOVERRIDES = %q, want %q", env["WINEDLLOVERRIDES"], want)
	}
}

func TestSetupWineEnvVarsStripsQuotesFromDLLOverrides(t *testing.T) {
	s := FactorySettings(config.DefaultsSettings{})
	s.WinePrefix = "/pfx/test"
	s.Environment = []config.EnvVar{
		{Key: "winedlloverrides", Value: `"d3d11=n,b"`},
	}
	env, err := SetupWineEnvVars(s, WinePlain, "id", "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if env["WINEDLLOVERRIDES"] != "d3d11=n,b;winemenubuilder.exe=d" {
		t.Fatalf("WINEDLLOVERRIDES = %q", env["WINEDLLOVERRIDES"])
	}
	if _, dup := env["winedlloverrides"]; dup {
		t.Fatalf("duplicate lowercase winedlloverrides key left in env: %v", env)
	}
}

func TestBuildPreservesUserEnvAndNormalizesDLLOverrides(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary", "wine")
	eng, paths := testManager(t)

	// Proton: user env overrides must win over SetupWineEnvVars defaults.
	s := protonSettings()
	s.EnableEsync = false
	s.ShowFPS = true
	s.Environment = []config.EnvVar{
		{Key: "PROTON_NO_ESYNC", Value: "0"},
		{Key: "DXVK_HUD", Value: "full"},
		{Key: "SteamGameId", Value: "custom-id"},
		{Key: "winedlloverrides", Value: `"version=n"`},
	}
	plan, err := Build(epicGame(), s, paths, eng, Options{ModOverrides: map[string]string{"winmm": "native,builtin"}})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Env["PROTON_NO_ESYNC"] != "0" {
		t.Fatalf("PROTON_NO_ESYNC = %q, want user override 0", plan.Env["PROTON_NO_ESYNC"])
	}
	if plan.Env["DXVK_HUD"] != "full" {
		t.Fatalf("DXVK_HUD = %q, want user override full", plan.Env["DXVK_HUD"])
	}
	if plan.Env["SteamGameId"] != "custom-id" {
		t.Fatalf("SteamGameId = %q, want user override custom-id", plan.Env["SteamGameId"])
	}
	if _, dup := plan.Env["winedlloverrides"]; dup {
		t.Fatalf("duplicate lowercase winedlloverrides key present: %v", plan.Env)
	}
	if plan.Env["WINEDLLOVERRIDES"] != "version=n;winmm=native,builtin" {
		t.Fatalf("WINEDLLOVERRIDES = %q, want version=n;winmm=native,builtin", plan.Env["WINEDLLOVERRIDES"])
	}

	// Plain wine: lowercase quoted override merged with winemenubuilder.exe=d, no duplicate key.
	ws := FactorySettings(config.DefaultsSettings{})
	ws.WinePrefix = "/pfx/wine"
	ws.Environment = []config.EnvVar{
		{Key: "winedlloverrides", Value: `'dxgi=n,b'`},
		{Key: "WINEESYNC", Value: "0"},
	}
	wplan, err := Build(epicGame(), ws, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if wplan.Env["WINEESYNC"] != "0" {
		t.Fatalf("WINEESYNC = %q, want user override 0", wplan.Env["WINEESYNC"])
	}
	if wplan.Env["WINEDLLOVERRIDES"] != "dxgi=n,b;winemenubuilder.exe=d" {
		t.Fatalf("WINEDLLOVERRIDES = %q", wplan.Env["WINEDLLOVERRIDES"])
	}
	if _, dup := wplan.Env["winedlloverrides"]; dup {
		t.Fatalf("duplicate lowercase winedlloverrides key present: %v", wplan.Env)
	}
}
