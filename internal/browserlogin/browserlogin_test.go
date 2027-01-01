package browserlogin

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCodeFromURL(t *testing.T) {
	cases := []struct {
		name, store, raw, want string
	}{
		{"epic localhost", "epic", "http://localhost/?code=epic-code", "epic-code"},
		{"epic redirect json", "epic", "https://www.epicgames.com/id/api/redirect?authorizationCode=epic-json", "epic-json"},
		{"epic login page is not a result", "epic", "https://www.epicgames.com/id/login?responseType=code", ""},
		{"gog success page", "gog", "https://embed.gog.com/on_login_success?code=gog-code&origin=client", "gog-code"},
		{"gog login page is not a result", "gog", "https://auth.gog.com/auth?client_id=x&response_type=code", ""},
		{"amazon authorization code", "amazon", "https://www.amazon.com/ap/oa?openid.oa2.authorization_code=amazon-code&x=1", "amazon-code"},
		{"amazon login page is not a result", "amazon", "https://amazon.com/ap/signin?openid.oa2.response_type=code", ""},
		{"unknown store", "steam", "https://example.test/?code=x", ""},
		{"garbage", "epic", "://not a url", ""},
	}
	for _, c := range cases {
		if got := CodeFromURL(c.store, c.raw); got != c.want {
			t.Errorf("%s: CodeFromURL(%q) = %q, want %q", c.name, c.raw, got, c.want)
		}
	}
}

func TestLoginURL(t *testing.T) {
	if got := LoginURL("epic", "https://legendary.gl/epiclogin"); got != EpicLoginURL {
		t.Errorf("epic auto URL = %q, want %q", got, EpicLoginURL)
	}
	if !strings.Contains(EpicLoginURL, "redirectUrl=") || !strings.Contains(EpicLoginURL, "clientId") {
		t.Errorf("EpicLoginURL missing redirectUrl/clientId: %q", EpicLoginURL)
	}
	if got := LoginURL("gog", "https://auth.gog.com/auth"); got != "https://auth.gog.com/auth" {
		t.Errorf("gog auto URL lost the provider URL: %q", got)
	}
}

func TestEpicRedirectJSONHelpers(t *testing.T) {
	if !isEpicRedirectURL("https://www.epicgames.com/id/api/redirect?clientId=34a02cf8f4414e29b15921876da36f9a&responseType=code") {
		t.Fatal("expected epic redirect URL match")
	}
	if isEpicRedirectURL("https://evil.example.com/id/api/redirect") {
		t.Fatal("must not match non-epic host")
	}
	if got := epicCodeFromJSON(`{"redirectUrl":"https://localhost/epic/callback","authorizationCode":"abc123","exchangeCode":null}`); got != "abc123" {
		t.Fatalf("epicCodeFromJSON = %q, want abc123", got)
	}
}

func TestPollReadsEpicAuthorizationCodeOverCDPWebSocket(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/list":
			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/devtools/page/1"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode([]map[string]string{{
				"type":                 "page",
				"url":                  "https://www.epicgames.com/id/api/redirect?clientId=34a02cf8f4414e29b15921876da36f9a&responseType=code",
				"webSocketDebuggerUrl": wsURL,
			}})
		case "/devtools/page/1":
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			key := r.Header.Get("Sec-WebSocket-Key")
			sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			accept := base64.StdEncoding.EncodeToString(sum[:])
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)
			_ = rw.Flush()
			// Read client's masked Runtime.evaluate frame.
			if _, err := wsReadMessage(bufio.NewReader(rw), rw); err != nil {
				return
			}
			reply := []byte(`{"id":1,"result":{"result":{"value":"{\"authorizationCode\":\"cdp-epic-code\"}"}}}`)
			var frame []byte
			frame = append(frame, 0x81)
			if len(reply) < 126 {
				frame = append(frame, byte(len(reply)))
			} else {
				var ext [2]byte
				binary.BigEndian.PutUint16(ext[:], uint16(len(reply)))
				frame = append(frame, 126, ext[0], ext[1])
			}
			frame = append(frame, reply...)
			_, _ = io.WriteString(conn, string(frame))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var port int
	_, _ = fmt.Sscanf(srv.URL, "http://127.0.0.1:%d", &port)
	s := &Session{port: port, client: srv.Client()}
	if got := s.poll("epic"); got != "cdp-epic-code" {
		t.Fatalf("poll(epic) = %q, want cdp-epic-code", got)
	}
	// Verify client is reused across calls.
	if s.httpClient() != srv.Client() {
		t.Fatal("expected Session.httpClient to reuse existing client")
	}
	s.Close()
}

func TestAvailableFindsFlatpakBrowser(t *testing.T) {
	binDir := t.TempDir()
	flatpakBin := filepath.Join(binDir, "flatpak")
	if err := os.WriteFile(flatpakBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	appDir := filepath.Join(home, ".local", "share", "flatpak", "app", "com.brave.Browser")
	if err := os.MkdirAll(appDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("HOME", home)
	// Skip snap paths if host happens to have one.
	origSnap := snapCandidates
	snapCandidates = nil
	t.Cleanup(func() { snapCandidates = origSnap })

	got, ok := Available()
	if !ok || got != "flatpak:com.brave.Browser" {
		t.Fatalf("Available() = %q ok=%v, want flatpak:com.brave.Browser", got, ok)
	}
}

func TestOpenRetriesOnceOnImmediateExit(t *testing.T) {
	pythonBin, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found")
	}
	binDir := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "count")
	script := `#!/bin/sh
n=0
if [ -f "` + stateFile + `" ]; then read n < "` + stateFile + `"; fi
n=$((n+1))
echo "$n" > "` + stateFile + `"
if [ "$n" -eq 1 ]; then exit 1; fi
port=""
for arg in "$@"; do
  case "$arg" in
    --remote-debugging-port=*) port="${arg#*=}" ;;
  esac
done
exec "` + pythonBin + `" -c '
import http.server, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200); self.end_headers(); self.wfile.write(b"{}")
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", int(sys.argv[1])), H).serve_forever()
' "$port"
`
	if err := os.WriteFile(filepath.Join(binDir, "chromium"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := Open(ctx, "gog", "https://example.test")
	if err != nil {
		t.Fatalf("Open did not retry after immediate exit: %v", err)
	}
	defer sess.Close()
	raw, _ := os.ReadFile(stateFile)
	if strings.TrimSpace(string(raw)) != "2" {
		t.Fatalf("expected 2 launch attempts, got %q", strings.TrimSpace(string(raw)))
	}
}
