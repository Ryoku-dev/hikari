package sources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBrowserUserAgentStable(t *testing.T) {
	a := BrowserUserAgent()
	b := BrowserUserAgent()
	if a == "" || a != b {
		t.Fatalf("expected non-empty stable UA, got %q vs %q", a, b)
	}
	if !strings.Contains(a, "Mozilla/5.0") {
		t.Fatalf("expected realistic browser UA, got %q", a)
	}
}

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
		{"https://pixeldrain.com/l/album1", "pixeldrain", "PixelDrain", ModeAPI, true},
		{"https://pixeldrain.com/home", "pixeldrain", "PixelDrain", ModeBrowser, false},
		{"https://gofile.io/d/xyz789", "gofile", "Gofile", ModeAPI, true},
		{"https://gofile.io/welcome", "gofile", "Gofile", ModeBrowser, false},
		{"https://www.mediafire.com/file/abc/game.zip/file", "mediafire", "MediaFire", ModeAPI, true},
		{"https://fuckingfast.co/abc#game.rar", "fuckingfast", "FuckingFast", ModeAPI, true},
		{"https://fuckingfast.net/abc", "fuckingfast", "FuckingFast", ModeAPI, true},
		{"https://www.rootz.so/d/short1", "rootz", "Rootz", ModeAPI, true},
		{"https://www.rootz.so/about", "rootz", "Rootz", ModeBrowser, false},
		{"https://filekeeper.net/abc123", "filekeeper", "FileKeeper", ModeAPI, true},
		{"https://archive.org/download/item/game.zip", "archive", "Archive.org", ModeDirect, true},
		{"https://ia800100.us.archive.org/items/myitem/game.7z", "archive", "Archive.org", ModeDirect, true},
		{"https://archive.org/details/item", "archive", "Archive.org", ModeBrowser, false},
		{"https://bzzhr.to/9m3fwwef8vy2", "buzzheavier", "BuzzHeavier", ModeAPI, true},
		{"https://bzzhr.co/9m3fwwef8vy2", "buzzheavier", "BuzzHeavier", ModeAPI, true},
		{"https://buzzheavier.com/9m3fwwef8vy2", "buzzheavier", "BuzzHeavier", ModeAPI, true},
		{"https://buzzheavier.io/9m3fwwef8vy2", "buzzheavier", "BuzzHeavier", ModeAPI, true},
		{"https://fileditchfiles.st/file.zip", "fileditch", "FileDitch", ModeDirect, true},
		// Browser-only hosters
		{"https://megadb.net/ucxmc5di8816", "megadb", "MegaDB", ModeBrowser, false},
		{"https://1fichier.com/?abc", "1fichier", "1fichier", ModeBrowser, false},
		{"https://datanodes.to/abc", "datanodes", "DataNodes", ModeBrowser, false},
		{"https://vikingfile.com/f/abc", "vikingfile", "VikingFile", ModeBrowser, false},
		{"https://vik1ngfile.site/f/abc", "vikingfile", "VikingFile", ModeBrowser, false},
		{"https://qiwi.gg/file/abc", "qiwi", "Qiwi", ModeBrowser, false},
		{"https://mega.nz/file/abc", "mega", "MEGA", ModeBrowser, false},
		{"https://uploadhaven.com/download/abc", "uploadhaven", "UploadHaven", ModeBrowser, false},
		{"https://akirabox.com/abc", "akirabox", "AkiraBox", ModeBrowser, false},
		{"https://akirabox.to/abc", "akirabox", "AkiraBox", ModeBrowser, false},
		{"https://krakenfiles.com/view/abc/file.html", "krakenfiles", "KrakenFiles", ModeBrowser, false},
		{"https://hexload.com/abc", "hexload", "HexLoad", ModeBrowser, false},
		{"https://filecrypt.cc/Container/abc.html", "filecrypt", "FileCrypt", ModeBrowser, false},
		{"https://filecrypt.co/Container/abc.html", "filecrypt", "FileCrypt", ModeBrowser, false},
		{"https://fitgirl-repacks.site/game/", "fitgirl", "FitGirl", ModeBrowser, false},
		{"https://dodi-repacks.site/game/", "dodi", "DODI", ModeBrowser, false},
		{"https://steamrip.com/game/", "steamrip", "SteamRip", ModeBrowser, false},
		{"https://modsfire.com/abc", "modsfire", "ModsFire", ModeBrowser, false},
		{"https://ranoz.gg/file/abc", "ranoz", "Ranoz", ModeBrowser, false},
		{"https://terabox.com/s/abc", "terabox", "TeraBox", ModeBrowser, false},
		{"https://fileditch.com/file.php", "fileditch", "FileDitch", ModeBrowser, false},
		{"https://gofile.me/abc", "gofile", "Gofile", ModeBrowser, false},
		{"https://pixeldrain.co/u/abc", "pixeldrain", "PixelDrain", ModeBrowser, false},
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

