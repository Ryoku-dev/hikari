package sources

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDownloadHTTPZipExtracts(t *testing.T) {
	if _, err := os.Stat("/usr/bin/7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{
		"Game/HalfLife2.exe":            "MZfake",
		"Game/data/pack.dat":            "data",
		"_CommonRedist/vcredist.exe":    "MZredist",
		"Game/Support/setup_helper.exe": "MZsetup",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", `attachment; filename="halflife2.zip"`)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	var phases []string
	res, err := Download(context.Background(), dir,
		Game{ID: "hl2", Title: "Half-Life 2"},
		DownloadOption{Name: "Zip", URIs: []string{srv.URL + "/halflife2.zip"}},
		func(p Progress) { phases = append(phases, p.Phase) })
	if err != nil {
		t.Fatal(err)
	}
	if !res.Extracted {
		t.Fatal("zip should have been extracted")
	}
	// The zip's own tree lives in dest; the exe must not be the redist helper.
	if filepath.Base(res.Executable) != "HalfLife2.exe" {
		t.Fatalf("wrong exe picked: %s", res.Executable)
	}
	// Downloaded archive must be deleted after successful extraction.
	if _, err := os.Stat(filepath.Join(res.Dir, "halflife2.zip")); !os.IsNotExist(err) {
		t.Fatalf("expected downloaded archive to be removed after extraction, stat err=%v", err)
	}
	if len(phases) == 0 || phases[0] != "download" {
		t.Fatalf("phases = %v", phases)
	}
}

func TestDownloadPrefersHTTPOverMagnet(t *testing.T) {
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed; archive extraction needs it")
	}
	payload := makeZip(t, map[string]string{"Game.exe": "MZ"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	res, err := Download(context.Background(), dir,
		Game{ID: "g", Title: "G"},
		DownloadOption{URIs: []string{"magnet:?xt=urn:btih:abc", srv.URL + "/g.zip"}},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Executable == "" {
		t.Fatal("no executable found")
	}
}

func TestDownloadNoURIs(t *testing.T) {
	_, err := Download(context.Background(), t.TempDir(), Game{ID: "x", Title: "X"},
		DownloadOption{}, nil)
	if err == nil {
		t.Fatal("expected error for empty uris")
	}
}

func TestDownloadResume(t *testing.T) {
	if _, err := os.Stat("/usr/bin/7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{"Resume.exe": strings.Repeat("x", 4096)})
	var serveCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveCount++
		rangeHdr := r.Header.Get("Range")
		w.Header().Set("Accept-Ranges", "bytes")
		if rangeHdr != "" {
			var start int64
			if _, err := fmt.Sscanf(rangeHdr, "bytes=%d-", &start); err == nil && start < int64(len(payload)) {
				// Headers must be set before WriteHeader flushes them.
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, int64(len(payload))-1, len(payload)))
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(payload[start:])
				return
			}
		}
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	// Pre-create a URL-keyed partial file so the downloader resumes.
	slug := Slug("g-Game")
	dest := filepath.Join(dir, slug)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	half := len(payload) / 2
	rawURL := srv.URL + "/g.zip"
	if err := os.WriteFile(partFilePath(dest, "g.zip", rawURL, rawURL), payload[:half], 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Download(context.Background(), dir,
		Game{ID: "g", Title: "Game"},
		DownloadOption{URIs: []string{rawURL}},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if serveCount != 1 {
		t.Fatalf("expected one request, got %d", serveCount)
	}
	if _, err := os.Stat(res.Executable); err != nil {
		t.Fatalf("exe missing: %v", err)
	}
}

func TestSlug(t *testing.T) {
	cases := map[string]string{
		"Half-Life 2":      "half-life-2",
		"  Weird__Name!! ": "weird-name",
		"Ünïcödé Tëst":     "n-c-d-t-st",
		"":                 "",
		"---":              "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindExecutableSkipsRedist(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "_CommonRedist", "vcredist_x64.exe"), "MZbig")
	mustWrite(t, filepath.Join(dir, "Game", "portal2.exe"), "MZ")
	exe, err := findExecutable(dir, "Portal 2")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exe) != "portal2.exe" {
		t.Fatalf("picked %s", exe)
	}
}

func TestDownloadRejectsHTMLPageAndFallsBackToNextMirror(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	if _, err := os.Stat("/usr/bin/7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{"Game.exe": "MZreal"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<!doctype html><html><head><title>Error - MegaDB</title></head><body>no</body></html>"))
		case "/noext":
			// Extensionless archive (common on file hosters)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	_, err := Download(context.Background(), dir,
		Game{ID: "html", Title: "HTML Test"},
		DownloadOption{URIs: []string{srv.URL + "/bad"}},
		nil)
	if err == nil || !strings.Contains(err.Error(), "Error - MegaDB") {
		t.Fatalf("expected HTML page error with title, got %v", err)
	}
	// Bogus HTML file must be cleaned up.
	if entries, _ := os.ReadDir(filepath.Join(dir, Slug("html-HTML Test"))); len(entries) != 0 {
		t.Fatalf("expected bogus HTML file to be removed, found %v", entries)
	}

	// Multi-mirror option skips HTML page and extracts extensionless zip.
	res, err := Download(context.Background(), dir,
		Game{ID: "ok", Title: "OK"},
		DownloadOption{URIs: []string{srv.URL + "/bad", srv.URL + "/noext"}},
		nil)
	if err != nil {
		t.Fatalf("expected fallback mirror to succeed, got %v", err)
	}
	if !res.Extracted || filepath.Base(res.Executable) != "Game.exe" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestDownloadSelectedMirrorStrictAndMultiMirrorError(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	if _, err := os.Stat("/usr/bin/7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{"Good.exe": "MZok"})
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<!doctype html><html><title>Error - MegaDB</title></html>"))
		case "/forbid":
			http.Error(w, "blocked", http.StatusForbidden)
		case "/good.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	// Selecting mirror 2 explicitly downloads it without hitting mirror 1.
	res, err := DownloadWithOptions(context.Background(), dir,
		Game{ID: "pick", Title: "Pick"},
		DownloadOption{Name: "Multi", URIs: []string{srv.URL + "/html", srv.URL + "/good.zip"}},
		DownloadParams{MirrorURI: srv.URL + "/good.zip", MirrorIndex: -1, Strict: true},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0] != "/good.zip" || filepath.Base(res.Executable) != "Good.exe" {
		t.Fatalf("hits=%v res=%+v", hits, res)
	}

	// Strict mode on failing mirror 1 does NOT fall through to mirror 2.
	hits = nil
	_, err = DownloadWithOptions(context.Background(), dir,
		Game{ID: "strict", Title: "Strict"},
		DownloadOption{Name: "Multi", URIs: []string{srv.URL + "/forbid", srv.URL + "/good.zip"}},
		DownloadParams{MirrorIndex: 0, Strict: true},
		nil)
	var dlErr *DownloadError
	if !errors.As(err, &dlErr) || len(hits) != 1 || hits[0] != "/forbid" {
		t.Fatalf("expected strict DownloadError hitting only /forbid, got hits=%v err=%v", hits, err)
	}
	if dlErr.BrowserURL != srv.URL+"/forbid" {
		t.Fatalf("expected BrowserURL=%s, got %q", srv.URL+"/forbid", dlErr.BrowserURL)
	}

	// Non-strict fallback where ALL mirrors fail aggregates EVERY error.
	_, err = Download(context.Background(), dir,
		Game{ID: "allbad", Title: "All Bad"},
		DownloadOption{Name: "Multi", URIs: []string{srv.URL + "/html", srv.URL + "/forbid"}},
		nil)
	if !errors.As(err, &dlErr) {
		t.Fatalf("expected DownloadError, got %T: %v", err, err)
	}
	if !strings.Contains(dlErr.Message, "Error - MegaDB") || !strings.Contains(dlErr.Message, "HTTP 403") {
		t.Fatalf("expected aggregated errors, got %q", dlErr.Message)
	}
	if dlErr.BrowserURL != srv.URL+"/html" {
		t.Fatalf("expected BrowserURL from first HTTP mirror, got %q", dlErr.BrowserURL)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadResumeHTTP200TruncatesPart(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	payload := []byte("fresh-full-payload-data")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := t.TempDir()
	rawURL := srv.URL + "/file.bin"
	if err := os.WriteFile(partFilePath(dest, "file.bin", rawURL, rawURL), []byte("STALE-PREFIX-"), 0o644); err != nil {
		t.Fatal(err)
	}
	gotPath, err := downloadHTTPWithHeaders(context.Background(), rawURL, rawURL, Mirror{URI: rawURL}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("HTTP 200 did not truncate .part: got %q, want %q", got, payload)
	}
}

func TestDownloadResumeHTTP206WildcardTotalAndMismatch(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	full := []byte("0123456789abcdef")
	mode := "wildcard"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "wildcard":
			w.Header().Set("Content-Range", "bytes 8-15/*")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(full[8:])
		case "mismatch":
			w.Header().Set("Content-Range", "bytes 4-15/16")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(full[4:])
		}
	}))
	defer srv.Close()

	dest := t.TempDir()
	wURL := srv.URL + "/w.bin"
	if err := os.WriteFile(partFilePath(dest, "w.bin", wURL, wURL), full[:8], 0o644); err != nil {
		t.Fatal(err)
	}
	gotPath, err := downloadHTTPWithHeaders(context.Background(), wURL, wURL, Mirror{URI: wURL}, nil, dest, nil)
	if err != nil {
		t.Fatalf("206 wildcard total failed: %v", err)
	}
	got, _ := os.ReadFile(gotPath)
	if !bytes.Equal(got, full) {
		t.Fatalf("206 wildcard corrupted file: got %q, want %q", got, full)
	}

	mode = "mismatch"
	mURL := srv.URL + "/m.bin"
	if err := os.WriteFile(partFilePath(dest, "m.bin", mURL, mURL), full[:8], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := downloadHTTPWithHeaders(context.Background(), mURL, mURL, Mirror{URI: mURL}, nil, dest, nil); err == nil {
		t.Fatal("expected Content-Range offset mismatch error")
	}
}

func TestFindExecutablePrefersScoreOverSize(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "launcher_helper.exe"), strings.Repeat("a", 4096))
	mustWrite(t, filepath.Join(dir, "CyberQuest.exe"), "MZ")
	exe, err := findExecutable(dir, "CyberQuest")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exe) != "CyberQuest.exe" {
		t.Fatalf("picked %s instead of title-matching exe", exe)
	}
}

