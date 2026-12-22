package sources

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if len(phases) == 0 || phases[0] != "download" {
		t.Fatalf("phases = %v", phases)
	}
}

func TestDownloadPrefersHTTPOverMagnet(t *testing.T) {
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
	// Pre-create a partial file so the downloader resumes.
	slug := Slug("g-Game")
	if err := os.MkdirAll(filepath.Join(dir, slug), 0o755); err != nil {
		t.Fatal(err)
	}
	half := len(payload) / 2
	if err := os.WriteFile(filepath.Join(dir, slug, "g.zip.part"), payload[:half], 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Download(context.Background(), dir,
		Game{ID: "g", Title: "Game"},
		DownloadOption{URIs: []string{srv.URL + "/g.zip"}},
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

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}