func TestModeBrowserShortCircuitsWithoutHTTP(t *testing.T) {
	var hits atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hits.Add(1)
			return nil, errors.New("should not be called")
		}),
	}
	_, err := ResolveMirrorLinks(context.Background(), client, "https://datanodes.to/abc123")
	var me *MirrorError
	if !errors.As(err, &me) || me.BrowserURL != "https://datanodes.to/abc123" || !strings.Contains(me.Reason, "requires browser") {
		t.Fatalf("expected ModeBrowser MirrorError, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for ModeBrowser, got %d", hits.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolvePixelDrain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file/abc123/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "abc123", "name": "MyGame.zip", "can_download": true})
		case "/file/gone/info":
			http.NotFound(w, r)
		case "/file/limited/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "limited", "can_download": false, "availability": "file_rate_limited"})
		case "/list/album1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"files": []map[string]any{
					{"id": "p2", "name": "game.part2.rar", "size": 200, "can_download": true},
					{"id": "p1", "name": "game.part1.rar", "size": 200, "can_download": true},
					{"id": "bad", "name": "readme.txt", "size": 10, "can_download": false},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := pixeldrainAPIBase
	pixeldrainAPIBase = srv.URL
	t.Cleanup(func() { pixeldrainAPIBase = old })

	links, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://pixeldrain.com/u/abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].URL != srv.URL+"/file/abc123?download" || links[0].Name != "MyGame.zip" {
		t.Fatalf("unexpected links: %+v", links)
	}

	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://pixeldrain.com/u/gone"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found, got %v", err)
	}
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://pixeldrain.com/u/limited"); err == nil || !strings.Contains(err.Error(), "file_rate_limited") {
		t.Fatalf("expected unavailable error, got %v", err)
	}

	albumLinks, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://pixeldrain.com/l/album1")
	if err != nil {
		t.Fatal(err)
	}
	if len(albumLinks) != 2 || albumLinks[0].Name != "game.part1.rar" || albumLinks[1].Name != "game.part2.rar" {
		t.Fatalf("unexpected album links: %+v", albumLinks)
	}

	// Query param check must use u.Query().Has("download"), not substring match.
	apiLink, _, err := ResolveMirror(context.Background(), srv.Client(), "https://pixeldrain.com/api/file/x1?notdownload=1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(apiLink, "&download") {
		t.Fatalf("expected &download appended, got %q", apiLink)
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

func TestResolveGofileParityNestedPaginationTokenRefreshAndAltCDN(t *testing.T) {
	var acctCalls, headCalls atomic.Int32
	var gotWT atomic.Value
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			_, _ = w.Write([]byte(`<script src="/js/wt.obf.js"></script>`))
		case r.URL.Path == "/js/wt.obf.js":
			_, _ = w.Write([]byte(`const wt_secret = "mysecret42";`))
		case r.URL.Path == "/accounts":
			gotWT.Store(r.Header.Get("X-Website-Token"))
			n := acctCalls.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "error-rateLimit"})
				return
			}
			tok := "tok-old"
			if n >= 3 {
				tok = "tok-fresh"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "data": map[string]any{"token": tok}})
		case r.URL.Path == "/contents/tree":
			if r.Header.Get("Authorization") != "Bearer tok-fresh" {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "error-wrongToken"})
				return
			}
			page := r.URL.Query().Get("page")
			if page == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status":   "ok",
					"metadata": map[string]any{"totalPages": 2},
					"data": map[string]any{
						"type": "folder",
						"children": map[string]any{
							"sub":     map[string]any{"id": "sub1", "type": "folder", "canAccess": true},
							"blocked": map[string]any{"id": "blk1", "type": "folder", "canAccess": false},
							"cycle":   map[string]any{"id": "tree", "type": "folder", "canAccess": true},
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":   "ok",
				"metadata": map[string]any{"totalPages": 2},
				"data": map[string]any{
					"type": "folder",
					"children": map[string]any{
						"emptyname": map[string]any{"type": "file", "name": "", "link": srv.URL + "/dl/unnamed.bin", "size": 1},
					},
				},
			})
		case r.URL.Path == "/contents/sub1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"type": "folder",
					"children": map[string]any{
						"f1": map[string]any{"type": "file", "name": "Nested.7z", "link": srv.URL + "/dl/Nested.7z", "size": 500},
					},
				},
			})
		case r.URL.Path == "/contents/strpw":
			// String password hash MUST NOT crash json.Unmarshal!
			if r.URL.Query().Get("password") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "ok",
					"data":   map[string]any{"type": "folder", "password": "deadbeefhashstring"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"type":     "file",
					"name":     "Secret.zip",
					"password": "deadbeefhashstring",
					"link":     srv.URL + "/dl/Secret.zip",
				},
			})
		case r.URL.Path == "/dl/Nested.7z" && r.Method == http.MethodHead:
			headCalls.Add(1)
			if r.Header.Get("Cookie") != "accountToken=tok-fresh" {
				http.Error(w, "bad cookie", 403)
				return
			}
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/dl/Secret.zip" && r.Method == http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case r.URL.Path == "/contents/altfail":
			http.Error(w, "boom", http.StatusInternalServerError)
		case r.URL.Path == "/alt/altfail":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte{0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oldAPI, oldSite, oldAlt, oldDelay := gofileAPIBase, gofileWebsiteURL, gofileAltCDNBase, gofileRetryBaseDelay
	gofileAPIBase = srv.URL
	gofileWebsiteURL = srv.URL + "/"
	gofileAltCDNBase = srv.URL + "/alt"
	gofileRetryBaseDelay = 5 * time.Millisecond
	cacheDir := t.TempDir()
	SetGofileCacheDir(cacheDir)
	t.Cleanup(func() {
		gofileAPIBase, gofileWebsiteURL, gofileAltCDNBase, gofileRetryBaseDelay = oldAPI, oldSite, oldAlt, oldDelay
		SetGofileCacheDir("")
	})

	links, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/tree")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Name != "Nested.7z" {
		t.Fatalf("unexpected nested links: %+v", links)
	}
	if gotWT.Load() == "" {
		t.Fatal("expected dynamic X-Website-Token header to be computed and sent")
	}
	if headCalls.Load() != 1 {
		t.Fatalf("expected HEAD validation call, got %d", headCalls.Load())
	}
	if _, err := os.Stat(filepath.Join(cacheDir, gofileCacheFile)); err != nil {
		t.Fatalf("expected persisted gofile guest token cache: %v", err)
	}

	// String-hashed password without ?password returns password error instead of unmarshal failure.
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/strpw"); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("expected password error for string hash, got %v", err)
	}
	// With ?password=secret it succeeds.
	pwLinks, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/strpw?password=secret")
	if err != nil || len(pwLinks) != 1 || pwLinks[0].Name != "Secret.zip" {
		t.Fatalf("expected password-unlocked file, got %+v err=%v", pwLinks, err)
	}

	// Official API 500 falls back to alternate CDN probe.
	altLinks, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/altfail")
	if err != nil || len(altLinks) != 1 || altLinks[0].URL != srv.URL+"/alt/altfail" {
		t.Fatalf("expected alt CDN fallback, got %+v err=%v", altLinks, err)
	}
}