func TestDownloadExtractReplacesDirtyGameDirAndCleansStaging(t *testing.T) {
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed")
	}
	t.Setenv("HIKARI_RYOGET", "0")
	payload := makeZip(t, map[string]string{"NewGame.exe": "MZnew"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	dest := filepath.Join(dir, Slug("g-New"))
	stale := filepath.Join(dest, "game", "stale.exe")
	mustWrite(t, stale, strings.Repeat("old", 1024))

	res, err := Download(context.Background(), dir,
		Game{ID: "g", Title: "New"},
		DownloadOption{URIs: []string{srv.URL + "/new.zip"}},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file remained in dest/game: %v", err)
	}
	if filepath.Base(res.Executable) != "NewGame.exe" {
		t.Fatalf("wrong exe: %s", res.Executable)
	}
	entries, _ := os.ReadDir(dest)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".extract-") || strings.HasPrefix(e.Name(), ".game-old-") {
			t.Fatalf("leftover staging dir %s in %s", e.Name(), dest)
		}
	}
}

func TestDownloadMagnetAria2DrainsStdout(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	binDir := t.TempDir()
	aria := filepath.Join(binDir, "aria2c")
	script := `#!/bin/sh
dest=""
for a in "$@"; do
  case "$a" in --dir=*) dest="${a#--dir=}" ;; esac
done
echo "(50%) [DL:1MiB]"
echo "Download completed"
i=0
while [ "$i" -lt 4000 ]; do
  echo "trailing-log-line-0123456789abcdefghijklmnopqrstuvwxyz-$i"
  i=$((i + 1))
done
printf "payload" > "$dest/game.bin"
exit 0
`
	if err := os.WriteFile(aria, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	dest := t.TempDir()
	got, err := downloadMagnet(context.Background(), "magnet:?xt=urn:btih:abc", dest, nil)
	if err != nil {
		t.Fatalf("aria2c failed (likely closed stdout before EOF): %v", err)
	}
	if filepath.Base(got) != "game.bin" {
		t.Fatalf("got %s, want game.bin", got)
	}
}

func TestDownloadMagnetTransmissionScopesAndCleansUp(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	origPoll := transmissionPollInterval
	transmissionPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { transmissionPollInterval = origPoll })

	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "tr.log")
	stateFile := filepath.Join(t.TempDir(), "added")
	tr := filepath.Join(binDir, "transmission-remote")
	script := `#!/bin/sh
echo "$*" >> "` + logFile + `"
if [ "$1" = "-l" ]; then
  if [ -f "` + stateFile + `" ]; then
    echo "   ID   Done   Name"
    echo "    1   100%   OtherTorrent"
    echo "    2    50%   AddedTorrent"
  else
    echo "   ID   Done   Name"
    echo "    1   100%   OtherTorrent"
  fi
  exit 0
fi
if [ "$1" = "-w" ] && [ "$3" = "-a" ]; then
  echo "$2" > "` + stateFile + `"
  echo 'localhost:9091 responded: "success"'
  exit 0
fi
if [ "$1" = "-t" ] && [ "$3" = "-i" ]; then
  if [ "$2" != "2" ]; then
    echo "wrong torrent polled: $2" >&2
    exit 1
  fi
  if [ "${TR_CANCEL:-0}" = "1" ]; then
    echo "Percent Done: 10%"
    echo "State: Downloading"
  else
    dest="$(cat "` + stateFile + `")"
    printf "data" > "$dest/game.bin"
    echo "Percent Done: 100%"
    echo "State: Seeding"
  fi
  exit 0
fi
if [ "$1" = "-t" ] && [ "$3" = "--remove-and-delete" ]; then
  exit 0
fi
exit 1
`
	if err := os.WriteFile(tr, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	dest := t.TempDir()
	got, err := downloadMagnetTransmission(context.Background(), "magnet:?xt=urn:btih:abc", dest, nil)
	if err != nil {
		t.Fatalf("transmission download failed: %v", err)
	}
	if filepath.Base(got) != "game.bin" {
		t.Fatalf("got %s, want game.bin", got)
	}
	logBytes, _ := os.ReadFile(logFile)
	logText := string(logBytes)
	if !strings.Contains(logText, "-w "+dest+" -a magnet:") {
		t.Fatalf("missing -w dest -a magnet in log:\n%s", logText)
	}
	if !strings.Contains(logText, "-t 2 -i") {
		t.Fatalf("did not poll torrent 2 specifically:\n%s", logText)
	}

	// Verify cancellation removes the added torrent.
	_ = os.Remove(stateFile)
	_ = os.Remove(logFile)
	t.Setenv("TR_CANCEL", "1")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(35 * time.Millisecond)
		cancel()
	}()
	if _, err := downloadMagnetTransmission(ctx, "magnet:?xt=urn:btih:abc", t.TempDir(), nil); err == nil {
		t.Fatal("expected cancellation error")
	}
	logBytes, _ = os.ReadFile(logFile)
	if !strings.Contains(string(logBytes), "-t 2 --remove-and-delete") {
		t.Fatalf("expected --remove-and-delete on cancel:\n%s", logBytes)
	}
}

