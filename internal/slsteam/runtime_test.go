package slsteam

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func isolateRuntime(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))
	t.Setenv("SLSSTEAM_CONFIG_HOME", "")
	t.Setenv("SLSSTEAM_DATA_HOME", "")
	if err := os.MkdirAll(filepath.Join(home, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestRuntimeBaseAndContractPrivacy(t *testing.T) {
	home := isolateRuntime(t)
	base, err := RuntimeBase()
	if err != nil {
		t.Fatal(err)
	}
	if base != filepath.Join(home, "run", "SLSsteam") {
		t.Fatalf("unexpected runtime base %q", base)
	}
	// relative XDG_RUNTIME_DIR falls back under HOME/.cache, never /tmp
	t.Setenv("XDG_RUNTIME_DIR", "relative")
	base, err = RuntimeBase()
	if err != nil {
		t.Fatal(err)
	}
	if base != filepath.Join(home, ".cache", "SLSsteam") {
		t.Fatalf("expected HOME fallback, got %q", base)
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "run"))

	path, err := PrepareContract()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(base, "api") {
		// base was set to .cache above; reset to the temp dir
		path2, err := PrepareContract()
		if err != nil {
			t.Fatal(err)
		}
		if path2 != filepath.Join(home, "run", "SLSsteam", "api") {
			t.Fatalf("unexpected contract path %q", path2)
		}
	}
	path, err = ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
		t.Fatalf("contract file mode = %v, want regular 0600", fi.Mode())
	}
	dirFi, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if !dirFi.IsDir() || dirFi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("contract dir mode = %v, want private", dirFi.Mode())
	}
	firstInode := inodeOf(t, path)

	// private file exists: reused, same inode
	if _, err := PrepareContract(); err != nil {
		t.Fatal(err)
	}
	if inodeOf(t, path) != firstInode {
		t.Fatal("PrepareContract replaced an existing private contract file")
	}

	// non-private file gets replaced (keep an fd open so the OS cannot
	// recycle the unlinked inode number immediately on ext4/tmpfs)
	if err := os.WriteFile(path, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	oldFile, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer oldFile.Close()
	if _, err := PrepareContract(); err != nil {
		t.Fatal(err)
	}
	fi, err = os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("contract file not recreated private: %v", fi.Mode())
	}
	if inodeOf(t, path) == firstInode {
		t.Fatal("non-private contract file was reused instead of replaced")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Fatalf("replaced contract file kept old contents: %q", data)
	}

	// symlink at the contract path: refused, never followed
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "target"), path); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareContract(); err == nil {
		t.Fatal("symlink contract path was accepted")
	}

	// non-private dir: refused
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if err := os.MkdirAll(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "SLSsteam"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareContract(); err == nil {
		t.Fatal("group/world-accessible runtime directory was accepted")
	}
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("no stat_t")
	}
	return st.Ino
}

func TestWriteInstallAndClearContract(t *testing.T) {
	isolateRuntime(t)
	if err := WriteInstall("1091500"); err != nil {
		t.Fatal(err)
	}
	path, err := ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	inode := inodeOf(t, path)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "install|1091500|0\n" {
		t.Fatalf("contract = %q", b)
	}
	if err := WriteInstallTo("1002", 2); err != nil {
		t.Fatal(err)
	}
	if inodeOf(t, path) != inode {
		t.Fatal("command write renamed/replaced the contract file")
	}
	b, _ = os.ReadFile(path)
	if string(b) != "install|1002|2\n" {
		t.Fatalf("contract = %q", b)
	}
	if err := ClearContract(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("contract after clear = %q", b)
	}
	for _, bad := range []string{"", "abc", "1|2", "1091500\ninstall|1|0", "0"} {
		if err := WriteInstall(bad); err == nil {
			t.Fatalf("WriteInstall accepted %q", bad)
		}
	}
}

