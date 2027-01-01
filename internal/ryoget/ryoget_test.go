package ryoget

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeRyoget(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "ryoget")
	if err := os.WriteFile(p, []byte("#!/bin/sh\nset -eu\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDownloadFileProgressAndCleanup(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "log")
	stateDir := t.TempDir()
	fake := writeFakeRyoget(t, `
STATE_DIR="`+stateDir+`"
LOG="`+logFile+`"
cmd="$1"
shift
echo "$cmd $*" >> "$LOG"
case "$cmd" in
  add)
    url="$1"
    shift
    dir=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--dir" ]; then dir="$2"; shift 2; else shift; fi
    done
    echo "$dir" > "$STATE_DIR/dir"
    echo 0 > "$STATE_DIR/count"
    printf "abc123\tpayload.bin\n"
    ;;
  list)
    dir="$(cat "$STATE_DIR/dir")"
    n="$(cat "$STATE_DIR/count")"
    n=$((n + 1))
    echo "$n" > "$STATE_DIR/count"
    if [ "$n" -eq 1 ]; then
      printf '[{"id":"abc123","name":"payload.bin","dir":"%s","path":"%s/payload.bin","size":12,"done":6,"speed":6,"eta":1,"state":"active","error":null}]\n' "$dir" "$dir"
    else
      printf "hello world!" > "$dir/payload.bin"
      printf '[{"id":"abc123","name":"payload.bin","dir":"%s","path":"%s/payload.bin","size":12,"done":12,"speed":0,"eta":-1,"state":"done","error":null}]\n' "$dir" "$dir"
    fi
    ;;
  cancel|remove)
    exit 0
    ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	orig := pollInterval
	pollInterval = 5 * time.Millisecond
	t.Cleanup(func() { pollInterval = orig })

	dest := filepath.Join(t.TempDir(), "out.bin")
	var seen []Progress
	if err := DownloadFile(context.Background(), "https://example.test/payload.bin", dest, 1024, func(p Progress) {
		seen = append(seen, p)
	}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello world!" {
		t.Fatalf("content = %q, want %q", got, "hello world!")
	}
	if len(seen) < 2 || seen[0].Percent != 50 || seen[len(seen)-1].Percent != 100 {
		t.Fatalf("progress = %+v", seen)
	}
	logData, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logData), "remove abc123") {
		t.Fatalf("expected cleanup remove in log:\n%s", logData)
	}
}

func TestDownloadFileRejectsErrorObject(t *testing.T) {
	fake := writeFakeRyoget(t, `
case "$1" in
  add) printf "err1\tx.bin\n" ;;
  list) printf '[{"id":"err1","state":"error","error":{"code":"network","message":"connection refused"}}]\n' ;;
  remove|cancel) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	dest := filepath.Join(t.TempDir(), "out.bin")
	err := DownloadFile(context.Background(), "https://example.test/x.bin", dest, 0, nil)
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("err = %v, want connection refused", err)
	}
}

func TestDownloadMagnetSeedingStopsAndReturnsLargest(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "log")
	stateDir := t.TempDir()
	fake := writeFakeRyoget(t, `
LOG="`+logFile+`"
STATE_DIR="`+stateDir+`"
echo "$*" >> "$LOG"
case "$1" in
  add)
    echo "$4" > "$STATE_DIR/dir"
    printf "mag1\tgame\n"
    ;;
  list)
    dir="$(cat "$STATE_DIR/dir")"
    mkdir -p "$dir/game"
    printf "tiny" > "$dir/game/readme.txt"
    printf "big game payload" > "$dir/game/setup.zip"
    printf '[{"id":"mag1","name":"game","dir":"%s","path":"%s/game","size":20,"done":20,"state":"seeding","error":null}]\n' "$dir" "$dir"
    ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	dest := t.TempDir()
	res, err := DownloadToDir(context.Background(), "magnet:?xt=urn:btih:deadbeef", dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Path) != "setup.zip" {
		t.Fatalf("picked %s, want setup.zip", res.Path)
	}
	logData, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logData), "cancel mag1") || !strings.Contains(string(logData), "remove mag1") {
		t.Fatalf("expected cancel & remove for seeding magnet:\n%s", logData)
	}
}

func TestDisabledAndCustomTransport(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	if Available() {
		t.Fatal("HIKARI_RYOGET=0 must disable ryoget")
	}
	fake := writeFakeRyoget(t, "exit 0")
	t.Setenv("HIKARI_RYOGET", fake)
	if !Available() {
		t.Fatal("expected fake binary to be available")
	}
	if ShouldUse(&http.Client{Transport: http.DefaultTransport}) {
		t.Fatal("ShouldUse must return false when caller sets a custom Transport")
	}
}

func TestCancelStopsActiveDownload(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "log")
	fake := writeFakeRyoget(t, `
echo "$*" >> "`+logFile+`"
case "$1" in
  add) printf "act1\tbig.bin\n" ;;
  list) printf '[{"id":"act1","size":100,"done":10,"state":"active"}]\n' ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	orig := pollInterval
	pollInterval = 10 * time.Millisecond
	t.Cleanup(func() { pollInterval = orig })

	_, err := DownloadToDir(ctx, "https://example.test/big.bin", t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected cancellation error")
	}
	logData, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logData), "cancel act1") || !strings.Contains(string(logData), "remove act1") {
		t.Fatalf("expected cancel & remove on ctx cancel:\n%s", logData)
	}
}