func TestDownloadHTTPKeyedPartIfRangeAndUserAgent(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	full := []byte("0123456789abcdef")
	var gotUA, gotIfRange string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotIfRange = r.Header.Get("If-Range")
		if r.Header.Get("Range") == "bytes=8-" {
			w.Header().Set("Content-Range", "bytes 8-15/16")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(full[8:])
			return
		}
		http.Error(w, "bad range", 400)
	}))
	defer srv.Close()

	dest := t.TempDir()
	urlA := srv.URL + "/same.zip?mirror=a"
	urlB := srv.URL + "/same.zip?mirror=b"
	partA := partFilePath(dest, "same.zip", urlA, urlA)
	partB := partFilePath(dest, "same.zip", urlB, urlB)
	if partA == partB {
		t.Fatalf("different mirrors must not share a .part path: %s", partA)
	}
	if err := os.WriteFile(partA, full[:8], 0o644); err != nil {
		t.Fatal(err)
	}
	writePartMeta(partA+".meta", partMeta{OrigURL: urlA, ResolvedURL: urlA, ETag: `"etag-1"`})

	gotPath, err := downloadHTTPWithHeaders(context.Background(), urlA, urlA, Mirror{URI: urlA}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotUA == "" {
		t.Fatal("missing User-Agent header")
	}
	if gotIfRange != `"etag-1"` {
		t.Fatalf("If-Range = %q, want %q", gotIfRange, `"etag-1"`)
	}
	if got, _ := os.ReadFile(gotPath); !bytes.Equal(got, full) {
		t.Fatalf("got %q, want %q", got, full)
	}
	if _, err := os.Stat(partA + ".meta"); !os.IsNotExist(err) {
		t.Fatalf("expected sidecar metadata to be removed after completion")
	}
}

