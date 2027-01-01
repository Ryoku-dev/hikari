package browserlogin

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const EpicLoginURL = "https://www.epicgames.com/id/login?redirectUrl=https%3A%2F%2Fwww.epicgames.com%2Fid%2Fapi%2Fredirect%3FclientId%3D34a02cf8f4414e29b15921876da36f9a%26responseType%3Dcode"

const EpicUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) EpicGamesLauncher"

var candidates = []string{
	"chromium", "chromium-browser", "google-chrome", "google-chrome-stable",
	"brave", "brave-browser", "microsoft-edge", "microsoft-edge-stable",
	"vivaldi", "vivaldi-stable",
}

var snapCandidates = []string{
	"/snap/bin/chromium",
	"/snap/bin/brave",
	"/snap/bin/opera",
}

var flatpakCandidates = []string{
	"com.google.Chrome",
	"org.chromium.Chromium",
	"com.brave.Browser",
	"com.microsoft.Edge",
	"com.vivaldi.Vivaldi",
}

type browserLaunch struct {
	bin       string
	flatpakID string
}

func resolveBrowser() (browserLaunch, bool) {
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			return browserLaunch{bin: path}, true
		}
	}
	for _, path := range snapCandidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return browserLaunch{bin: path}, true
		}
	}
	if flatpakBin, err := exec.LookPath("flatpak"); err == nil {
		home, _ := os.UserHomeDir()
		var roots []string
		if home != "" {
			roots = append(roots, filepath.Join(home, ".local", "share", "flatpak", "app"))
		}
		roots = append(roots, "/var/lib/flatpak/app")
		for _, appID := range flatpakCandidates {
			for _, root := range roots {
				if info, err := os.Stat(filepath.Join(root, appID)); err == nil && info.IsDir() {
					return browserLaunch{bin: flatpakBin, flatpakID: appID}, true
				}
			}
		}
	}
	return browserLaunch{}, false
}

func Available() (string, bool) {
	b, ok := resolveBrowser()
	if !ok {
		return "", false
	}
	if b.flatpakID != "" {
		return "flatpak:" + b.flatpakID, true
	}
	return b.bin, true
}

func LoginURL(store, fallback string) string {
	if store == "epic" {
		return EpicLoginURL
	}
	return fallback
}

func CodeFromURL(store, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return ""
	}
	q := u.Query()
	switch store {
	case "epic":
		if code := q.Get("code"); code != "" {
			return code
		}
		return q.Get("authorizationCode")
	case "gog":
		return q.Get("code")
	case "amazon":
		return q.Get("openid.oa2.authorization_code")
	}
	return ""
}

func isEpicRedirectURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "epicgames.com" || strings.HasSuffix(host, ".epicgames.com")) &&
		strings.TrimSuffix(u.Path, "/") == "/id/api/redirect"
}

func epicCodeFromJSON(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	var payload struct {
		AuthorizationCode string `json:"authorizationCode"`
		Code              string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return ""
	}
	if payload.AuthorizationCode != "" {
		return payload.AuthorizationCode
	}
	return payload.Code
}

type Session struct {
	cmd     *exec.Cmd
	port    int
	profile string
	client  *http.Client
	exited  chan struct{}
	closed  bool
}

func Open(ctx context.Context, store, loginURL string) (*Session, error) {
	browser, ok := resolveBrowser()
	if !ok {
		return nil, fmt.Errorf("no Chromium-family browser found; install chromium or use manual login")
	}
	profile, err := os.MkdirTemp("", "hikari-login-")
	if err != nil {
		return nil, fmt.Errorf("cannot create a private browser profile: %w", err)
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		port, err := freePort()
		if err != nil {
			os.RemoveAll(profile)
			return nil, fmt.Errorf("cannot reserve a browser debugging port: %w", err)
		}

		var args []string
		if browser.flatpakID != "" {
			args = append(args, "run", "--filesystem="+profile, browser.flatpakID)
		}
		args = append(args,
			"--user-data-dir="+profile,
			"--remote-debugging-address=127.0.0.1",
			"--remote-debugging-port="+strconv.Itoa(port),
			"--no-first-run",
			"--no-default-browser-check",
			"--disable-session-crashed-bubble",
			"--disable-sync",
			"--password-store=basic",
			"--window-size=1280,900",
		)
		if store == "epic" {
			args = append(args, "--user-agent="+EpicUserAgent)
		}
		args = append(args, loginURL)

		cmd := exec.Command(browser.bin, args...)
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			os.RemoveAll(profile)
			return nil, fmt.Errorf("cannot start %s: %w", browser.bin, err)
		}
		s := &Session{
			cmd:     cmd,
			port:    port,
			profile: profile,
			client:  &http.Client{Timeout: 700 * time.Millisecond},
			exited:  make(chan struct{}),
		}
		go func() {
			_ = cmd.Wait()
			close(s.exited)
		}()

		readyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = s.waitDevTools(readyCtx)
		cancel()
		if err == nil {
			return s, nil
		}
		lastErr = err
		// Tear down the failed process; keep profile only if retrying once on a
		// potential port-bind race.
		if attempt == 0 && strings.Contains(err.Error(), "exited before") {
			s.stopProcess()
			continue
		}
		s.Close()
		return nil, err
	}
	os.RemoveAll(profile)
	return nil, lastErr
}

func (s *Session) WaitCode(ctx context.Context, store string) (string, error) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		if code := s.poll(store); code != "" {
			return code, nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("login window timed out")
		case <-s.exited:
			return "", fmt.Errorf("login window closed before the store returned a code")
		case <-ticker.C:
		}
	}
}