func TestResolveMediafireAndExtraction(t *testing.T) {
	if got := processMediafireURL("http://mediafire.com/file/abc"); got != "https://mediafire.com/file/abc" {
		t.Fatalf("processMediafireURL = %q", got)
	}
	if got := processMediafireURL("abc123"); got != "https://mediafire.com/?abc123" {
		t.Fatalf("processMediafireURL bare id = %q", got)
	}
	if got := extractMediafireDirectURL(`<a href="//www.mediafire.com/file/abc/game.zip?dkey=xyz">`); got != "https://www.mediafire.com/file/abc/game.zip?dkey=xyz" {
		t.Fatalf("pre-download extract = %q", got)
	}
	if got := extractMediafireDirectURL(`href="https://download123.mediafire.com/abc/Game.rar"`); got != "https://download123.mediafire.com/abc/Game.rar" {
		t.Fatalf("dynamic extract = %q", got)
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<a href="https://download42.mediafire.com/tok/CoolGame.7z">Download</a>`))
	}))
	defer srv.Close()
	links, err := resolveMediafire(context.Background(), srv.Client(), srv.URL+"/file/id/CoolGame.7z", ClassifyURI("https://mediafire.com/file/id/CoolGame.7z"))
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].URL != "https://download42.mediafire.com/tok/CoolGame.7z" || links[0].Name != "CoolGame.7z" {
		t.Fatalf("unexpected mediafire links: %+v", links)
	}
}

func TestResolveFuckingFast(t *testing.T) {
	mode := "htmx"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/f/abc123/go" {
			if r.Header.Get("HX-Request") != "true" || !strings.Contains(r.Header.Get("Cookie"), "ff=1") {
				http.Error(w, "missing htmx/cookie", 400)
				return
			}
			w.Header().Set("HX-Redirect", srv.URL+"/dl/real-file.rar")
			w.WriteHeader(http.StatusOK)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "ff", Value: "1"})
		switch mode {
		case "legacy":
			_, _ = w.Write([]byte(`window.open("https://fuckingfast.co/dl/legacy123")`))
		case "htmx":
			_, _ = w.Write([]byte(`<button hx-post="/f/abc123/go">Download</button>`))
		case "cf":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<html><title>Just a moment...</title>Cloudflare</html>`))
		case "gone":
			_, _ = w.Write([]byte(`File Not Found Or Deleted`))
		case "rl":
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()
	m := ClassifyURI("https://fuckingfast.co/abc123#game.rar")

	links, err := resolveFuckingFast(context.Background(), srv.Client(), srv.URL+"/abc123#game.rar", m)
	if err != nil || len(links) != 1 || links[0].URL != srv.URL+"/dl/real-file.rar" {
		t.Fatalf("htmx = %+v err=%v", links, err)
	}
	mode = "legacy"
	links, err = resolveFuckingFast(context.Background(), srv.Client(), srv.URL+"/abc123", m)
	if err != nil || links[0].URL != "https://fuckingfast.co/dl/legacy123" {
		t.Fatalf("legacy = %+v err=%v", links, err)
	}
	mode = "cf"
	_, err = resolveFuckingFast(context.Background(), srv.Client(), srv.URL+"/abc123", m)
	var me *MirrorError
	if !errors.As(err, &me) || !strings.Contains(me.Reason, "Cloudflare") || me.BrowserURL == "" {
		t.Fatalf("expected Cloudflare MirrorError, got %v", err)
	}
	mode = "gone"
	if _, err := resolveFuckingFast(context.Background(), srv.Client(), srv.URL+"/abc123", m); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found, got %v", err)
	}
	mode = "rl"
	if _, err := resolveFuckingFast(context.Background(), srv.Client(), srv.URL+"/abc123", m); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("expected rate limit, got %v", err)
	}
}