func TestDownloadMultiPartURIGroupsFallbackAndOrdering(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{"Multi.exe": "MZmulti"})
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/g1/part1.zip":
			_, _ = w.Write([]byte("partial-1"))
		case "/g1/part2.zip":
			http.Error(w, "gone", http.StatusNotFound)
		case "/g2/good.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	res, err := Download(context.Background(), dir,
		Game{ID: "mp", Title: "Multi"},
		DownloadOption{
			Name: "Grouped",
			URIGroups: [][]string{
				{srv.URL + "/g1/part1.zip", srv.URL + "/g1/part2.zip"},
				{srv.URL + "/g2/good.zip"},
			},
		},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.Executable) != "Multi.exe" {
		t.Fatalf("unexpected exe: %s", res.Executable)
	}
	if len(hits) != 3 || hits[0] != "/g1/part1.zip" || hits[1] != "/g1/part2.zip" || hits[2] != "/g2/good.zip" {
		t.Fatalf("expected group 1 failure to fall back to group 2, hits=%v", hits)
	}
	// Check sortArchiveParts puts part 1 before part 2.
	sorted := sortArchiveParts([]string{"/d/g.part2.rar", "/d/g.part10.rar", "/d/g.part1.rar"})
	if sorted[0] != "/d/g.part1.rar" || sorted[1] != "/d/g.part2.rar" || sorted[2] != "/d/g.part10.rar" {
		t.Fatalf("sortArchiveParts = %v", sorted)
	}
}

