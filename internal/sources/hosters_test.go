package sources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIsValidDownloadURI(t *testing.T) {
	valid := []string{
		"magnet:?xt=urn:btih:abc123",
		"https://example.com/game.zip",
		"http://127.0.0.1:8080/a.7z",
		"  https://gofile.io/d/xyz  ",
	}
	for _, u := range valid {
		if !IsValidDownloadURI(u) {
			t.Errorf("expected valid: %q", u)
		}
	}
	invalid := []string{
		"",
		"   ",
		"magnet:",
		"magnet:?dn=nohash",
		"javascript:alert(1)",
		"ftp://example.com/file.zip",
		"https://",
		"not a url",
	}
	for _, u := range invalid {
		if IsValidDownloadURI(u) {
			t.Errorf("expected invalid: %q", u)
		}
	}
}

func TestClassifyURIAndBuildMirrors(t *testing.T) {
	cases := []struct {
		uri   string
		host  string
		label string
		mode  string
		auto  bool
	}{
		{"magnet:?xt=urn:btih:123", "magnet", "Magnet", ModeTorrent, true},
		{"https://pixeldrain.com/u/abc123", "pixeldrain", "PixelDrain", ModeAPI, true},
		{"https://pixeldrain.com/l/album1", "pixeldrain", "PixelDrain", ModeBrowser, false},
		{"https://gofile.io/d/xyz789", "gofile", "Gofile", ModeAPI, true},
		{"https://archive.org/download/item/game.zip", "archive", "Archive.org", ModeDirect, true},
		{"https://archive.org/details/item", "archive", "Archive.org", ModeBrowser, false},
		{"https://fileditchfiles.st/file.zip", "fileditch", "FileDitch", ModeDirect, true},
		{"https://megadb.net/ucxmc5di8816", "megadb", "MegaDB", ModeBrowser, false},
		{"https://bzzhr.to/9m3fwwef8vy2", "buzzheavier", "BuzzHeavier", ModeBrowser, false},
		{"https://1fichier.com/?abc", "1fichier", "1fichier", ModeBrowser, false},
		{"https://datanodes.to/abc", "datanodes", "DataNodes", ModeBrowser, false},
		{"https://vikingfile.com/f/abc", "vikingfile", "VikingFile", ModeBrowser, false},
		{"https://cdn.example.test/game.zip", "direct", "cdn.example.test", ModeDirect, true},
	}
	for _, tc := range cases {
		got := ClassifyURI(tc.uri)
		if got.Host != tc.host || got.Label != tc.label || got.Mode != tc.mode || got.Auto != tc.auto {
			t.Errorf("ClassifyURI(%q) = %+v, want host=%s label=%s mode=%s auto=%v",
				tc.uri, got, tc.host, tc.label, tc.mode, tc.auto)
		}
	}

	mirrors := BuildMirrors(
		[]string{"https://megadb.net/a", "https://bzzhr.to/b", "javascript:bad"},
		[][]string{{"https://bzzhr.to/b"}, {"https://gofile.io/d/c"}},
	)
	if len(mirrors) != 3 {
		t.Fatalf("BuildMirrors = %+v, want 3 unique valid mirrors", mirrors)
	}
	if mirrors[0].Host != "buzzheavier" || mirrors[0].Group != 1 {
		t.Fatalf("grouped mirror missing group 1: %+v", mirrors[0])
	}
	if mirrors[1].Host != "gofile" || mirrors[1].Group != 2 {
		t.Fatalf("grouped mirror missing group 2: %+v", mirrors[1])
	}
	if mirrors[2].Host != "megadb" || mirrors[2].Group != 0 {
		t.Fatalf("ungrouped mirror unexpected: %+v", mirrors[2])
	}
}

func TestResolvePixelDrain(t *testing.T) {
	got, _, err := ResolveMirror(context.Background(), nil, "https://pixeldrain.com/u/abc123")
	if err != nil {
		t.Fatal(err)
	}
	if got != "https://pixeldrain.com/api/file/abc123?download" {
		t.Fatalf("got %q", got)
	}
	_, _, err = ResolveMirror(context.Background(), nil, "https://pixeldrain.com/l/album1")
	var me *MirrorError
	if !errors.As(err, &me) || me.BrowserURL == "" {
		t.Fatalf("expected MirrorError with BrowserURL, got %v", err)
	}
}

func TestResolveGofile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts":
			if r.Method != http.MethodPost {
				http.Error(w, "method", 405)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data":   map[string]any{"token": "guest-tok"},
			})
		case "/contents/ok1":
			if r.Header.Get("Authorization") != "Bearer guest-tok" {
				http.Error(w, "unauth", 401)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"type": "folder",
					"children": map[string]any{
						"1": map[string]any{"type": "file", "name": "readme.txt", "link": "https://store1.gofile.io/readme.txt", "size": 9999},
						"2": map[string]any{"type": "file", "name": "game.zip", "link": "https://store1.gofile.io/game.zip", "size": 100},
					},
				},
			})
		case "/contents/locked":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data":   map[string]any{"type": "folder", "password": true},
			})
		default:
			http.Error(w, "forbidden", 403)
		}
	}))
	defer srv.Close()

	old := gofileAPIBase
	gofileAPIBase = srv.URL
	defer func() { gofileAPIBase = old }()

	link, hdrs, err := ResolveMirror(context.Background(), srv.Client(), "https://gofile.io/d/ok1")
	if err != nil {
		t.Fatal(err)
	}
	if link != "https://store1.gofile.io/game.zip" {
		t.Fatalf("expected archive file to be preferred, got %q", link)
	}
	if hdrs["Cookie"] != "accountToken=guest-tok" {
		t.Fatalf("missing accountToken cookie: %+v", hdrs)
	}

	_, _, err = ResolveMirror(context.Background(), srv.Client(), "https://gofile.io/d/locked")
	var me *MirrorError
	if !errors.As(err, &me) || !strings.Contains(me.Reason, "password") || me.BrowserURL != "https://gofile.io/d/locked" {
		t.Fatalf("expected password MirrorError, got %v", err)
	}
}

func TestFormatMirrorErrorsAndPrimaryBrowserURL(t *testing.T) {
	errs := []error{
		&MirrorError{Host: "megadb", Label: "MegaDB", Reason: "web page (Error - MegaDB)", BrowserURL: "https://megadb.net/1"},
		&MirrorError{Host: "buzzheavier", Label: "BuzzHeavier", Reason: "HTTP 403", BrowserURL: "https://bzzhr.to/2"},
	}
	msg := FormatMirrorErrors(errs)
	if !strings.Contains(msg, "MegaDB: web page (Error - MegaDB)") || !strings.Contains(msg, "BuzzHeavier: HTTP 403") {
		t.Fatalf("FormatMirrorErrors = %q", msg)
	}
	if got := PrimaryBrowserURL(errs); got != "https://megadb.net/1" {
		t.Fatalf("PrimaryBrowserURL = %q", got)
	}
}
