package opti

import (
	"os"
	"path/filepath"
	"testing"
)

// TestReinstallBacksUpGameUpdatedHook reproduces the real data loss: the game
// rewrites its hook DLL after Hikari's first install, and the second install
// used to keep the stale first backup. Uninstall then restored the pre-update
// DLL and the game's own update was gone.
func TestReinstallBacksUpGameUpdatedHook(t *testing.T) {
	versionDir := fakeReleaseDir(t)
	gameDir := t.TempDir()
	hook := filepath.Join(gameDir, "dxgi.dll")
	bak := filepath.Join(gameDir, BackupDir, "dxgi.dll")

	if err := os.WriteFile(hook, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "payload")
	assertFileContent(t, bak, "original")

	// the game updates its own hook DLL after Hikari installed
	if err := os.WriteFile(hook, []byte("game-update"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "payload")
	assertFileContent(t, bak, "game-update")

	if err := RemoveFromGameDir(gameDir); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "game-update")
}

// TestReinstallKeepsOriginalBackupWhenHookIsPayload is the other half of the
// rule: when nothing touched our payload, the first backup (the game's own
// DLL) must survive a reinstall untouched.
func TestReinstallKeepsOriginalBackupWhenHookIsPayload(t *testing.T) {
	versionDir := fakeReleaseDir(t)
	gameDir := t.TempDir()
	hook := filepath.Join(gameDir, "dxgi.dll")
	bak := filepath.Join(gameDir, BackupDir, "dxgi.dll")

	if err := os.WriteFile(hook, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "payload")
	assertFileContent(t, bak, "original")
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(b) != want {
		t.Fatalf("%s = %q, want %q", path, b, want)
	}
}