func TestSelectDownloadedPayloadPreinstalledAndMultiPart(t *testing.T) {
	// Pre-installed game with internal .pk3/.zip/.gz assets must NOT extract assets.
	gameDir := t.TempDir()
	mustWrite(t, filepath.Join(gameDir, "Doom.exe"), "MZdoom")
	mustWrite(t, filepath.Join(gameDir, "data", "assets.zip"), "PK\x03\x04fake")
	mustWrite(t, filepath.Join(gameDir, "data", "levels.pk3"), "PK\x03\x04pk3")
	mustWrite(t, filepath.Join(gameDir, "data", "cache.gz"), "\x1f\x8b\x08fake")

	files, unpacked := selectDownloadedPayload(gameDir, "Doom")
	if len(files) != 0 || unpacked != gameDir {
		t.Fatalf("expected unpacked game dir, got files=%v unpacked=%q", files, unpacked)
	}

	// Multi-part archive torrent must pick part 1 even if part 2 is larger.
	mpDir := t.TempDir()
	mustWrite(t, filepath.Join(mpDir, "game.part1.rar"), "small")
	mustWrite(t, filepath.Join(mpDir, "game.part2.rar"), strings.Repeat("big", 100))
	files, unpacked = selectDownloadedPayload(mpDir, "Game")
	if unpacked != "" || len(files) != 2 || filepath.Base(files[0]) != "game.part1.rar" {
		t.Fatalf("expected game.part1.rar head, got files=%v unpacked=%q", files, unpacked)
	}
}

