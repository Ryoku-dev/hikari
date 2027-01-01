package launch

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hikari/internal/config"
	"hikari/internal/engine"
)

func TestInspectPrefixAndOverrides(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "cyberpunk")

	// Missing prefix reports an issue.
	info := InspectPrefix(prefix, "", WinePlain)
	if info.Exists {
		t.Fatalf("expected missing prefix to have Exists=false")
	}
	if len(info.Issues) == 0 {
		t.Fatalf("expected issue for missing prefix")
	}

	// Build a Proton-shaped prefix with pfx/, system.reg, user.reg, syswow64, and DXVK marker.
	pfx := filepath.Join(prefix, "pfx")
	if err := os.MkdirAll(filepath.Join(pfx, "drive_c", "windows", "syswow64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "system.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	userReg := "WINE REGISTRY Version 2\n\n[Software\\\\Wine\\\\DllOverrides] 1700000000\n\"winmm\"=\"native,builtin\"\n"
	if err := os.WriteFile(filepath.Join(pfx, "user.reg"), []byte(userReg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "current_dxvk"), []byte("v2.5.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	info = InspectPrefix(prefix, "", WineProtonUmu)
	if !info.Exists || !info.Proton || !info.HasSystemReg || !info.HasUserReg || !info.HasSysWOW64 {
		t.Fatalf("unexpected prefix info: %+v", info)
	}
	if info.DXVK != "v2.5.3" {
		t.Fatalf("expected dxvk v2.5.3, got %q", info.DXVK)
	}
	if info.Overrides["winmm"] != "native,builtin" {
		t.Fatalf("expected winmm override, got %+v", info.Overrides)
	}
	if len(info.Issues) != 0 {
		t.Fatalf("expected healthy prefix, got issues: %v", info.Issues)
	}

	// Update overrides: add version, modify winmm, then undo using returned previous map.
	prev, err := SetPrefixDLLOverrides(pfx, map[string]string{
		"version.dll": "native,builtin",
		"winmm":       "builtin",
	})
	if err != nil {
		t.Fatal(err)
	}
	if prev["version"] != "" || prev["winmm"] != "native,builtin" {
		t.Fatalf("unexpected previous overrides: %+v", prev)
	}

	after, err := ReadPrefixDLLOverrides(pfx)
	if err != nil {
		t.Fatal(err)
	}
	if after["version"] != "native,builtin" || after["winmm"] != "builtin" {
		t.Fatalf("unexpected updated overrides: %+v", after)
	}

	// Undo restores exact original state (version removed, winmm back to native,builtin).
	if _, err := SetPrefixDLLOverrides(pfx, prev); err != nil {
		t.Fatal(err)
	}
	restored, err := ReadPrefixDLLOverrides(pfx)
	if err != nil {
		t.Fatal(err)
	}
	if _, stillThere := restored["version"]; stillThere {
		t.Fatalf("expected version override removed after undo, got %+v", restored)
	}
	if restored["winmm"] != "native,builtin" {
		t.Fatalf("expected winmm restored, got %+v", restored)
	}

	// Reject invalid DLL name or invalid override mode.
	if _, err := SetPrefixDLLOverrides(pfx, map[string]string{"bad;dll": "native"}); err == nil {
		t.Fatalf("expected error on invalid dll name")
	}
	if _, err := SetPrefixDLLOverrides(pfx, map[string]string{"d3d11": "bogus"}); err == nil {
		t.Fatalf("expected error on invalid override mode")
	}
}

func TestResetAndRestorePrefixBackup(t *testing.T) {
	dir := t.TempDir()
	prefix := filepath.Join(dir, "mygame")
	marker := filepath.Join(prefix, "drive_c", "save.dat")
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, []byte("precious save"), 0o644); err != nil {
		t.Fatal(err)
	}

	backup, err := ResetPrefixBackup(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(backup), "mygame.bak-") {
		t.Fatalf("unexpected backup name: %s", backup)
	}
	if _, err := os.Stat(prefix); !os.IsNotExist(err) {
		t.Fatalf("expected original prefix moved aside")
	}

	// Simulate fresh prefix created after reset.
	if err := os.MkdirAll(filepath.Join(prefix, "drive_c"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RestorePrefixBackup(prefix, backup); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(marker)
	if err != nil || string(got) != "precious save" {
		t.Fatalf("expected save restored, got %q err=%v", string(got), err)
	}

	// Reject unrelated backup path.
	if err := RestorePrefixBackup(prefix, filepath.Join(dir, "other.bak-1")); err == nil {
		t.Fatalf("expected error restoring unrelated backup")
	}

	// Reject non-Wine directory outside DefaultPrefixDir.
	nonWine := filepath.Join(dir, "not-a-prefix")
	if err := os.MkdirAll(nonWine, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ResetPrefixBackup(nonWine); err == nil {
		t.Fatalf("expected error resetting non-Wine directory")
	}

	// Reject symlink prefix.
	sym := filepath.Join(dir, "sym-prefix")
	if err := os.Symlink(prefix, sym); err != nil {
		t.Fatal(err)
	}
	if _, err := ResetPrefixBackup(sym); err == nil {
		t.Fatalf("expected error resetting symlink prefix")
	}
}

func TestValidateWinetricksVerbs(t *testing.T) {
	if err := ValidateWinetricksVerbs([]string{"vcrun2022", "d3dcompiler_47"}); err != nil {
		t.Fatalf("expected valid verbs, got %v", err)
	}
	for _, bad := range [][]string{nil, {"-f"}, {"vcrun2022;rm -rf /"}, {"bad verb"}} {
		if err := ValidateWinetricksVerbs(bad); err == nil {
			t.Fatalf("expected error for verbs %v", bad)
		}
	}
}

func TestNativePrefixRegistryToolsAndWinetricksGuards(t *testing.T) {
	dir := t.TempDir()
	pfx := filepath.Join(dir, "game", "pfx")
	if err := os.MkdirAll(filepath.Join(pfx, "drive_c", "windows", "syswow64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "system.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "user.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "winetricks.log"), []byte("vcrun2022\nquartz\nvcrun2022\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Instant Japanese font_substitutes + win_version + virtual_desktop + Undo!
	prevFonts, err := SetPrefixFontSubstitutes(pfx, "Noto Sans CJK JP")
	if err != nil {
		t.Fatal(err)
	}
	prevVer, err := SetPrefixWinVersion(pfx, "win7")
	if err != nil {
		t.Fatal(err)
	}
	prevDesk, err := SetPrefixVirtualDesktop(pfx, "1280x720")
	if err != nil {
		t.Fatal(err)
	}
	if prevVer != "" || prevDesk != "" {
		t.Fatalf("expected empty previous values, got ver=%q desk=%q", prevVer, prevDesk)
	}

	info := InspectPrefix(filepath.Join(dir, "game"), "", WineProtonUmu)
	if info.WinVersion != "win7" || info.VirtualDesktop != "1280x720" {
		t.Fatalf("expected win7 + 1280x720 virtual desktop, got %+v", info)
	}
	if info.FontReplacements["ms gothic"] != "Noto Sans CJK JP" {
		t.Fatalf("expected MS Gothic mapped to Noto Sans CJK JP, got %+v", info.FontReplacements)
	}
	if len(info.InstalledVerbs) != 2 || info.InstalledVerbs[0] != "quartz" || info.InstalledVerbs[1] != "vcrun2022" {
		t.Fatalf("unexpected InstalledVerbs: %+v", info.InstalledVerbs)
	}

	// Undo restores clean state.
	if _, err := SetPrefixRegSection(pfx, `Software\\Wine\\Fonts\\Replacements`, prevFonts); err != nil {
		t.Fatal(err)
	}
	if _, err := SetPrefixVirtualDesktop(pfx, "off"); err != nil {
		t.Fatal(err)
	}
	if _, err := SetPrefixWinVersion(pfx, ""); err != nil {
		t.Fatal(err)
	}
	info2 := InspectPrefix(filepath.Join(dir, "game"), "", WineProtonUmu)
	if info2.WinVersion != "" || info2.VirtualDesktop != "" || len(info2.FontReplacements) != 0 {
		t.Fatalf("expected clean state after undo, got %+v", info2)
	}

	// Reject non-Wine registry sections.
	if _, err := SetPrefixRegSection(pfx, `Software\\Microsoft\\Windows`, map[string]string{"Foo": "Bar"}); err == nil {
		t.Fatal("expected error editing disallowed registry section")
	}

	// Custom virtual desktop name is preserved when changed and undone.
	if _, err := SetPrefixRegSection(pfx, `Software\\Wine\\Explorer`, map[string]string{"Desktop": "MyGame"}); err != nil {
		t.Fatal(err)
	}
	if _, err := SetPrefixRegSection(pfx, `Software\\Wine\\Explorer\\Desktops`, map[string]string{"MyGame": "800x600"}); err != nil {
		t.Fatal(err)
	}
	prevName, prevRes, err := SetPrefixVirtualDesktopWithName(pfx, "", "1280x720")
	if err != nil || prevName != "MyGame" || prevRes != "800x600" {
		t.Fatalf("expected custom desktop preserved, got name=%q res=%q err=%v", prevName, prevRes, err)
	}
	if _, _, err := SetPrefixVirtualDesktopWithName(pfx, prevName, prevRes); err != nil {
		t.Fatal(err)
	}
	expAfter, _ := ReadPrefixRegSection(pfx, `Software\\Wine\\Explorer`)
	desksAfter, _ := ReadPrefixRegSection(pfx, `Software\\Wine\\Explorer\\Desktops`)
	if expAfter["desktop"] != "MyGame" || desksAfter["mygame"] != "800x600" {
		t.Fatalf("expected MyGame=800x600 restored, got exp=%+v desks=%+v", expAfter, desksAfter)
	}

	// Backslashes in registry string values are escaped for user.reg.
	if _, err := SetPrefixRegSection(pfx, `Software\\Wine\\Direct3D`, map[string]string{"Path": `C:\Games\Test`}); err != nil {
		t.Fatal(err)
	}
	d3dAfter, _ := ReadPrefixRegSection(pfx, `Software\\Wine\\Direct3D`)
	if d3dAfter["path"] != `C:\\Games\\Test` {
		t.Fatalf("expected escaped backslash value, got %q", d3dAfter["path"])
	}

	// filterWinetricksError strips boilerplate banner and keeps real error tail.
	raw := "Using winetricks 20250102 - sha256sum: abc\nExecuting w_do_call quartz\n----\nwarning: You are running winetricks-20250102, latest upstream is 2026\nsha256sum mismatch! Rename /tmp/foo and try again.\n"
	filtered := filterWinetricksError(raw)
	if strings.Contains(filtered, "Using winetricks") || !strings.Contains(filtered, "sha256sum mismatch") {
		t.Fatalf("unexpected filtered winetricks error: %q", filtered)
	}
}

func TestRunWinetricksRejectsProtonWithoutBin(t *testing.T) {
	dir := t.TempDir()
	// Provide fake winetricks and fake host wine so the test fails only if we
	// wrongly fall back to host wine on a Proton prefix.
	for _, name := range []string{"winetricks", "wine"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	s := FactorySettings(config.DefaultsSettings{})
	s.WinePrefix = filepath.Join(dir, "compatdata")
	s.WineVersion = config.WineVersion{Type: "proton", Bin: ""}
	eng := engine.NewManager(config.EnginesSettings{}, engine.NewRunner(slog.New(slog.DiscardHandler)))
	r := engine.NewRunner(slog.New(slog.DiscardHandler))

	for _, wt := range []string{WineProtonUmu, WineProtonDirect} {
		_, err := RunWinetricks(context.Background(), r, eng, s, wt, []string{"vcrun2022"})
		if err == nil || !strings.Contains(err.Error(), "wine_version.bin") {
			t.Fatalf("RunWinetricks(%s) err = %v, want error requiring wine_version.bin", wt, err)
		}
	}
}

func TestDLLOverrideStarPrefixAndDuplicateSectionUndoAndTimeouts(t *testing.T) {
	pfx := t.TempDir()
	// Duplicate [Software\\Wine] sections where the last one wins in Wine.
	content := "WINE REGISTRY Version 2\n\n" +
		"[Software\\\\Wine] 1\n\"Version\"=\"win7\"\n\n" +
		"[Software\\\\Wine] 2\n\"Version\"=\"win10\"\n\n" +
		"[Software\\\\Wine\\\\DllOverrides] 3\n\"*d3d11\"=\"builtin\"\n"
	if err := os.WriteFile(filepath.Join(pfx, "user.reg"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	prev, err := SetPrefixRegSection(pfx, `Software\\Wine`, map[string]string{"Version": "win11"})
	if err != nil {
		t.Fatal(err)
	}
	if prev["Version"] != "win10" {
		t.Fatalf("expected last duplicate occurrence win10 as prev, got %q", prev["Version"])
	}

	prevOv, err := SetPrefixDLLOverrides(pfx, map[string]string{"*d3d11": "native,builtin"})
	if err != nil {
		t.Fatal(err)
	}
	if prevOv["d3d11"] != "builtin" {
		t.Fatalf("expected *d3d11 override previous value builtin, got %+v", prevOv)
	}
	after, err := ReadPrefixDLLOverrides(pfx)
	if err != nil {
		t.Fatal(err)
	}
	if after["d3d11"] != "native,builtin" {
		t.Fatalf("expected d3d11=native,builtin, got %+v", after)
	}

	if winetricksPerVerbTimeout < 5*time.Minute || winetricksTotalTimeout < 20*time.Minute {
		t.Fatalf("winetricks timeouts too low: perVerb=%s total=%s", winetricksPerVerbTimeout, winetricksTotalTimeout)
	}
	if got := verbTimeout("vcrun2022"); got != winetricksHeavyVerbTimeout || got < 10*time.Minute {
		t.Fatalf("heavy verb timeout = %s, want >= 10m", got)
	}
	if got := verbTimeout("dotnet48"); got != winetricksHeavyVerbTimeout {
		t.Fatalf("dotnet48 timeout = %s, want %s", got, winetricksHeavyVerbTimeout)
	}
	if got := verbTimeout("quartz"); got != winetricksPerVerbTimeout {
		t.Fatalf("standard verb timeout = %s, want %s", got, winetricksPerVerbTimeout)
	}
}