// TestReinstallAfterHikariUpgradeKeepsTheGamesBackup: upgrading Hikari replaces
// the release payload, so the hook on disk (the previous payload) differs from
// the incoming one. It is still our file, not the game's, and the manifest hash
// has to say so; otherwise the upgrade overwrites the game's own backup with
// the old payload and uninstall restores that instead.
func TestReinstallAfterHikariUpgradeKeepsTheGamesBackup(t *testing.T) {
	gameDir := t.TempDir()
	hook := filepath.Join(gameDir, "dxgi.dll")
	bak := filepath.Join(gameDir, BackupDir, "dxgi.dll")

	v1 := t.TempDir()
	if err := os.WriteFile(filepath.Join(v1, "OptiScaler.dll"), []byte("payload-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	v2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(v2, "OptiScaler.dll"), []byte("payload-v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(hook, []byte("game-original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CopyVersionTree(v1, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, bak, "game-original")

	if err := CopyVersionTree(v2, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "payload-v2")
	assertFileContent(t, bak, "game-original")

	if err := RemoveFromGameDir(gameDir); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, hook, "game-original")
}

// The manifest sits in the game folder, so it is not trustworthy input. A
// damaged or hand-edited injection_dll must never be joined onto the game
// directory: an empty value made hook == gameDir, and a traversal could rename
// or delete a file outside the install.
func TestRemoveFromGameDirRejectsBadManifestHook(t *testing.T) {
	for _, bad := range []string{"", "..", "../../victim.dll", "not-a-hook.exe"} {
		gameDir := t.TempDir()
		body := `{"version":"v1","injection_dll":"` + bad + `"}`
		if err := os.WriteFile(filepath.Join(gameDir, ManifestFile), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(filepath.Dir(gameDir), "victim.dll")
		if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := RemoveFromGameDir(gameDir); err == nil {
			t.Fatalf("RemoveFromGameDir accepted injection_dll %q", bad)
		}
		if _, err := os.Stat(victim); err != nil {
			t.Fatalf("injection_dll %q removed a file outside the game dir: %v", bad, err)
		}
	}
}

func TestRemoveFromGameDirUsesManifestFiles(t *testing.T) {
	versionDir := t.TempDir()
	// Custom file not in the legacy hardcoded extras list, plus a nested file.
	if err := os.WriteFile(filepath.Join(versionDir, "OptiScaler.dll"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "custom_release_helper.dll"), []byte("helper"), 0o644); err != nil {
		t.Fatal(err)
	}
	nestedDir := filepath.Join(versionDir, "CustomSub", "Deep")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "data.bin"), []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	gameDir := t.TempDir()
	// A user file inside CustomSub must survive uninstall (only empty dirs are removed).
	userKeep := filepath.Join(gameDir, "CustomSub", "user.cfg")
	if err := os.MkdirAll(filepath.Dir(userKeep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userKeep, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	m, ok := ReadManifest(gameDir)
	if !ok || len(m.Files) != 2 {
		t.Fatalf("manifest Files = %+v, want 2 tracked files", m.Files)
	}
	if err := RemoveFromGameDir(gameDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "custom_release_helper.dll")); !os.IsNotExist(err) {
		t.Fatal("manifest-tracked custom file was not removed")
	}
	if _, err := os.Stat(filepath.Join(gameDir, "CustomSub", "Deep")); !os.IsNotExist(err) {
		t.Fatal("emptied nested dir CustomSub/Deep was not removed")
	}
	if _, err := os.Stat(userKeep); err != nil {
		t.Fatalf("user file in shared subdir was removed: %v", err)
	}

	// Legacy manifest without Files still cleans the legacy list.
	legacyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacyDir, ManifestFile), []byte(`{"version":"v0","injection_dll":"dxgi.dll"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, "fakenvapi.dll"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFromGameDir(legacyDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(legacyDir, "fakenvapi.dll")); !os.IsNotExist(err) {
		t.Fatal("legacy manifest fallback did not remove fakenvapi.dll")
	}
}

func TestCopyAndRemoveCaseInsensitiveHookAndPreexistingFiles(t *testing.T) {
	versionDir := fakeReleaseDir(t)
	gameDir := t.TempDir()

	// Pre-existing uppercase hook and pre-existing non-hook file (fakenvapi.dll).
	if err := os.WriteFile(filepath.Join(gameDir, "DXGI.DLL"), []byte("game-dxgi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gameDir, "fakenvapi.dll"), []byte("game-fakenvapi"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CopyVersionTree(versionDir, gameDir, "dxgi.dll"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(gameDir, "DXGI.DLL")); !os.IsNotExist(err) {
		t.Fatal("mixed-case DXGI.DLL should have been moved into backup")
	}
	assertFileContent(t, filepath.Join(gameDir, "dxgi.dll"), "payload")
	assertFileContent(t, filepath.Join(gameDir, "fakenvapi.dll"), "nvapi")
	assertFileContent(t, filepath.Join(gameDir, BackupDir, "fakenvapi.dll"), "game-fakenvapi")

	if err := RemoveFromGameDir(gameDir); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, filepath.Join(gameDir, "dxgi.dll"), "game-dxgi")
	assertFileContent(t, filepath.Join(gameDir, "fakenvapi.dll"), "game-fakenvapi")
}

func TestConfigureINIHonorsSpoofDLSSForUnknownVendor(t *testing.T) {
	gameDir := t.TempDir()
	ini := filepath.Join(gameDir, "OptiScaler.ini")
	if err := os.WriteFile(ini, []byte("[Upscalers]\nDx11Upscaler=auto\nDx12Upscaler=auto\nVulkanUpscaler=auto\n[Spoofing]\nDxgi=false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureINI(gameDir, InstallOptions{SpoofDLSS: true}, GPU{Vendor: "Unknown"}); err != nil {
		t.Fatal(err)
	}
	if got := IniGet(ini, "Spoofing", "Dxgi"); got != "auto" {
		t.Fatalf("Spoofing.Dxgi = %q, want auto when SpoofDLSS=true on Unknown vendor", got)
	}
}