func TestFindExecutableHelpersStopwordsAndNativeLinux(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "UnityCrashHandler64.exe"), strings.Repeat("c", 10000))
	mustWrite(t, filepath.Join(dir, "unins000.exe"), strings.Repeat("u", 10000))
	mustWrite(t, filepath.Join(dir, "vc_redist.x64.exe"), strings.Repeat("v", 10000))
	mustWrite(t, filepath.Join(dir, "setup.exe"), strings.Repeat("s", 10000))
	mustWrite(t, filepath.Join(dir, "the_other.exe"), "MZstopword")
	mustWrite(t, filepath.Join(dir, "Elden.exe"), "MZreal")

	exe, err := findExecutable(dir, "The Elden Edition")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exe) != "Elden.exe" {
		t.Fatalf("picked %s, want Elden.exe", exe)
	}

	// Native Linux ELF executable fallback when no .exe exists.
	linuxDir := t.TempDir()
	elfPath := filepath.Join(linuxDir, "hollow_knight")
	if err := os.WriteFile(elfPath, []byte("\x7fELF\x02\x01\x01\x00"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe, err = findExecutable(linuxDir, "Hollow Knight")
	if err != nil {
		t.Fatal(err)
	}
	if exe != elfPath {
		t.Fatalf("picked %s, want %s", exe, elfPath)
	}
}

func TestDownloadMagnetPreservesRyogetError(t *testing.T) {
	fake := filepath.Join(t.TempDir(), "ryoget")
	script := `#!/bin/sh
case "$1" in
  add) echo "daemon refused magnet" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYOGET", fake)
	t.Setenv("PATH", t.TempDir()) // no aria2c or transmission-remote

	_, err := downloadMagnet(context.Background(), "magnet:?xt=urn:btih:abc", t.TempDir(), nil)
	if err == nil || !strings.Contains(err.Error(), "daemon refused magnet") {
		t.Fatalf("expected preserved ryoget error, got %v", err)
	}
}

func TestDownloadMagnetTransmissionAbortsOnStoppedOrError(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	origPoll := transmissionPollInterval
	transmissionPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { transmissionPollInterval = origPoll })

	for _, tc := range []struct {
		name string
		info string
		want string
	}{
		{"stopped", "Percent Done: 12%\nState: Stopped\n", "stopped"},
		{"error", "Percent Done: 12%\nState: Downloading\nError: Permission denied\n", "Permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			tr := filepath.Join(binDir, "transmission-remote")
			script := `#!/bin/sh
if [ "$1" = "-l" ]; then exit 0; fi
if [ "$1" = "-w" ]; then echo 'id: 7'; exit 0; fi
if [ "$1" = "-t" ] && [ "$3" = "-i" ]; then
  printf '%s' '` + tc.info + `'
  exit 0
fi
exit 0
`
			if err := os.WriteFile(tr, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", binDir)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err := downloadMagnetTransmission(ctx, "magnet:?xt=urn:btih:abc", t.TempDir(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q error, got %v", tc.want, err)
			}
		})
	}
}

func TestArchiveExtensionsAndMagicDetection(t *testing.T) {
	for _, name := range []string{"a.tar", "a.bz2", "a.tbz2", "a.txz", "a.tzst", "a.lzma", "a.001"} {
		if !IsArchive(name) {
			t.Errorf("IsArchive(%q) = false, want true", name)
		}
	}
	dir := t.TempDir()
	bz2 := filepath.Join(dir, "noext_bz2")
	mustWrite(t, bz2, "BZh91AY&SY")
	if !isArchiveMagic(bz2) {
		t.Error("isArchiveMagic failed for bzip2")
	}
	tarData := make([]byte, 512)
	copy(tarData[257:262], "ustar")
	tarFile := filepath.Join(dir, "noext_tar")
	if err := os.WriteFile(tarFile, tarData, 0o644); err != nil {
		t.Fatal(err)
	}
	if !isArchiveMagic(tarFile) {
		t.Error("isArchiveMagic failed for ustar tar")
	}
	// ISO-9660 signature "CD001" at offset 32769.
	isoData := make([]byte, 32769+16)
	copy(isoData[32769:32774], "CD001")
	isoFile := filepath.Join(dir, "noext_iso")
	if err := os.WriteFile(isoFile, isoData, 0o644); err != nil {
		t.Fatal(err)
	}
	if !isArchiveMagic(isoFile) {
		t.Error("isArchiveMagic failed for ISO-9660")
	}
	for _, name := range []string{"a.iso", "a.r00", "a.z01", "a.cab", "a.part1.exe"} {
		if !IsArchive(name) {
			t.Errorf("IsArchive(%q) = false, want true", name)
		}
	}
}

func TestParseContentDispositionFilename(t *testing.T) {
	cases := map[string]string{
		`attachment; filename="Cool%20Game.part1.rar#frag"`: "Cool Game.part1.rar",
		`attachment; filename*=UTF-8''Super%20Game%20v1.7z`: "Super Game v1.7z",
		`attachment; filename="plain.zip"`:                  "plain.zip",
		``:                                                  "",
	}
	for in, want := range cases {
		if got := parseContentDispositionFilename(in); got != want {
			t.Errorf("parseContentDispositionFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDownloadHTTP416Recovery(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	full := []byte("complete-payload-bytes")
	alreadyDone := true
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Range") != "" {
			if alreadyDone {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(full)))
			} else {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(full)))
			}
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		_, _ = w.Write(full)
	}))
	defer srv.Close()

	// Case 1: existing .part equals total -> renames directly with 1 request.
	dest := t.TempDir()
	u1 := srv.URL + "/done.bin"
	if err := os.WriteFile(partFilePath(dest, "done.bin", u1, u1), full, 0o644); err != nil {
		t.Fatal(err)
	}
	p1, err := downloadHTTPWithHeaders(context.Background(), u1, u1, Mirror{URI: u1}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p1); !bytes.Equal(b, full) || calls != 1 {
		t.Fatalf("416 complete recovery failed: calls=%d body=%q", calls, b)
	}

	// Case 2: stale oversized .part -> clears .part and retries from 0.
	alreadyDone = false
	calls = 0
	u2 := srv.URL + "/stale.bin"
	if err := os.WriteFile(partFilePath(dest, "stale.bin", u2, u2), append(full, []byte("-extra")...), 0o644); err != nil {
		t.Fatal(err)
	}
	p2, err := downloadHTTPWithHeaders(context.Background(), u2, u2, Mirror{URI: u2}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p2); !bytes.Equal(b, full) || calls != 2 {
		t.Fatalf("416 stale recovery failed: calls=%d body=%q", calls, b)
	}
}

func TestDownloadParallelByteRanges(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	oldThresh := parallelThresholdBytes
	parallelThresholdBytes = 1024
	t.Cleanup(func() { parallelThresholdBytes = oldThresh })

	full := make([]byte, 8192)
	for i := range full {
		full[i] = byte(i % 251)
	}
	var rangeReqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"strong-123"`)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		if rng == "" {
			_, _ = w.Write(full)
			return
		}
		var start, end int64
		if _, err := fmt.Sscanf(rng, "bytes=%d-%d", &start, &end); err == nil {
			if end >= int64(len(full)) {
				end = int64(len(full)) - 1
			}
			if rng != "bytes=0-0" {
				rangeReqs.Add(1)
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(full)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(full[start : end+1])
			return
		}
		_, _ = w.Write(full)
	}))
	defer srv.Close()

	dest := t.TempDir()
	u := srv.URL + "/parallel.bin"
	gotPath, err := downloadHTTPWithHeaders(context.Background(), u, u, Mirror{URI: u}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(gotPath)
	if !bytes.Equal(got, full) {
		t.Fatalf("parallel download corrupted bytes")
	}
	if rangeReqs.Load() < 2 {
		t.Fatalf("expected parallel byte-range requests, got %d", rangeReqs.Load())
	}
}

