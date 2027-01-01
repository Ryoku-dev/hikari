package opti

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDownloadAssetShortDigestDoesNotPanic pins down the download-mismatch
// error path: the digest comes from the external release asset, and a short
// one used to panic with "slice bounds out of range" instead of returning an
// error (killing the daemon).
func TestDownloadAssetShortDigestDoesNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/tags/"):
			w.Write([]byte(`{"assets":[{"name":"Optiscaler_0.9.4.7z","browser_download_url":"` + srvURL(r) + `/asset","size":5,"digest":"sha256:abcd"}]}`))
		case r.URL.Path == "/asset":
			w.Write([]byte("body"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewGitHubClient()
	c.base = srv.URL + "/releases"

	dest, err := c.DownloadAsset(context.Background(), "v0.9.4", t.TempDir(), nil)
	if err == nil {
		t.Fatalf("a mismatching short digest must fail, got dest %q", dest)
	}
	if !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("want checksum mismatch, got %v", err)
	}
	if !strings.Contains(err.Error(), "abcd") {
		t.Fatalf("error should name the short digest in full, got %v", err)
	}
}

func TestDownloadRejectsTraversalTagAndEscapesURL(t *testing.T) {
	m := NewLocalManager(t.TempDir(), NewGitHubClient())
	for _, bad := range []string{"..", "../evil", "a/b", `a\b`, "."} {
		if err := m.Download(context.Background(), bad, nil); err == nil {
			t.Fatalf("Download accepted invalid tag %q", bad)
		}
		if err := m.Install(context.Background(), InstallOptions{Version: bad, InstallDir: t.TempDir()}, nil); err == nil {
			t.Fatalf("Install accepted invalid tag %q", bad)
		}
	}

	var gotRawPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRawPath = r.URL.EscapedPath()
		http.NotFound(w, r)
	}))
	defer srv.Close()

	c := NewGitHubClient()
	c.base = srv.URL + "/releases"
	_, _ = c.assetFor(context.Background(), "v1.0/beta")
	if !strings.HasSuffix(gotRawPath, "/tags/v1.0%2Fbeta") {
		t.Fatalf("escaped path = %q, want suffix /tags/v1.0%%2Fbeta", gotRawPath)
	}
}

func TestDownloadAssetHTTPFallbackReportsStreamingProgress(t *testing.T) {
	t.Setenv("HIKARI_RYOGET", "0")
	payload := make([]byte, 256*1024)
	for i := range payload {
		payload[i] = byte(i)
	}
	digest := "sha256:" + sha256Hex(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/tags/"):
			w.Write([]byte(`{"assets":[{"name":"Optiscaler_1.0.7z","browser_download_url":"` + srvURL(r) + `/asset","size":` + itoa(len(payload)) + `,"digest":"` + digest + `"}]}`))
		case r.URL.Path == "/asset":
			for off := 0; off < len(payload); off += 64 * 1024 {
				end := off + 64*1024
				if end > len(payload) {
					end = len(payload)
				}
				_, _ = w.Write(payload[off:end])
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewGitHubClient()
	c.base = srv.URL + "/releases"
	var pcts []float64
	if _, err := c.DownloadAsset(context.Background(), "v1.0", t.TempDir(), func(p Progress) {
		if p.Percent != nil {
			pcts = append(pcts, *p.Percent)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(pcts) < 3 {
		t.Fatalf("expected streaming intermediate progress callbacks, got %v", pcts)
	}
	hasMid := false
	for _, p := range pcts {
		if p > 0 && p < 90 {
			hasMid = true
			break
		}
	}
	if !hasMid {
		t.Fatalf("expected at least one intermediate percent (0 < p < 90), got %v", pcts)
	}
}