func (s *Session) stopProcess() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
	}
	if s.exited == nil {
		return
	}
	select {
	case <-s.exited:
	case <-time.After(3 * time.Second):
		if s.cmd != nil && s.cmd.Process != nil {
			_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		}
		<-s.exited
	}
}

func (s *Session) Close() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	if s.client != nil {
		s.client.CloseIdleConnections()
	}
	s.stopProcess()
	if s.profile != "" {
		_ = os.RemoveAll(s.profile)
	}
}

func (s *Session) httpClient() *http.Client {
	if s.client != nil {
		return s.client
	}
	s.client = &http.Client{Timeout: 700 * time.Millisecond}
	return s.client
}

func (s *Session) waitDevTools(ctx context.Context) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if s.reachable() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the browser did not open a debugging endpoint")
		case <-s.exited:
			return fmt.Errorf("the browser exited before it could open the login page")
		case <-ticker.C:
		}
	}
}

func (s *Session) reachable() bool {
	resp, err := s.httpClient().Get(fmt.Sprintf("http://127.0.0.1:%d/json/version", s.port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (s *Session) poll(store string) string {
	resp, err := s.httpClient().Get(fmt.Sprintf("http://127.0.0.1:%d/json/list", s.port))
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var targets []struct {
		URL                  string `json:"url"`
		Type                 string `json:"type"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return ""
	}
	for _, target := range targets {
		if target.Type != "" && target.Type != "page" {
			continue
		}
		if code := CodeFromURL(store, target.URL); code != "" {
			return code
		}
		if store == "epic" && isEpicRedirectURL(target.URL) && target.WebSocketDebuggerURL != "" {
			if body := cdpEvalBody(target.WebSocketDebuggerURL); body != "" {
				if code := epicCodeFromJSON(body); code != "" {
					return code
				}
			}
		}
	}
	return ""
}

// cdpEvalBody connects to a local Chromium DevTools WebSocket endpoint using
// stdlib RFC 6455 framing and returns document.body.innerText.
func cdpEvalBody(wsURL string) string {
	u, err := url.Parse(wsURL)
	if err != nil || u.Scheme != "ws" {
		return ""
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return ""
	}
	conn, err := net.DialTimeout("tcp", u.Host, 700*time.Millisecond)
	if err != nil {
		return ""
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1500 * time.Millisecond))

	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return ""
	}
	wsKey := base64.StdEncoding.EncodeToString(keyBytes)
	reqPath := u.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n", reqPath, u.Host, wsKey)
	if _, err := io.WriteString(conn, req); err != nil {
		return ""
	}
	br := bufio.NewReader(conn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, " 101 ") {
		return ""
	}
	var accept string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return ""
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Sec-WebSocket-Accept") {
			accept = strings.TrimSpace(v)
		}
	}
	sum := sha1.Sum([]byte(wsKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if accept != "" && accept != base64.StdEncoding.EncodeToString(sum[:]) {
		return ""
	}

	payload := []byte(`{"id":1,"method":"Runtime.evaluate","params":{"expression":"document.body ? document.body.innerText : ''","returnByValue":true}}`)
	if err := wsWriteText(conn, payload); err != nil {
		return ""
	}
	for i := 0; i < 8; i++ {
		msg, err := wsReadMessage(br, conn)
		if err != nil {
			return ""
		}
		var reply struct {
			ID     int `json:"id"`
			Result struct {
				Result struct {
					Value string `json:"value"`
				} `json:"result"`
			} `json:"result"`
		}
		if json.Unmarshal(msg, &reply) == nil && reply.ID == 1 {
			return reply.Result.Result.Value
		}
	}
	return ""
}

func wsWriteText(w io.Writer, payload []byte) error {
	return wsWriteFrame(w, 0x1, payload)
}

func wsWriteFrame(w io.Writer, opcode byte, payload []byte) error {
	var header []byte
	header = append(header, 0x80|opcode)
	n := len(payload)
	switch {
	case n < 126:
		header = append(header, 0x80|byte(n))
	case n <= 0xffff:
		header = append(header, 0x80|126, byte(n>>8), byte(n))
	default:
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(n))
		header = append(header, 0x80|127)
		header = append(header, ext[:]...)
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	masked := make([]byte, n)
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if _, err := w.Write(header); err != nil {
		return err
	}
	_, err := w.Write(masked)
	return err
}

func wsReadMessage(br *bufio.Reader, w io.Writer) ([]byte, error) {
	var full []byte
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(br, hdr[:]); err != nil {
			return nil, err
		}
		fin := hdr[0]&0x80 != 0
		opcode := hdr[0] & 0x0f
		masked := hdr[1]&0x80 != 0
		length := uint64(hdr[1] & 0x7f)
		switch length {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return nil, err
			}
			length = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(br, ext[:]); err != nil {
				return nil, err
			}
			length = binary.BigEndian.Uint64(ext[:])
		}
		if length > 4<<20 {
			return nil, fmt.Errorf("ws frame too large")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(br, mask[:]); err != nil {
				return nil, err
			}
		}
		data := make([]byte, length)
		if _, err := io.ReadFull(br, data); err != nil {
			return nil, err
		}
		if masked {
			for i := range data {
				data[i] ^= mask[i%4]
			}
		}
		switch opcode {
		case 0x8:
			return nil, io.EOF
		case 0x9: // ping
			_ = wsWriteFrame(w, 0xA, data)
			continue
		case 0xA: // pong
			continue
		case 0x0, 0x1, 0x2:
			full = append(full, data...)
			if fin {
				return full, nil
			}
		}
	}
}

func freePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}