func TestDownloadRetryAfterAndFreeDiskSpaceCheck(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	oldDelay := downloadRetryBaseDelay
	downloadRetryBaseDelay = 5 * time.Millisecond
	t.Cleanup(func() { downloadRetryBaseDelay = oldDelay })

	var tries int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tries++
		if tries == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	dest := t.TempDir()
	p, err := downloadHTTPWithHeaders(context.Background(), srv.URL+"/r.bin", srv.URL+"/r.bin", Mirror{URI: srv.URL + "/r.bin"}, nil, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "ok" || tries < 2 {
		t.Fatalf("retry failed: tries=%d body=%q", tries, b)
	}

	oldStatfs := statfsAvailable
	statfsAvailable = func(string) (int64, error) { return 100, nil }
	t.Cleanup(func() { statfsAvailable = oldStatfs })
	if err := checkFreeDiskSpace(dest, 0); err == nil || !strings.Contains(err.Error(), "insufficient disk space") {
		t.Fatalf("expected disk space error, got %v", err)
	}
}

func TestSelectMirrorCandidatesMultiPartGroupAndFallback(t *testing.T) {
	mirrors := []Mirror{
		{URI: "https://gofile.io/d/g1p1", Host: "gofile", Mode: ModeAPI, Auto: true, Group: 1},
		{URI: "https://gofile.io/d/g1p2", Host: "gofile", Mode: ModeAPI, Auto: true, Group: 1},
		{URI: "https://datanodes.to/skip", Host: "datanodes", Mode: ModeBrowser, Auto: false},
		{URI: "https://pixeldrain.com/u/fb", Host: "pixeldrain", Mode: ModeAPI, Auto: true},
	}
	// Selecting part 2 in non-strict mode MUST select the entire group 1 first,
	// then append non-browser fallbacks (skipping datanodes.to).
	cands, err := selectMirrorCandidates(mirrors, "opt", DownloadParams{MirrorURI: "https://gofile.io/d/g1p2", MirrorIndex: -1, Strict: false})
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 3 || cands[0].Group != 1 || cands[1].Group != 1 || cands[2].Host != "pixeldrain" {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
	// Strict mode keeps ONLY group 1.
	strictCands, err := selectMirrorCandidates(mirrors, "opt", DownloadParams{MirrorIndex: 0, Strict: true})
	if err != nil || len(strictCands) != 2 || strictCands[0].Group != 1 || strictCands[1].Group != 1 {
		t.Fatalf("unexpected strict candidates: %+v err=%v", strictCands, err)
	}
}

func TestSelectDownloadedPayloadAuxiliaryArchiveAndInstaller(t *testing.T) {
	// Real game exe + small auxiliary root .zip -> keep unpacked!
	gameDir := t.TempDir()
	mustWrite(t, filepath.Join(gameDir, "Hero.exe"), strings.Repeat("M", 4096))
	mustWrite(t, filepath.Join(gameDir, "readme_bonus.zip"), "PK\x03\x04tiny")
	mustWrite(t, filepath.Join(gameDir, "soundtrack", "ost.zip"), "PK\x03\x04ost")
	files, unpacked := selectDownloadedPayload(gameDir, "Hero")
	if len(files) != 0 || unpacked != gameDir {
		t.Fatalf("expected unpacked game dir despite small aux zip, got files=%v unpacked=%q", files, unpacked)
	}

	// Repack installer detected with IsInstaller=true while QuickSFV/anti-cheat skipped.
	instDir := t.TempDir()
	mustWrite(t, filepath.Join(instDir, "QuickSFV.exe"), strings.Repeat("q", 9000))
	mustWrite(t, filepath.Join(instDir, "start_protected_game.exe"), strings.Repeat("a", 9000))
	mustWrite(t, filepath.Join(instDir, "setup.exe"), "MZsetup")
	exe, platform, isInst, err := findExecutableDetailed(instDir, "Repack Game")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(exe) != "setup.exe" || platform != "Windows" || !isInst {
		t.Fatalf("unexpected installer detection: exe=%s platform=%s isInst=%v", exe, platform, isInst)
	}

	// Non-executable 0644 ELF is detected as Linux.
	linuxDir := t.TempDir()
	elfPath := filepath.Join(linuxDir, "mygame")
	if err := os.WriteFile(elfPath, []byte("\x7fELF\x02\x01\x01\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, platform, isInst, err = findExecutableDetailed(linuxDir, "MyGame")
	if err != nil || exe != elfPath || platform != "Linux" || isInst {
		t.Fatalf("unexpected 0644 ELF detection: exe=%s platform=%s isInst=%v err=%v", exe, platform, isInst, err)
	}
}

func TestDownloadFailedGroupDeletesPartialParts(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	if _, err := exec.LookPath("7z"); err != nil {
		t.Skip("7z not installed")
	}
	payload := makeZip(t, map[string]string{"OK.exe": "MZok"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/part1.rar":
			_, _ = w.Write([]byte("partial-data"))
		case "/part2.rar":
			http.Error(w, "gone", http.StatusNotFound)
		case "/good.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	res, err := Download(context.Background(), dir,
		Game{ID: "cln", Title: "Clean"},
		DownloadOption{
			URIGroups: [][]string{
				{srv.URL + "/part1.rar", srv.URL + "/part2.rar"},
				{srv.URL + "/good.zip"},
			},
		}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(res.Dir, "part1.rar")); !os.IsNotExist(err) {
		t.Fatalf("expected failed group's part1.rar to be deleted, stat err=%v", err)
	}
}

func TestDownloadRedirectCookiesAndStallTimeout(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	// Verify sameRootDomain handles subdomains properly and separates distinct domains.
	u1, _ := url.Parse("https://gofile.io/d/abc")
	u2, _ := url.Parse("https://store5.gofile.io/download/abc/game.zip")
	u3, _ := url.Parse("https://evil.example.com/game.zip")
	if !sameRootDomain(u1, u2) {
		t.Fatal("expected gofile.io and store5.gofile.io to share root domain")
	}
	if sameRootDomain(u1, u3) {
		t.Fatal("expected gofile.io and evil.example.com to differ")
	}

	// Verify stall timeout aborts a hung body read cleanly.
	oldStall, oldDelay, oldRetries := downloadStallTimeout, downloadRetryBaseDelay, downloadMaxRetries
	downloadStallTimeout = 80 * time.Millisecond
	downloadRetryBaseDelay = 5 * time.Millisecond
	downloadMaxRetries = 1
	t.Cleanup(func() {
		downloadStallTimeout, downloadRetryBaseDelay, downloadMaxRetries = oldStall, oldDelay, oldRetries
	})

	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/100")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("a"))
			return
		}
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("a"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer hang.Close()

	_, err := downloadHTTPWithHeaders(context.Background(), hang.URL+"/hang.bin", hang.URL+"/hang.bin", Mirror{URI: hang.URL + "/hang.bin"}, nil, t.TempDir(), nil)
	if err == nil {
		t.Fatal("expected stall timeout error")
	}
}