func TestDownloadToDirErrorsWhenItemDisappears(t *testing.T) {
	fake := writeFakeRyoget(t, `
case "$1" in
  add) printf "gone1\tfile.bin\n" ;;
  list) printf '[]\n' ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	origPoll := pollInterval
	origMax := maxMissingPolls
	pollInterval = 5 * time.Millisecond
	maxMissingPolls = 3
	t.Cleanup(func() {
		pollInterval = origPoll
		maxMissingPolls = origMax
	})

	_, err := DownloadToDir(context.Background(), "https://example.test/file.bin", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "disappeared from queue") {
		t.Fatalf("expected disappeared-from-queue error, got %v", err)
	}
}

func TestDefaultPollIntervalIsOneSecond(t *testing.T) {
	if pollInterval < time.Second {
		t.Fatalf("default pollInterval = %v, want >= 1s", pollInterval)
	}
}

func TestTransientListErrorRetriesAndPersistentErrorCleansUp(t *testing.T) {
	stateDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "log")
	fake := writeFakeRyoget(t, `
STATE_DIR="`+stateDir+`"
LOG="`+logFile+`"
cmd="$1"
shift
echo "$cmd $*" >> "$LOG"
case "$cmd" in
  add)
    echo "$3" > "$STATE_DIR/dir"
    echo 0 > "$STATE_DIR/count"
    printf "tr1\tpayload.bin\n"
    ;;
  list)
    n="$(cat "$STATE_DIR/count")"
    n=$((n + 1))
    echo "$n" > "$STATE_DIR/count"
    if [ "${ALWAYS_FAIL:-0}" = "1" ] || [ "$n" -le 2 ]; then
      echo "temporary daemon hiccup" >&2
      exit 1
    fi
    dir="$(cat "$STATE_DIR/dir")"
    printf "ok" > "$dir/payload.bin"
    printf '[{"id":"tr1","name":"payload.bin","dir":"%s","path":"%s/payload.bin","size":2,"done":2,"state":"done"}]\n' "$dir" "$dir"
    ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	origPoll := pollInterval
	pollInterval = 5 * time.Millisecond
	t.Cleanup(func() { pollInterval = origPoll })

	// 2 transient errors then success.
	res, err := DownloadToDir(context.Background(), "https://example.test/payload.bin", t.TempDir(), nil)
	if err != nil {
		t.Fatalf("expected retry to recover from transient list errors: %v", err)
	}
	if filepath.Base(res.Path) != "payload.bin" {
		t.Fatalf("unexpected path: %s", res.Path)
	}

	// Persistent errors abort and cancel+remove so ryoget doesn't leak.
	_ = os.Remove(logFile)
	t.Setenv("ALWAYS_FAIL", "1")
	_, err = DownloadToDir(context.Background(), "https://example.test/payload.bin", t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected error after consecutive list failures")
	}
	logData, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logData), "cancel tr1") || !strings.Contains(string(logData), "remove tr1") {
		t.Fatalf("expected cancel & remove after list error abort:\n%s", logData)
	}
}

func TestWithinDirHandlesSymlinkedDir(t *testing.T) {
	realDir := t.TempDir()
	linkDir := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}
	fileInReal := filepath.Join(realDir, "game.bin")
	if !withinDir(fileInReal, linkDir) {
		t.Fatal("withinDir falsely rejected file inside symlinked dir")
	}
	outside := filepath.Join(t.TempDir(), "outside.bin")
	if withinDir(outside, linkDir) {
		t.Fatal("withinDir accepted file outside symlinked dir")
	}
}

func TestDefaultResilienceThresholds(t *testing.T) {
	if maxMissingPolls != 15 {
		t.Fatalf("maxMissingPolls = %d, want 15", maxMissingPolls)
	}
	if maxListErrors != 10 {
		t.Fatalf("maxListErrors = %d, want 10", maxListErrors)
	}
}

