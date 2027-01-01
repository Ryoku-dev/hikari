package slsteam

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func releaseZip(t *testing.T, setup string, elf byte) ([]byte, string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string][]byte{
		"slsteam-moon-345/setup.sh":        []byte(setup),
		"slsteam-moon-345/bin/SLSsteam.so": {0x7f, 'E', 'L', 'F', elf, 1, 1, 1},
		"slsteam-moon-345/res/config.yaml": []byte("DisableFamilyShareLock: yes\n"),
	}
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()
	sum := sha256.Sum256(payload)
	return payload, hex.EncodeToString(sum[:])
}

func TestInstallVerifiesManifestHashAndRunsSetup(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("SLSSTEAM_CONFIG_HOME", "")
	t.Setenv("SLSSTEAM_DATA_HOME", "")
	steam := filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steam, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(steam, "steamrt64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(steam, "steamrt64", "steamclient.so"), []byte{0x7f, 'E', 'L', 'F', 2}, 0o644); err != nil {
		t.Fatal(err)
	}

	payload, sha := releaseZip(t, "#!/bin/sh\necho hi\n", 2)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"components": map[string]any{
					"slsteam-moon": map[string]any{"tag": "v3.45", "url": srv.URL + "/release.zip", "sha256": sha},
				},
			})
		case "/release.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ran := false
	cl := New()
	cl.ManifestURL = srv.URL + "/manifest.json"
	cl.FallbackURL = ""
	cl.SetupRunner = func(ctx context.Context, setup, dir string, onLine func(string)) error {
		ran = true
		onLine("stub setup")
		dataDir, err := DataDir()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dataDir, "SLSsteam.so"), []byte{0x7f, 'E', 'L', 'F', 2}, 0o644)
	}

	var lines []string
	st, err := cl.Install(context.Background(), func(line string) { lines = append(lines, line) })
	if err != nil {
		t.Fatal(err)
	}
	if !ran || len(lines) == 0 {
		t.Fatal("setup was not run or no progress was reported")
	}
	if !st.Installed {
		t.Fatalf("status did not report installed: %+v", st)
	}
	cfg, err := os.ReadFile(filepath.Join(st.ConfigDir, "config.yaml"))
	if err != nil || !strings.Contains(string(cfg), "DisableFamilyShareLock") {
		t.Fatalf("default config.yaml not seeded: %q %v", cfg, err)
	}
}

func TestInstallRejectsWrongHashAnd32BitPayload(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("SLSSTEAM_CONFIG_HOME", "")
	steam := filepath.Join(home, ".local", "share", "Steam")
	_ = os.MkdirAll(filepath.Join(steam, "steamapps"), 0o755)
	_ = os.MkdirAll(filepath.Join(steam, "steamrt64"), 0o755)
	_ = os.WriteFile(filepath.Join(steam, "steamrt64", "steamclient.so"), []byte{0x7f, 'E', 'L', 'F', 2}, 0o644)

	payload, _ := releaseZip(t, "#!/bin/sh\n", 2)
	var badHash string
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"components": map[string]any{
					"slsteam-moon": map[string]any{"tag": "v3.45", "url": srv.URL + "/release.zip", "sha256": badHash},
				},
			})
		case "/release.zip":
			_, _ = w.Write(payload)
		}
	}))
	defer srv.Close()

	cl := New()
	cl.ManifestURL = srv.URL + "/manifest.json"
	cl.FallbackURL = ""
	badHash = strings.Repeat("0", 64)
	if _, err := cl.Install(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch, got %v", err)
	}

	// valid hash, wrong ELF class -> reject before setup runs
	payload32, sha32 := releaseZip(t, "#!/bin/sh\n", 1)
	payload, badHash = payload32, sha32
	setupRan := false
	cl.SetupRunner = func(context.Context, string, string, func(string)) error {
		setupRan = true
		return nil
	}
	if _, err := cl.Install(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "64-bit") {
		t.Fatalf("expected 64-bit payload rejection, got %v", err)
	}
	if setupRan {
		t.Fatal("setup ran on a 32-bit payload")
	}
}

func TestExtractReleaseRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("../evil.sh")
	_, _ = w.Write([]byte("nope"))
	_ = zw.Close()
	zipPath := filepath.Join(t.TempDir(), "x.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := extractRelease(zipPath, t.TempDir()); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
}

func TestSteamRootAcceptsNativeLayoutsRejectsFlatpakOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Debian root (steam.sh present) beats the bare steamapps root earlier
	debian := filepath.Join(home, ".steam", "debian-installation")
	if err := os.MkdirAll(filepath.Join(debian, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(debian, "steam.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(home, ".steam", "steam")
	if err := os.MkdirAll(filepath.Join(bare, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := SteamRoot(); err != nil || got != debian {
		t.Fatalf("SteamRoot = %q, %v; want %q", got, err, debian)
	}

	// no steam.sh: bare steamapps root still works
	if err := os.RemoveAll(debian); err != nil {
		t.Fatal(err)
	}
	if got, err := SteamRoot(); err != nil || got != bare {
		t.Fatalf("fallback SteamRoot = %q, %v; want %q", got, err, bare)
	}

	// Flatpak-only Steam: reject clearly, not a native root
	if err := os.RemoveAll(filepath.Join(home, ".steam")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".var", "app", "com.valvesoftware.Steam"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := SteamRoot(); err == nil || !strings.Contains(err.Error(), "Flatpak") {
		t.Fatalf("Flatpak-only SteamRoot error = %v", err)
	}
	if _, err := SteamLibraries(); err == nil || !strings.Contains(err.Error(), "Flatpak") {
		t.Fatalf("Flatpak-only SteamLibraries error = %v", err)
	}
}

func TestConfigDirMirrorsUpstreamEnvironment(t *testing.T) {
	if got, ok := slsteamConfigDir("/xdg/conf", "/home/u"); !ok || got != "/xdg/conf/SLSsteam" {
		t.Fatalf("XDG config dir = %q, %v", got, ok)
	}
	if got, ok := slsteamConfigDir("", "/home/u"); !ok || got != "/home/u/.config/SLSsteam" {
		t.Fatalf("empty XDG config dir = %q, %v", got, ok)
	}
	if _, ok := slsteamConfigDir("", ""); ok {
		t.Fatal("empty XDG and HOME resolved a config dir")
	}

	// main steam beats an injected helper even with a different private env;
	// between two main processes, injected wins
	procs := []steamProcEnv{
		{Comm: "steamwebhelper", Injected: true, Env: map[string]string{"XDG_CONFIG_HOME": "/helper", "HOME": "/h"}},
		{Comm: "steam", Env: map[string]string{"HOME": "/main"}},
	}
	if got, ok := selectSteamProcessConfigDir(procs); !ok || got != "/main/.config/SLSsteam" {
		t.Fatalf("selected config dir = %q, %v", got, ok)
	}
	procs = []steamProcEnv{
		{Comm: "steam", Env: map[string]string{"XDG_CONFIG_HOME": "/plain"}},
		{Comm: "steam", Injected: true, Env: map[string]string{"XDG_CONFIG_HOME": "/injected"}},
	}
	if got, ok := selectSteamProcessConfigDir(procs); !ok || got != "/injected/SLSsteam" {
		t.Fatalf("injected main config dir = %q, %v", got, ok)
	}
	if _, ok := selectSteamProcessConfigDir([]steamProcEnv{{Comm: "steam", Env: map[string]string{}}}); ok {
		t.Fatal("process with no HOME/XDG_CONFIG_HOME selected a config dir")
	}
}

func TestStopSteamSkipsWrapperAndShimLaunchers(t *testing.T) {
	dir := t.TempDir()
	wrapper := filepath.Join(dir, "wrapper")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec /usr/bin/steam \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "steam-link")
	if err := os.Symlink(wrapper, link); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(dir, "steam-shim")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\n"+slsteamShimTag+"\nexec wrapper \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "steam-real")
	if err := os.WriteFile(real, []byte("#!/bin/sh\necho real\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	own := func(p string) bool { return isOwnSteamLauncher(p, wrapper) }
	if got := selectSteamShutdownLauncher([]string{link, shim, real}, executableFile, own); got != real {
		t.Fatalf("shutdown launcher = %q, want %q", got, real)
	}
	if got := selectSteamShutdownLauncher([]string{link, shim}, executableFile, own); got != "" {
		t.Fatalf("shutdown launcher with only own launchers = %q", got)
	}
}

func TestDownloadFallsBackToManifestPathOnMirror(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	payload := []byte("slsteam-release-payload")
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])
	relPath := "releases/slsteam-moon/v3.45/" + sha + "/slsteam-moon-linux-345-x86_64.zip"

	primaryHits, mirrorHits := 0, 0
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits++
		http.NotFound(w, r)
	}))
	defer primary.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+relPath {
			http.NotFound(w, r)
			return
		}
		mirrorHits++
		_, _ = w.Write(payload)
	}))
	defer mirror.Close()

	cl := New()
	cl.ManifestURL = primary.URL + "/manifest.json"
	cl.FallbackURL = mirror.URL + "/manifest.json"
	rel := Release{
		Tag:    "v3.45",
		Path:   relPath,
		URL:    primary.URL + "/" + relPath,
		SHA256: sha,
	}
	dest := filepath.Join(t.TempDir(), "release.zip")
	if err := cl.download(context.Background(), rel, dest, nil); err != nil {
		t.Fatalf("mirror fallback failed: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch: %q %v", got, err)
	}
	if primaryHits != 1 || mirrorHits != 1 {
		t.Fatalf("hits primary=%d mirror=%d, want 1 and 1", primaryHits, mirrorHits)
	}
}

