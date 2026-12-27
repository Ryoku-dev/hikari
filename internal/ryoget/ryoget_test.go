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
