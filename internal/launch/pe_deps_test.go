package launch

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAnalyzeDependenciesProxyAndEngineHints(t *testing.T) {
	gameDir := t.TempDir()
	prefixDir := t.TempDir()

	// Create Unity + BepInEx + proxy DLL markers.
	if err := os.WriteFile(filepath.Join(gameDir, "UnityPlayer.dll"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "winhttp.dll"), []byte("proxy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(gameDir, "BepInEx"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(prefixDir, "drive_c", "windows", "system32"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Without WINEDLLOVERRIDES, winhttp.dll should be flagged as unregistered.
	rep := AnalyzeDependencies("", gameDir, prefixDir, WinePlain, nil)
	if !slices.Contains(rep.EngineHints, "Unity") || !slices.Contains(rep.EngineHints, "BepInEx mod loader") {
		t.Fatalf("expected Unity and BepInEx engine hints, got %+v", rep.EngineHints)
	}
	if !slices.Contains(rep.UnregisteredProxyDLL, "winhttp.dll") {
		t.Fatalf("expected winhttp.dll to be flagged unregistered, got %+v", rep.UnregisteredProxyDLL)
	}

	// With override present (including .dll suffix), winhttp.dll should no longer be flagged,
	// and caller's activeOverrides map must not be mutated.
	if err := os.WriteFile(filepath.Join(prefixDir, "user.reg"), []byte("WINE REGISTRY Version 2\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"*dinput8\"=\"native,builtin\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "bink2w64.dll"), []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	callerOv := map[string]string{"winhttp.dll": "native,builtin"}
	rep2 := AnalyzeDependencies("", gameDir, prefixDir, WinePlain, callerOv)
	if slices.Contains(rep2.UnregisteredProxyDLL, "winhttp.dll") {
		t.Fatalf("expected registered winhttp.dll not to be flagged, got %+v", rep2.UnregisteredProxyDLL)
	}
	if slices.Contains(rep2.ProxyDLLsFound, "bink2w64.dll") {
		t.Fatalf("expected vanilla bink2w64.dll not to be flagged as a proxy DLL, got %+v", rep2.ProxyDLLsFound)
	}
	if _, mutated := callerOv["dinput8"]; mutated {
		t.Fatalf("AnalyzeDependencies must not mutate caller's activeOverrides map: %+v", callerOv)
	}
}

func TestAnalyzeDependenciesVNEnginesAndAntiCheat(t *testing.T) {
	vnDir := t.TempDir()
	for _, f := range []string{"SiglusEngine.exe", "data.pfs", "rio.arc", "nw.dll", "start_protected_game.exe", "vgk.sys"} {
		if err := os.WriteFile(filepath.Join(vnDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rep := AnalyzeDependencies("", vnDir, "", WinePlain, nil)
	for _, want := range []string{"SiglusEngine Visual Novel", "Artemis Engine Visual Novel", "AdvHD Visual Novel", "RPG Maker MV/MZ (NW.js)"} {
		if !slices.Contains(rep.EngineHints, want) {
			t.Fatalf("expected engine hint %q, got %+v", want, rep.EngineHints)
		}
	}
	for _, wantAC := range []string{"Easy Anti-Cheat", "Riot Vanguard"} {
		if !slices.Contains(rep.AntiCheat, wantAC) {
			t.Fatalf("expected anti-cheat %q, got %+v", wantAC, rep.AntiCheat)
		}
	}
	if len(rep.LocaleHints) == 0 {
		t.Fatalf("expected Japanese locale/codec hints for VN engines, got none")
	}
}

func TestAnalyzeDependenciesIgnoresNVNGXAndChecksNativeOverride(t *testing.T) {
	gameDir := t.TempDir()
	for _, f := range []string{"nvngx_dlss.dll", "nvngx.dll", "version.dll", "winmm.dll", "dxgi.dll"} {
		if err := os.WriteFile(filepath.Join(gameDir, f), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ov := map[string]string{
		"version": "builtin",
		"winmm":   "disabled",
		"dxgi":    "native,builtin",
	}
	rep := AnalyzeDependencies("", gameDir, "", WinePlain, ov)
	for _, dlss := range []string{"nvngx_dlss.dll", "nvngx.dll"} {
		if slices.Contains(rep.ProxyDLLsFound, dlss) || slices.Contains(rep.UnregisteredProxyDLL, dlss) {
			t.Fatalf("%s must not be flagged as a proxy DLL: found=%v unreg=%v", dlss, rep.ProxyDLLsFound, rep.UnregisteredProxyDLL)
		}
	}
	if !slices.Contains(rep.UnregisteredProxyDLL, "version.dll") || !slices.Contains(rep.UnregisteredProxyDLL, "winmm.dll") {
		t.Fatalf("builtin/disabled overrides must stay unregistered: %v", rep.UnregisteredProxyDLL)
	}
	if slices.Contains(rep.UnregisteredProxyDLL, "dxgi.dll") {
		t.Fatalf("native,builtin dxgi.dll should be considered registered: %v", rep.UnregisteredProxyDLL)
	}
}
