package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Regression: ensureDaemon used to clear "starting" as soon as startDaemon
// returned, but spawn detaches and returns at once, so every retry (about every
// 0.5s while the socket is absent) spawned another daemon. A slow start piled
// up dozens of siblings. A window must start the daemon at most once while the
// process it started is alive, and only start another after that one exits.
func TestEnsureDaemonSpawnsOnceWhileTheChildLives(t *testing.T) {
	dir := t.TempDir()
	count := filepath.Join(dir, "spawns")
	release := filepath.Join(dir, "release")
	hikarid := filepath.Join(dir, "hikarid")
	script := "#!/bin/sh\n" +
		"printf 'x\\n' >> \"" + count + "\"\n" +
		"while [ ! -e \"" + release + "\" ]; do sleep 0.02; done\n"
	if err := os.WriteFile(hikarid, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// A fake systemctl that fails, so startDaemon falls through to PATH and
	// never touches the real user service.
	systemctl := filepath.Join(dir, "systemctl")
	if err := os.WriteFile(systemctl, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("APPIMAGE", "")
	// Let every spawned child exit when the test ends, even on failure.
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("x"), 0o600) })

	l := &link{socket: filepath.Join(dir, "absent.sock"), emit: func(string, any) {}}

	countLines := func() int {
		b, err := os.ReadFile(count)
		if err != nil {
			return 0
		}
		return strings.Count(string(b), "\n")
	}
	waitFor := func(cond func() bool, msg string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(msg)
	}

	l.ensureDaemon()
	waitFor(func() bool { return countLines() >= 1 }, "the first daemon never spawned")
	// Repeated retries while it lives must not spawn another.
	for i := 0; i < 5; i++ {
		l.ensureDaemon()
		time.Sleep(20 * time.Millisecond)
	}
	if n := countLines(); n != 1 {
		t.Fatalf("spawned %d daemons while the first was alive, want 1", n)
	}

	// Let the first exit; only then may a retry start another.
	if err := os.WriteFile(release, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.child == nil
	}, "the link never noticed the daemon exit")
	l.ensureDaemon()
	waitFor(func() bool { return countLines() >= 2 }, "a retry after exit never spawned a new daemon")
	if n := countLines(); n != 2 {
		t.Fatalf("spawned %d daemons total, want 2", n)
	}
}

func envMap(env []string) map[string]string {
	m := make(map[string]string, len(env))
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok {
			m[k] = v
		}
	}
	return m
}

func TestCleanDaemonEnvRestoresOriginalLDLibraryPath(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"HOME=/home/user",
		"QT_PLUGIN_PATH=/tmp/.mount_hikari/usr/plugins",
		"QML2_IMPORT_PATH=/tmp/.mount_hikari/usr/qml",
		"QML_IMPORT_PATH=/tmp/.mount_hikari/usr/qml",
		"LD_LIBRARY_PATH=/tmp/.mount_hikari/usr/lib:/opt/custom/lib",
		"HIKARI_ORIG_LD_LIBRARY_PATH=/opt/custom/lib",
		"HIKARI_ORIG_LD_LIBRARY_PATH_SET=1",
	}
	got := envMap(cleanDaemonEnv(in, "/tmp/.mount_hikari"))
	want := map[string]string{
		"PATH":            "/usr/bin",
		"HOME":            "/home/user",
		"LD_LIBRARY_PATH": "/opt/custom/lib",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanDaemonEnv = %#v, want %#v", got, want)
	}
}

func TestCleanDaemonEnvUnsetsOriginallyUnsetLDLibraryPath(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"QT_PLUGIN_PATH=/tmp/.mount_hikari/usr/plugins",
		"QML2_IMPORT_PATH=/tmp/.mount_hikari/usr/qml",
		"QML_IMPORT_PATH=/tmp/.mount_hikari/usr/qml",
		"LD_LIBRARY_PATH=/tmp/.mount_hikari/usr/lib",
		"HIKARI_ORIG_LD_LIBRARY_PATH=",
		"HIKARI_ORIG_LD_LIBRARY_PATH_SET=0",
	}
	got := envMap(cleanDaemonEnv(in, "/tmp/.mount_hikari"))
	want := map[string]string{
		"PATH": "/usr/bin",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cleanDaemonEnv = %#v, want %#v", got, want)
	}
}

func TestCleanDaemonEnvFallbackStripsAppImagePaths(t *testing.T) {
	in := []string{
		"PATH=/usr/bin",
		"QT_PLUGIN_PATH=/app/usr/plugins",
		"LD_LIBRARY_PATH=/app/usr/lib:/tmp/.mount_xyz/usr/lib:/usr/local/lib",
	}
	got := envMap(cleanDaemonEnv(in, "/app"))
	if got["LD_LIBRARY_PATH"] != "/usr/local/lib" {
		t.Fatalf("LD_LIBRARY_PATH = %q, want /usr/local/lib", got["LD_LIBRARY_PATH"])
	}
	if _, ok := got["QT_PLUGIN_PATH"]; ok {
		t.Fatalf("QT_PLUGIN_PATH leaked: %q", got["QT_PLUGIN_PATH"])
	}

	onlyAppImage := []string{
		"PATH=/usr/bin",
		"LD_LIBRARY_PATH=/app/usr/lib:/tmp/.mount_xyz/usr/lib",
	}
	got2 := envMap(cleanDaemonEnv(onlyAppImage, "/app"))
	if _, ok := got2["LD_LIBRARY_PATH"]; ok {
		t.Fatalf("LD_LIBRARY_PATH should be removed when empty after stripping, got %q", got2["LD_LIBRARY_PATH"])
	}
}