func TestExtractReleaseSymlinksAndTraversal(t *testing.T) {
	writeZip := func(fn func(*zip.Writer)) string {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		fn(zw)
		_ = zw.Close()
		p := filepath.Join(t.TempDir(), "rel.zip")
		if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	goodZip := writeZip(func(zw *zip.Writer) {
		w, _ := zw.Create("pkg/lib/real.so")
		_, _ = w.Write([]byte("elf"))
		hdr := &zip.FileHeader{Name: "pkg/lib/link.so", Method: zip.Store}
		hdr.SetMode(os.ModeSymlink | 0o777)
		sw, _ := zw.CreateHeader(hdr)
		_, _ = sw.Write([]byte("real.so"))
	})
	root, err := extractRelease(goodZip, t.TempDir())
	if err != nil {
		t.Fatalf("extractRelease valid symlink: %v", err)
	}
	target, err := os.Readlink(filepath.Join(root, "lib", "link.so"))
	if err != nil || target != "real.so" {
		t.Fatalf("symlink = %q (%v), want real.so", target, err)
	}

	for _, bad := range []string{"/etc/passwd", "../../../escape"} {
		badZip := writeZip(func(zw *zip.Writer) {
			hdr := &zip.FileHeader{Name: "pkg/bad", Method: zip.Store}
			hdr.SetMode(os.ModeSymlink | 0o777)
			sw, _ := zw.CreateHeader(hdr)
			_, _ = sw.Write([]byte(bad))
		})
		if _, err := extractRelease(badZip, t.TempDir()); err == nil {
			t.Fatalf("unsafe symlink %q must be rejected", bad)
		}
	}
}

func TestFetchManifestChecksHTTPStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"components":{"slsteam-moon":{"tag":"v1"}}}`))
	}))
	defer srv.Close()

	cl := New()
	cl.ManifestURL = srv.URL
	cl.FallbackURL = ""
	if _, err := cl.FetchManifest(context.Background()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected HTTP 500 error, got %v", err)
	}
}