func TestResolveRootz(t *testing.T) {
	statusVal := "active"
	allow := true
	pw := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/d/short1":
			// Escaped RSC JSON payload.
			_, _ = w.Write([]byte(`<script>self.__next_f.push("{\"pageToken\":\"rsc-tok-99\"}")</script>`))
		case "/api/files/download-by-short":
			if r.Header.Get("X-Page-Token") != "rsc-tok-99" || r.URL.Query().Get("shortId") != "short1" {
				http.Error(w, "bad token", 403)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"data": map[string]any{
					"fileId":            "fid-42",
					"fileName":          "RootzGame.7z",
					"status":            statusVal,
					"downloadAllowed":   allow,
					"passwordProtected": pw,
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	old := rootzBaseURL
	rootzBaseURL = srv.URL
	t.Cleanup(func() { rootzBaseURL = old })

	links, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://www.rootz.so/d/short1")
	if err != nil || len(links) != 1 || links[0].URL != srv.URL+"/api/files/proxy-download/fid-42" || links[0].Name != "RootzGame.7z" {
		t.Fatalf("unexpected rootz links: %+v err=%v", links, err)
	}
	statusVal = "deleted"
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://www.rootz.so/d/short1"); err == nil {
		t.Fatal("expected inactive status error")
	}
	statusVal, allow = "active", false
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://www.rootz.so/d/short1"); err == nil {
		t.Fatal("expected downloadAllowed=false error")
	}
	allow, pw = true, true
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://www.rootz.so/d/short1"); err == nil {
		t.Fatal("expected passwordProtected error")
	}
}