func TestDownloadFileKeepNamePreservesResolvedAndFallsBack(t *testing.T) {
	stateDir := t.TempDir()
	fake := writeFakeRyoget(t, `
STATE_DIR="`+stateDir+`"
case "$1" in
  add)
    url="$2"
    shift 2
    dir=""
    while [ $# -gt 0 ]; do
      if [ "$1" = "--dir" ]; then dir="$2"; shift 2; else shift; fi
    done
    echo "$dir" > "$STATE_DIR/dir"
    echo "$url" > "$STATE_DIR/url"
    printf '{"id":"kn1"}\n'
    ;;
  list)
    dir="$(cat "$STATE_DIR/dir")"
    url="$(cat "$STATE_DIR/url")"
    name="Game_v1.2.rar"
    case "$url" in *noext*) name="download" ;; esac
    printf "payload" > "$dir/$name"
    printf '[{"id":"kn1","name":"%s","dir":"%s","path":"%s/%s","size":7,"done":7,"state":"done"}]\n' "$name" "$dir" "$dir" "$name"
    ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	orig := pollInterval
	pollInterval = 5 * time.Millisecond
	t.Cleanup(func() { pollInterval = orig })

	// Preserves resolved filename & extension from ryoget.
	outDir := t.TempDir()
	res, err := DownloadFileKeepName(context.Background(), "https://example.test/redirect", outDir, "fallback.zip", nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Path) != "Game_v1.2.rar" || filepath.Dir(res.Path) != outDir {
		t.Fatalf("got path %q, want %s/Game_v1.2.rar", res.Path, outDir)
	}
	entries, _ := os.ReadDir(outDir)
	if len(entries) != 1 {
		t.Fatalf("expected work dir cleaned up, found %d entries", len(entries))
	}

	// Extensionless resolved name falls back to fallbackName.
	outDir2 := t.TempDir()
	res2, err := DownloadFileKeepName(context.Background(), "https://example.test/noext", outDir2, "fallback.zip", nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res2.Path) != "fallback.zip" {
		t.Fatalf("got path %q, want fallback.zip", res2.Path)
	}
}

func TestDownloadToDirSumsTorrentFilesWhenSizeZero(t *testing.T) {
	stateDir := t.TempDir()
	fake := writeFakeRyoget(t, `
STATE_DIR="`+stateDir+`"
case "$1" in
  add)
    echo "$4" > "$STATE_DIR/dir"
    echo 0 > "$STATE_DIR/count"
    printf "tor1\tgame\n"
    ;;
  list)
    dir="$(cat "$STATE_DIR/dir")"
    n="$(cat "$STATE_DIR/count")"
    n=$((n + 1))
    echo "$n" > "$STATE_DIR/count"
    if [ "$n" -eq 1 ]; then
      printf '[{"id":"tor1","name":"game","dir":"%s","size":0,"done":0,"state":"active","files":[{"size":100,"done":25},{"size":300,"done":75}]}]\n' "$dir"
    else
      mkdir -p "$dir/game"
      printf "game data" > "$dir/game/data.bin"
      printf '[{"id":"tor1","name":"game","dir":"%s","path":"%s/game","size":0,"done":0,"state":"seeding","files":[{"size":100,"done":100},{"size":300,"done":300}]}]\n' "$dir" "$dir"
    fi
    ;;
  cancel|remove) exit 0 ;;
esac
`)
	t.Setenv("HIKARI_RYOGET", fake)
	orig := pollInterval
	pollInterval = 5 * time.Millisecond
	t.Cleanup(func() { pollInterval = orig })

	var seen []Progress
	res, err := DownloadToDir(context.Background(), "magnet:?xt=urn:btih:cafebabe", t.TempDir(), func(p Progress) {
		seen = append(seen, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Size != 400 {
		t.Fatalf("Result.Size = %d, want 400", res.Size)
	}
	if len(seen) < 2 || seen[0].Done != 100 || seen[0].Total != 400 || seen[0].Percent != 25 {
		t.Fatalf("unexpected progress snapshots: %+v", seen)
	}
	if seen[len(seen)-1].Percent != 100 {
		t.Fatalf("final progress = %+v, want 100%%", seen[len(seen)-1])
	}
}

func TestCopyFilePreservesExecutableMode(t *testing.T) {
	dir := t.TempDir()
	srcExec := filepath.Join(dir, "run.sh")
	dstExec := filepath.Join(dir, "run-copy.sh")
	if err := os.WriteFile(srcExec, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(srcExec, dstExec); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dstExec)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o755 {
		t.Fatalf("mode = %o, want 0755", st.Mode().Perm())
	}

	srcPriv := filepath.Join(dir, "priv.bin")
	dstPriv := filepath.Join(dir, "priv-copy.bin")
	if err := os.WriteFile(srcPriv, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := copyFile(srcPriv, dstPriv); err != nil {
		t.Fatal(err)
	}
	st, err = os.Stat(dstPriv)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o, want at least 0644", st.Mode().Perm())
	}
}

func TestParseAddIDJSONAndPlainText(t *testing.T) {
	if got := parseAddID(`{"id":"abc-123","name":"foo"}`); got != "abc-123" {
		t.Fatalf("json id = %q, want abc-123", got)
	}
	if got := parseAddID("xyz-999\tgame.zip\n"); got != "xyz-999" {
		t.Fatalf("plain id = %q, want xyz-999", got)
	}
	if got := parseAddID("   \n"); got != "" {
		t.Fatalf("empty id = %q, want empty", got)
	}
}