func TestEnableAPIPreservesConfigLines(t *testing.T) {
	home := isolateRuntime(t)
	cfgDir := filepath.Join(home, "custom-sls")
	t.Setenv("SLSSTEAM_CONFIG_HOME", cfgDir)
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfgDir, "config.yaml")
	original := strings.Join([]string{
		"# comment",
		"DisableFamilyShareLock: yes",
		"API: no",
		"ManifestPins:",
		"  1091500:",
		"    locked: true",
		"    depots:",
		"      1091501: \"8257246828900712620\"",
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	gotPath, err := EnableAPI()
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != path {
		t.Fatalf("EnableAPI path = %q", gotPath)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !strings.Contains(text, "\nAPI: yes\n") {
		t.Fatalf("API was not enabled: %s", text)
	}
	for _, keep := range []string{"# comment", "DisableFamilyShareLock: yes", "ManifestPins:", "1091501: \"8257246828900712620\""} {
		if !strings.Contains(text, keep) {
			t.Fatalf("lost config line %q: %s", keep, text)
		}
	}
	if strings.Contains(text, "API: no") {
		t.Fatal("old API line survived")
	}
	// already yes: no duplicate line
	if _, err := EnableAPI(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if strings.Count(string(b), "API:") != 1 {
		t.Fatalf("duplicate API line: %s", b)
	}

	// missing API line gets appended; missing config gets created
	if err := os.WriteFile(path, []byte("LogLevel: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EnableAPI(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if string(b) != "LogLevel: 2\nAPI: yes\n" {
		t.Fatalf("append result = %q", b)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := EnableAPI(); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if string(b) != "API: yes\n" {
		t.Fatalf("new config = %q", b)
	}
}

func TestFindAppManifestAcrossLibraries(t *testing.T) {
	home := isolateRuntime(t)
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	extLib := filepath.Join(t.TempDir(), "external-library")
	for _, dir := range []string{
		filepath.Join(steamRoot, "steamapps"),
		filepath.Join(extLib, "steamapps"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// t.TempDir() and HOME both sit under /tmp here; the external library path
	// is absolute, which is all the VDF parser cares about.
	libraryfolders := `"libraryfolders"
{
	"0"
	{
		"path"		"` + steamRoot + `"
	}
	"1"
	{
		"path"		"` + extLib + `"
	}
}
`
	if err := os.WriteFile(filepath.Join(steamRoot, "steamapps", "libraryfolders.vdf"), []byte(libraryfolders), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `"AppState"
{
	"appid"		"1091500"
	"name"		"Cyberpunk 2077"
	"StateFlags"		"1026"
	"installdir"		"Cyberpunk 2077"
	"BytesToDownload"		"1000"
	"BytesDownloaded"		"250"
	"SizeOnDisk"		"0"
	"InstalledDepots"
	{
	}
}
`
	if err := os.WriteFile(filepath.Join(steamRoot, "steamapps", "appmanifest_1091500.acf"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	extManifest := strings.ReplaceAll(manifest, "1091500", "1002")
	if err := os.WriteFile(filepath.Join(extLib, "steamapps", "appmanifest_1002.acf"), []byte(extManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	libs, err := SteamLibraries()
	if err != nil {
		t.Fatal(err)
	}
	foundExt := false
	for _, lib := range libs {
		if lib == extLib {
			foundExt = true
		}
	}
	if !foundExt {
		t.Fatalf("external library not discovered: %v", libs)
	}

	m, err := FindAppManifest("1091500")
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "Cyberpunk 2077" || m.InstallDir != "Cyberpunk 2077" ||
		m.StateFlags != 1026 || m.BytesToDownload != 1000 || m.BytesDownloaded != 250 {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	if m.ContentReady() {
		t.Fatal("update-required manifest reported content ready")
	}
	if pct := m.Percent(); pct < 24.9 || pct > 25.1 {
		t.Fatalf("percent = %v, want 25", pct)
	}

	mExt, err := FindAppManifest("1002")
	if err != nil {
		t.Fatal(err)
	}
	if mExt.LibraryPath != extLib {
		t.Fatalf("external manifest library = %q, want %q", mExt.LibraryPath, extLib)
	}

	if _, err := FindAppManifest("999999"); !errors.Is(err, ErrAppManifestNotFound) {
		t.Fatalf("missing manifest error = %v", err)
	}

	// finished install: flags, bytes, depot, non-empty content dir
	done := strings.NewReplacer(
		`"StateFlags"		"1026"`, `"StateFlags"		"4"`,
		`"BytesDownloaded"		"250"`, `"BytesDownloaded"		"1000"`,
		`"SizeOnDisk"		"0"`, `"SizeOnDisk"		"1000"`,
		`"InstalledDepots"
	{
	}`, `"InstalledDepots"
	{
		"1091501"
		{
			"manifest"		"8257246828900712620"
			"size"		"1000"
		}
	}`,
	).Replace(manifest)
	if err := os.WriteFile(filepath.Join(steamRoot, "steamapps", "appmanifest_1091500.acf"), []byte(done), 0o644); err != nil {
		t.Fatal(err)
	}
	contentDir := filepath.Join(steamRoot, "steamapps", "common", "Cyberpunk 2077")
	if err := os.MkdirAll(contentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err = FindAppManifest("1091500")
	if err != nil {
		t.Fatal(err)
	}
	if m.ContentReady() {
		t.Fatal("empty content directory reported ready")
	}
	if err := os.WriteFile(filepath.Join(contentDir, "game.bin"), []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err = FindAppManifest("1091500")
	if err != nil {
		t.Fatal(err)
	}
	if !m.ContentReady() || m.Percent() != 100 {
		t.Fatalf("finished manifest not ready: %+v pct=%v", m, m.Percent())
	}
	if len(m.InstalledDepots) != 1 || m.InstalledDepots["1091501"] != "8257246828900712620" {
		t.Fatalf("installed depots = %+v", m.InstalledDepots)
	}

	// flags say installed but no content dir: not ready
	if err := os.RemoveAll(contentDir); err != nil {
		t.Fatal(err)
	}
	if m.ContentReady() {
		t.Fatal("manifest without content directory reported ready")
	}

	// Steam ORs Fully Installed (4) with Files Missing (32) on an empty dir;
	// that is not finished content.
	filesMissing := strings.NewReplacer(
		`"StateFlags"		"4"`, `"StateFlags"		"36"`,
		`"SizeOnDisk"		"1000"`, `"SizeOnDisk"		"0"`,
		`"InstalledDepots"
	{
		"1091501"
		{
			"manifest"		"8257246828900712620"
			"size"		"1000"
		}
	}`, `"InstalledDepots"
	{
	}`,
	).Replace(done)
	if err := os.WriteFile(filepath.Join(steamRoot, "steamapps", "appmanifest_1091500.acf"), []byte(filesMissing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(contentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	m, err = FindAppManifest("1091500")
	if err != nil {
		t.Fatal(err)
	}
	if m.Installed() || m.ContentReady() || m.Percent() != 99.9 {
		t.Fatalf("missing-files empty manifest reported ready: %+v pct=%v", m, m.Percent())
	}
}

func TestSteamlessStatusLayouts(t *testing.T) {
	home := isolateRuntime(t)
	dataDir := filepath.Join(home, "slsdata")
	t.Setenv("SLSSTEAM_DATA_HOME", dataDir)
	if st := SteamlessStatus(); st.Ready {
		t.Fatalf("expected not ready with no tools: %+v", st)
	}
	// the tools/ layout setup.sh installs
	script := filepath.Join(dataDir, "tools", "steamstub-bypass", "run-steamless.sh")
	bin := filepath.Join(dataDir, "tools", "steamless-bin", "Steamless.CLI.exe")
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st := SteamlessStatus(); st.Ready {
		t.Fatal("ready with script only")
	}
	if err := os.WriteFile(bin, []byte("exe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := SteamlessStatus(); !st.Ready || st.Script != script || st.Binary != bin {
		t.Fatalf("tools layout not detected: %+v", st)
	}
}