func TestResolveFileKeeper(t *testing.T) {
	attrs := `data-code="fk123" data-rand="r9" data-referer="ref1" data-method="Free" data-countdown="0.01"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.SetCookie(w, &http.Cookie{Name: "fk_sess", Value: "ok"})
			_, _ = w.Write([]byte(`<form ` + attrs + `></form>`))
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "form", 400)
			return
		}
		if r.FormValue("op") != "download2" || r.FormValue("id") != "fk123" || r.Header.Get("Cookie") != "fk_sess=ok" {
			http.Error(w, "bad post", 400)
			return
		}
		http.Redirect(w, r, "https://cdn.example.net/file.rar", http.StatusFound)
	}))
	defer srv.Close()

	oldOrigin, oldMax := filekeeperOrigin, filekeeperMaxCountdown
	filekeeperOrigin = srv.URL
	filekeeperMaxCountdown = 50 * time.Millisecond
	t.Cleanup(func() { filekeeperOrigin, filekeeperMaxCountdown = oldOrigin, oldMax })

	links, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://filekeeper.net/fk123")
	if err != nil || len(links) != 1 || links[0].URL != "https://cdn.example.net/file.rar" {
		t.Fatalf("unexpected filekeeper links: %+v err=%v", links, err)
	}

	attrs = `data-code="fk123" data-has-captcha="true"`
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://filekeeper.net/fk123"); err == nil || !strings.Contains(err.Error(), "captcha") {
		t.Fatalf("expected captcha error, got %v", err)
	}
	attrs = `data-code="fk123" data-has-password="true"`
	if _, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://filekeeper.net/fk123"); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("expected password error, got %v", err)
	}
}

func TestResolveArchiveOrg(t *testing.T) {
	links, err := ResolveMirrorLinks(context.Background(), nil, "https://ia800100.us.archive.org/items/my-game/Game%20v1.zip")
	if err != nil || len(links) != 1 {
		t.Fatalf("unexpected archive.org links: %+v err=%v", links, err)
	}
	if links[0].URL != "https://archive.org/download/my-game/Game%20v1.zip" || links[0].Name != "Game v1.zip" {
		t.Fatalf("normalized archive.org = %+v", links[0])
	}
	if _, err := ResolveMirrorLinks(context.Background(), nil, "https://archive.org/details/my-game"); err == nil {
		t.Fatal("expected item page browser error")
	}
}

func TestResolveBuzzheavier(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/abc":
			http.SetCookie(w, &http.Cookie{Name: "bh", Value: "1"})
			w.WriteHeader(http.StatusOK)
		case "/abc/download":
			if r.Header.Get("HX-Request") != "true" || !strings.Contains(r.Header.Get("Cookie"), "bh=1") {
				http.Error(w, "missing htmx/cookie", 400)
				return
			}
			w.Header().Set("HX-Redirect", "/cdn/game.7z")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	links, err := resolveBuzzheavier(context.Background(), srv.Client(), srv.URL+"/abc", ClassifyURI("https://bzzhr.to/abc"))
	if err != nil || len(links) != 1 || links[0].URL != srv.URL+"/cdn/game.7z" {
		t.Fatalf("unexpected buzzheavier links: %+v err=%v", links, err)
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

func TestResolveGofileMultiPartFolder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/accounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data":   map[string]any{"token": "tok"},
			})
		case "/contents/multi1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"type": "folder",
					"children": map[string]any{
						"p2": map[string]any{"type": "file", "name": "game.part2.rar", "link": "https://s.gofile.io/game.part2.rar", "size": 500},
						"p1": map[string]any{"type": "file", "name": "game.part1.rar", "link": "https://s.gofile.io/game.part1.rar", "size": 500},
						"r":  map[string]any{"type": "file", "name": "readme.txt", "link": "https://s.gofile.io/readme.txt", "size": 100},
					},
				},
			})
		case "/contents/num1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "ok",
				"data": map[string]any{
					"type": "folder",
					"children": map[string]any{
						"2": map[string]any{"type": "file", "name": "pkg.7z.002", "link": "https://s.gofile.io/pkg.7z.002", "size": 100},
						"1": map[string]any{"type": "file", "name": "pkg.7z.001", "link": "https://s.gofile.io/pkg.7z.001", "size": 100},
					},
				},
			})
		default:
			http.Error(w, "nope", 404)
		}
	}))
	defer srv.Close()

	old := gofileAPIBase
	gofileAPIBase = srv.URL
	t.Cleanup(func() { gofileAPIBase = old })

	links, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/multi1")
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].Name != "game.part1.rar" || links[1].Name != "game.part2.rar" {
		t.Fatalf("unexpected multipart links: %+v", links)
	}

	first, _, err := ResolveMirror(context.Background(), srv.Client(), "https://gofile.io/d/multi1")
	if err != nil || first != "https://s.gofile.io/game.part1.rar" {
		t.Fatalf("ResolveMirror = %q err=%v", first, err)
	}

	numLinks, err := ResolveMirrorLinks(context.Background(), srv.Client(), "https://gofile.io/d/num1")
	if err != nil {
		t.Fatal(err)
	}
	if len(numLinks) != 2 || numLinks[0].Name != "pkg.7z.001" || numLinks[1].Name != "pkg.7z.002" {
		t.Fatalf("unexpected .001 links: %+v", numLinks)
	}
}
