package sources

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Delivery modes for external download mirrors.
const (
	ModeTorrent = "torrent"
	ModeDirect  = "direct"
	ModeAPI     = "api"
	ModeBrowser = "browser"
)

// realistic desktop browser User-Agents matching Hydra's user_agent.rs.
var defaultBrowserUserAgents = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 14.7; rv:133.0) Gecko/20100101 Firefox/133.0",
	"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
}

var (
	browserUAOnce     sync.Once
	browserUAValue    string
	browserUAMu       sync.RWMutex
	browserUAOverride string
)

// BrowserUserAgent returns one realistic desktop browser User-Agent chosen
// once per process so hoster unlocks and downloads present the same browser.
func BrowserUserAgent() string {
	browserUAMu.RLock()
	ov := browserUAOverride
	browserUAMu.RUnlock()
	if ov != "" {
		return ov
	}
	browserUAOnce.Do(func() {
		idx := 0
		if n, err := rand.Int(rand.Reader, big.NewInt(int64(len(defaultBrowserUserAgents)))); err == nil {
			idx = int(n.Int64())
		}
		browserUAValue = defaultBrowserUserAgents[idx]
	})
	return browserUAValue
}

func gofileUserAgent() string {
	if v := strings.TrimSpace(os.Getenv("GOFILE_USER_AGENT")); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv("GF_USERAGENT")); v != "" {
		return v
	}
	return BrowserUserAgent()
}

// Mirror describes a single downloadable URI inside a DownloadOption,
// enriched with hoster metadata so the UI can show selectable mirrors and
// distinguish auto-downloadable links from browser-only hosters.
type Mirror struct {
	URI   string `json:"uri"`
	Host  string `json:"host"`
	Label string `json:"label"`
	Mode  string `json:"mode"`
	Auto  bool   `json:"auto"`
	Group int    `json:"group,omitempty"`
}

// MirrorError explains why a specific mirror failed and carries the URL to
// open in a browser when the hoster requires manual interaction or blocks
// direct HTTP clients.
type MirrorError struct {
	URI        string
	Host       string
	Label      string
	Reason     string
	BrowserURL string
	StatusCode int
	IsHTML     bool
}

func (e *MirrorError) Error() string {
	label := e.Label
	if label == "" {
		label = e.Host
	}
	if label == "" {
		label = "mirror"
	}
	return fmt.Sprintf("%s: %s", label, e.Reason)
}

// FormatMirrorErrors combines one or more mirror failures into a concise
// message that preserves every attempted host instead of hiding earlier errors.
func FormatMirrorErrors(errs []error) string {
	if len(errs) == 0 {
		return ""
	}
	parts := make([]string, 0, len(errs))
	seen := map[string]bool{}
	for _, err := range errs {
		if err == nil {
			continue
		}
		msg := strings.TrimSpace(err.Error())
		if msg == "" || seen[msg] {
			continue
		}
		seen[msg] = true
		parts = append(parts, msg)
	}
	return strings.Join(parts, "; ")
}

// PrimaryBrowserURL returns the best browser fallback URL from a list of
// mirror failures (preferring the first HTTP(S) mirror that failed with a
// browser gate, 403, or HTML interstitial).
func PrimaryBrowserURL(errs []error) string {
	for _, err := range errs {
		var me *MirrorError
		if errors.As(err, &me) && me.BrowserURL != "" {
			return me.BrowserURL
		}
	}
	return ""
}

// IsValidDownloadURI reports whether raw is a usable http(s) URL or magnet
// link. Empty strings, javascript: pseudo-links, and hostless URLs are
// rejected so catalogs never report un-downloadable entries.
func IsValidDownloadURI(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "magnet:?") {
		return len(s) > len("magnet:?") && strings.Contains(lower, "xt=")
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

type hostRule struct {
	suffix string
	host   string
	label  string
	mode   string
	auto   bool
}

var knownHosts = []hostRule{
	// Auto-supported direct/API hosters (matching Hydra Launcher 1-to-1)
	{suffix: "gofile.io", host: "gofile", label: "Gofile", mode: ModeAPI, auto: true},
	{suffix: "pixeldrain.com", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "pixeldrain.dev", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "pixeldrain.net", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "mediafire.com", host: "mediafire", label: "MediaFire", mode: ModeAPI, auto: true},
	{suffix: "fuckingfast.co", host: "fuckingfast", label: "FuckingFast", mode: ModeAPI, auto: true},
	{suffix: "fuckingfast.net", host: "fuckingfast", label: "FuckingFast", mode: ModeAPI, auto: true},
	{suffix: "rootz.so", host: "rootz", label: "Rootz", mode: ModeAPI, auto: true},
	{suffix: "filekeeper.net", host: "filekeeper", label: "FileKeeper", mode: ModeAPI, auto: true},
	{suffix: "buzzheavier.com", host: "buzzheavier", label: "BuzzHeavier", mode: ModeAPI, auto: true},
	{suffix: "bzzhr.to", host: "buzzheavier", label: "BuzzHeavier", mode: ModeAPI, auto: true},
	{suffix: "bzzhr.co", host: "buzzheavier", label: "BuzzHeavier", mode: ModeAPI, auto: true},
	{suffix: "buzzheavier.io", host: "buzzheavier", label: "BuzzHeavier", mode: ModeAPI, auto: true},

	// Direct file hosters (still validated against HTML error pages)
	{suffix: "fileditchfiles.st", host: "fileditch", label: "FileDitch", mode: ModeDirect, auto: true},

	// Known browser-only / gated / interstitial hosters (never auto-downloaded as direct)
	{suffix: "datanodes.to", host: "datanodes", label: "DataNodes", mode: ModeBrowser, auto: false},
	{suffix: "vikingfile.com", host: "vikingfile", label: "VikingFile", mode: ModeBrowser, auto: false},
	{suffix: "vik1ngfile.site", host: "vikingfile", label: "VikingFile", mode: ModeBrowser, auto: false},
	{suffix: "1fichier.com", host: "1fichier", label: "1fichier", mode: ModeBrowser, auto: false},
	{suffix: "qiwi.gg", host: "qiwi", label: "Qiwi", mode: ModeBrowser, auto: false},
	{suffix: "mega.nz", host: "mega", label: "MEGA", mode: ModeBrowser, auto: false},
	{suffix: "megadb.net", host: "megadb", label: "MegaDB", mode: ModeBrowser, auto: false},
	{suffix: "rapidgator.net", host: "rapidgator", label: "Rapidgator", mode: ModeBrowser, auto: false},
	{suffix: "send.cm", host: "sendcm", label: "Send.cm", mode: ModeBrowser, auto: false},
	{suffix: "send.now", host: "sendnow", label: "Send.now", mode: ModeBrowser, auto: false},
	{suffix: "workupload.com", host: "workupload", label: "Workupload", mode: ModeBrowser, auto: false},
	{suffix: "drive.google.com", host: "gdrive", label: "Google Drive", mode: ModeBrowser, auto: false},
	{suffix: "dropbox.com", host: "dropbox", label: "Dropbox", mode: ModeBrowser, auto: false},
	{suffix: "freegogpcgames.com", host: "freegog", label: "FreeGOG", mode: ModeBrowser, auto: false},
	{suffix: "uploadhaven.com", host: "uploadhaven", label: "UploadHaven", mode: ModeBrowser, auto: false},
	{suffix: "akirabox.com", host: "akirabox", label: "AkiraBox", mode: ModeBrowser, auto: false},
	{suffix: "akirabox.to", host: "akirabox", label: "AkiraBox", mode: ModeBrowser, auto: false},
	{suffix: "krakenfiles.com", host: "krakenfiles", label: "KrakenFiles", mode: ModeBrowser, auto: false},
	{suffix: "hexload.com", host: "hexload", label: "HexLoad", mode: ModeBrowser, auto: false},
	{suffix: "filecrypt.cc", host: "filecrypt", label: "FileCrypt", mode: ModeBrowser, auto: false},
	{suffix: "filecrypt.co", host: "filecrypt", label: "FileCrypt", mode: ModeBrowser, auto: false},
	{suffix: "fitgirl-repacks.site", host: "fitgirl", label: "FitGirl", mode: ModeBrowser, auto: false},
	{suffix: "dodi-repacks.site", host: "dodi", label: "DODI", mode: ModeBrowser, auto: false},
	{suffix: "steamrip.com", host: "steamrip", label: "SteamRip", mode: ModeBrowser, auto: false},
	{suffix: "modsfire.com", host: "modsfire", label: "ModsFire", mode: ModeBrowser, auto: false},
	{suffix: "ranoz.gg", host: "ranoz", label: "Ranoz", mode: ModeBrowser, auto: false},
	{suffix: "terabox.com", host: "terabox", label: "TeraBox", mode: ModeBrowser, auto: false},
	{suffix: "fileditch.com", host: "fileditch", label: "FileDitch", mode: ModeBrowser, auto: false},
	{suffix: "gofile.me", host: "gofile", label: "Gofile", mode: ModeBrowser, auto: false},
	{suffix: "pixeldrain.co", host: "pixeldrain", label: "PixelDrain", mode: ModeBrowser, auto: false},
}

// ClassifyURI classifies a download URI into a structured Mirror record.
func ClassifyURI(raw string) Mirror {
	return ClassifyURIGroup(raw, 0)
}

// ClassifyURIGroup classifies a download URI and records its 1-based group.
func ClassifyURIGroup(raw string, group int) Mirror {
	s := strings.TrimSpace(raw)
	m := Mirror{URI: s, Group: group}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "magnet:") {
		m.Host = "magnet"
		m.Label = "Magnet"
		m.Mode = ModeTorrent
		m.Auto = true
		return m
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		m.Host = "unknown"
		m.Label = "Link"
		m.Mode = ModeBrowser
		m.Auto = false
		return m
	}
	hostname := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	if hostname == "archive.org" || strings.HasSuffix(hostname, ".archive.org") {
		m.Host = "archive"
		m.Label = "Archive.org"
		if _, ok := normalizeArchiveOrgURL(u); ok {
			m.Mode = ModeDirect
			m.Auto = true
		} else {
			m.Mode = ModeBrowser
			m.Auto = false
		}
		return m
	}
	for _, rule := range knownHosts {
		if hostname == rule.suffix || strings.HasSuffix(hostname, "."+rule.suffix) {
			m.Host = rule.host
			m.Label = rule.label
			m.Mode = rule.mode
			m.Auto = rule.auto
			// Special path shapes that are browser pages instead of downloadable files.
			if rule.host == "pixeldrain" && rule.auto &&
				!strings.HasPrefix(u.Path, "/u/") &&
				!strings.HasPrefix(u.Path, "/l/") &&
				!strings.HasPrefix(u.Path, "/api/file/") {
				m.Mode = ModeBrowser
				m.Auto = false
			}
			if rule.host == "gofile" && rule.auto && !strings.HasPrefix(u.Path, "/d/") {
				m.Mode = ModeBrowser
				m.Auto = false
			}
			if rule.host == "rootz" && rule.auto && !strings.HasPrefix(u.Path, "/d/") {
				m.Mode = ModeBrowser
				m.Auto = false
			}
			return m
		}
	}
	m.Host = "direct"
	m.Label = hostname
	m.Mode = ModeDirect
	m.Auto = true
	return m
}

// BuildMirrors builds the deduplicated mirror list for an option from its
// flat URIs and optional uri_groups, preserving group numbers for grouped
// releases.
func BuildMirrors(uris []string, groups [][]string) []Mirror {
	var out []Mirror
	seen := map[string]int{} // uri -> index in out
	for gi, grp := range groups {
		for _, raw := range grp {
			if !IsValidDownloadURI(raw) {
				continue
			}
			u := strings.TrimSpace(raw)
			if idx, ok := seen[u]; ok {
				if out[idx].Group == 0 {
					out[idx].Group = gi + 1
				}
				continue
			}
			seen[u] = len(out)
			out = append(out, ClassifyURIGroup(u, gi+1))
		}
	}
	for _, raw := range uris {
		if !IsValidDownloadURI(raw) {
			continue
		}
		u := strings.TrimSpace(raw)
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = len(out)
		out = append(out, ClassifyURI(u))
	}
	return out
}

// populateOptionMirrors ensures o.Mirrors is populated from o.URIs/o.URIGroups.
func populateOptionMirrors(o *DownloadOption) {
	o.Mirrors = BuildMirrors(o.URIs, o.URIGroups)
}

// OptionSummary summarizes what download methods a game offers.
type OptionSummary struct {
	AutoCount    int
	TorrentCount int
	DirectCount  int
	BrowserOnly  bool
	Hosts        []string
}

// SummarizeGame computes mirror capability metadata for a catalog game.
func SummarizeGame(g Game) OptionSummary {
	var s OptionSummary
	seenHost := map[string]bool{}
	for _, o := range g.Options {
		mirrors := o.Mirrors
		if len(mirrors) == 0 {
			mirrors = BuildMirrors(o.URIs, o.URIGroups)
		}
		optAuto, optTorrent, optDirect := false, false, false
		for _, m := range mirrors {
			if m.Label != "" && !seenHost[m.Label] {
				seenHost[m.Label] = true
				s.Hosts = append(s.Hosts, m.Label)
			}
			if m.Auto {
				optAuto = true
			}
			if m.Mode == ModeTorrent {
				optTorrent = true
			}
			if m.Mode == ModeDirect || m.Mode == ModeAPI {
				optDirect = true
			}
		}
		if optAuto {
			s.AutoCount++
		}
		if optTorrent {
			s.TorrentCount++
		}
		if optDirect {
			s.DirectCount++
		}
	}
	s.BrowserOnly = len(g.Options) > 0 && s.AutoCount == 0
	return s
}

func gameMatchesMode(g Game, mode string) bool {
	return summaryMatchesMode(SummarizeGame(g), mode)
}

func summaryMatchesMode(s OptionSummary, mode string) bool {
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case "", "all":
		return true
	case "auto":
		return s.AutoCount > 0
	case "torrent":
		return s.TorrentCount > 0
	case "direct":
		return s.DirectCount > 0
	case "browser":
		return s.BrowserOnly
	default:
		return true
	}
}

// Overridable hoster endpoints and timings for offline unit tests.
var (
	gofileAPIBase          = "https://api.gofile.io"
	gofileWebsiteURL       = "https://gofile.io/"
	gofileAltCDNBase       = "https://gofilecdn.eu.cc"
	gofileRetryBaseDelay   = time.Second
	gofileAltCDNTimeout    = 5 * time.Second
	gofileAltCDNProbeTTL   = 15 * time.Second
	gofileCheckHEAD        = false
	pixeldrainAPIBase      = "https://pixeldrain.com/api"
	rootzBaseURL           = "https://www.rootz.so"
	filekeeperOrigin       = "https://filekeeper.net"
	filekeeperMaxCountdown = 30 * time.Second
)

const (
	gofileLanguage    = "en-US"
	gofilePageSize    = 1000
	gofileCacheFile   = "gofile-guest-token.json"
	gofileCacheVer    = 1
	gofileRateLimit   = "RATE_LIMIT:Gofile rate limit reached. Please enable a VPN and try again in a few minutes."
	filekeeperMaxHops = 5
)

var (
	gofileCacheDirMu sync.RWMutex
	gofileCacheDir   string
)

// SetGofileCacheDir configures where gofile-guest-token.json is stored.
// Leaving it empty falls back to $XDG_DATA_HOME/hikari when set.
func SetGofileCacheDir(dir string) {
	gofileCacheDirMu.Lock()
	gofileCacheDir = strings.TrimSpace(dir)
	gofileCacheDirMu.Unlock()
}

func getGofileTokenCachePath() string {
	gofileCacheDirMu.RLock()
	dir := gofileCacheDir
	gofileCacheDirMu.RUnlock()
	if dir == "" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
			dir = filepath.Join(xdg, "hikari")
		}
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, gofileCacheFile)
}

// ResolvedLink is one direct downloadable file resolved from a mirror URL.
type ResolvedLink struct {
	URL     string
	Name    string
	Headers map[string]string
}

// ResolveMirror converts supported public API hoster links into a direct
// download URL without bypassing any CAPTCHA or anti-bot gate.
func ResolveMirror(ctx context.Context, client *http.Client, rawURL string) (string, map[string]string, error) {
	links, err := ResolveMirrorLinks(ctx, client, rawURL)
	if err != nil {
		return "", nil, err
	}
	return links[0].URL, links[0].Headers, nil
}

// ResolveMirrorLinks converts supported hoster links into one or more direct
// download URLs (returning all volume parts sorted naturally for multi-part
// Gofile folders and PixelDrain lists). ModeBrowser hosters short-circuit
// immediately without making any network request.
func ResolveMirrorLinks(ctx context.Context, client *http.Client, rawURL string) ([]ResolvedLink, error) {
	m := ClassifyURI(rawURL)
	if m.Mode == ModeBrowser {
		reason := "requires browser"
		if m.Host == "archive" {
			reason = "item page — open in browser to pick a file"
		}
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason: reason, BrowserURL: rawURL,
		}
	}
	switch m.Host {
	case "pixeldrain":
		return resolvePixelDrainLinks(ctx, client, rawURL, m)
	case "gofile":
		return resolveGofileLinks(ctx, client, rawURL, m)
	case "mediafire":
		return resolveMediafire(ctx, client, rawURL, m)
	case "fuckingfast":
		return resolveFuckingFast(ctx, client, rawURL, m)
	case "rootz":
		return resolveRootz(ctx, client, rawURL, m)
	case "filekeeper":
		return resolveFileKeeper(ctx, client, rawURL, m)
	case "archive":
		return resolveArchiveOrg(rawURL, m)
	case "buzzheavier":
		return resolveBuzzheavier(ctx, client, rawURL, m)
	}
	return []ResolvedLink{{URL: rawURL}}, nil
}

func hosterHTTPClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func noRedirectClient(base *http.Client, jar http.CookieJar) *http.Client {
	c := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if base != nil {
		c.Transport = base.Transport
		c.Timeout = base.Timeout
		if c.Jar == nil {
			c.Jar = base.Jar
		}
	} else {
		c.Timeout = 30 * time.Second
	}
	return c
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func isRetryableHTTPStatus(status int) bool {
	switch status {
	case 408, 425, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ---- Gofile --------------------------------------------------------------

type gofileAltProbe struct {
	link    string
	expires time.Time
}

type gofileState struct {
	token  string
	secret string
	wt     string
	probes map[string]gofileAltProbe
}

var (
	gofileStateMu sync.Mutex
	gofileStates  = map[string]*gofileState{}
)

func getGofileState(base string) *gofileState {
	gofileStateMu.Lock()
	defer gofileStateMu.Unlock()
	st, ok := gofileStates[base]
	if !ok {
		st = &gofileState{probes: map[string]gofileAltProbe{}}
		gofileStates[base] = st
	}
	return st
}

func gofileConfiguredToken() string {
	return strings.TrimSpace(os.Getenv("GOFILE_TOKEN"))
}

func loadGofileGuestTokenFromDisk() string {
	p := getGofileTokenCachePath()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	var payload struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(b, &payload) != nil {
		return ""
	}
	return strings.TrimSpace(payload.Token)
}

func persistGofileGuestToken(token string) {
	p := getGofileTokenCachePath()
	if p == "" || token == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	payload := map[string]any{
		"version":   gofileCacheVer,
		"token":     token,
		"createdAt": time.Now().UnixMilli(),
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(p, append(b, '\n'), 0o600)
}

var (
	gofileWTScriptRe     = regexp.MustCompile(`(?i)<script[^>]+src=["']([^"']*wt[^"'/]*\.js)["']`)
	gofileStaticWTRe     = regexp.MustCompile(`(?i)(?:x-website-token["']?\s*[:=]\s*|generateWT\s*\([^)]*\)\s*\{\s*return\s+|(?:const|let|var)\s+wt\s*=\s*)["']([A-Za-z0-9_-]{16,128})["']`)
	gofileSecretInlineRe = regexp.MustCompile(`::\$\{[^}]+\}::([A-Za-z0-9_-]{6,128})[` + "`" + `]`)
	gofileSecretConstRe  = regexp.MustCompile(`(?i)(?:wt_?secret|website_?token_?secret|secret)\s*[:=]\s*["']([A-Za-z0-9_-]{6,128})["']`)
	gofileSecretConcatRe = regexp.MustCompile(`["']::["']\s*\+\s*["']([A-Za-z0-9_-]{6,128})["']`)
)

func extractGofileWebsiteTokenScriptURL(htmlBody, siteURL string) string {
	m := gofileWTScriptRe.FindStringSubmatch(htmlBody)
	if m == nil {
		return ""
	}
	base, err := url.Parse(siteURL)
	if err != nil {
		return ""
	}
	ref, err := base.Parse(m[1])
	if err != nil {
		return ""
	}
	bHost := strings.ToLower(base.Hostname())
	rHost := strings.ToLower(ref.Hostname())
	if ref.Scheme != base.Scheme {
		return ""
	}
	if rHost != bHost && !strings.HasSuffix(rHost, "."+bHost) {
		return ""
	}
	return ref.String()
}

func extractGofileWTTokenOrSecret(script string) (staticWT, secret string) {
	if m := gofileSecretInlineRe.FindStringSubmatch(script); m != nil {
		return "", strings.TrimSpace(m[1])
	}
	if m := gofileSecretConstRe.FindStringSubmatch(script); m != nil {
		return "", strings.TrimSpace(m[1])
	}
	if m := gofileSecretConcatRe.FindStringSubmatch(script); m != nil {
		return "", strings.TrimSpace(m[1])
	}
	if m := gofileStaticWTRe.FindStringSubmatch(script); m != nil {
		return strings.TrimSpace(m[1]), ""
	}
	return "", ""
}

func computeGofileWebsiteToken(ua, accountToken, secret string, now time.Time) string {
	slot := now.Unix() / 14400
	return sha256Hex(fmt.Sprintf("%s::%s::%s::%d::%s", ua, gofileLanguage, accountToken, slot, secret))
}

func resolveGofileWebsiteToken(ctx context.Context, client *http.Client, apiBase, accountToken string) string {
	st := getGofileState(apiBase)
	gofileStateMu.Lock()
	cachedWT := st.wt
	cachedSecret := st.secret
	gofileStateMu.Unlock()
	if cachedWT != "" {
		return cachedWT
	}
	if cachedSecret != "" {
		return computeGofileWebsiteToken(gofileUserAgent(), accountToken, cachedSecret, time.Now())
	}

	site := strings.TrimSpace(gofileWebsiteURL)
	// Avoid calling live gofile.io when API is redirected to a local test server
	// and website URL was not explicitly redirected.
	if apiBase != "https://api.gofile.io" && site == "https://gofile.io/" {
		return ""
	}
	if site == "" {
		return ""
	}
	baseParsed, err := url.Parse(site)
	if err != nil {
		return ""
	}
	origin := baseParsed.Scheme + "://" + baseParsed.Host

	var scriptURLs []string
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, site, nil)
	if err == nil {
		req.Header.Set("User-Agent", gofileUserAgent())
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		if resp, err := client.Do(req); err == nil {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				if found := extractGofileWebsiteTokenScriptURL(string(b), site); found != "" {
					scriptURLs = append(scriptURLs, found)
				}
			}
		}
	}
	for _, rel := range []string{"/js/wt.obf.js", "/dist/js/wt.obf.js"} {
		candidate := origin + rel
		dup := false
		for _, u := range scriptURLs {
			if u == candidate {
				dup = true
				break
			}
		}
		if !dup {
			scriptURLs = append(scriptURLs, candidate)
		}
	}

	for _, su := range scriptURLs {
		sreq, err := http.NewRequestWithContext(ctx, http.MethodGet, su, nil)
		if err != nil {
			continue
		}
		sreq.Header.Set("User-Agent", gofileUserAgent())
		sreq.Header.Set("Accept", "application/javascript, text/javascript, */*;q=0.8")
		sreq.Header.Set("Referer", site)
		sresp, err := client.Do(sreq)
		if err != nil {
			continue
		}
		sb, _ := io.ReadAll(io.LimitReader(sresp.Body, 2<<20))
		sresp.Body.Close()
		if sresp.StatusCode < 200 || sresp.StatusCode >= 300 {
			continue
		}
		script := string(sb)
		if strings.HasPrefix(strings.TrimSpace(script), "<") {
			continue
		}
		staticWT, secret := extractGofileWTTokenOrSecret(script)
		if secret != "" {
			gofileStateMu.Lock()
			st.secret = secret
			gofileStateMu.Unlock()
			return computeGofileWebsiteToken(gofileUserAgent(), accountToken, secret, time.Now())
		}
		if staticWT != "" {
			gofileStateMu.Lock()
			st.wt = staticWT
			gofileStateMu.Unlock()
			return staticWT
		}
	}
	return ""
}

func setGofileHeaders(req *http.Request, accountToken, wt string) {
	req.Header.Set("User-Agent", gofileUserAgent())
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", "https://gofile.io")
	req.Header.Set("Referer", "https://gofile.io/")
	req.Header.Set("X-BL", gofileLanguage)
	if wt != "" {
		req.Header.Set("X-Website-Token", wt)
	}
	if accountToken != "" {
		req.Header.Set("Authorization", "Bearer "+accountToken)
	}
}

func gofileHashPassword(pw string) string {
	trimmed := strings.TrimSpace(pw)
	if len(trimmed) == 64 {
		allHex := true
		for i := 0; i < len(trimmed); i++ {
			c := trimmed[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				allHex = false
				break
			}
		}
		if allHex {
			return strings.ToLower(trimmed)
		}
	}
	return sha256Hex(trimmed)
}

func gofileAuthorize(ctx context.Context, client *http.Client, base string, forceRefresh bool) (string, int, error) {
	if configured := gofileConfiguredToken(); configured != "" {
		st := getGofileState(base)
		gofileStateMu.Lock()
		st.token = configured
		gofileStateMu.Unlock()
		return configured, http.StatusOK, nil
	}
	st := getGofileState(base)
	if !forceRefresh {
		gofileStateMu.Lock()
		tok := st.token
		gofileStateMu.Unlock()
		if tok != "" {
			return tok, http.StatusOK, nil
		}
		if base == "https://api.gofile.io" {
			if diskTok := loadGofileGuestTokenFromDisk(); diskTok != "" {
				gofileStateMu.Lock()
				st.token = diskTok
				gofileStateMu.Unlock()
				return diskTok, http.StatusOK, nil
			}
		}
	}

	wt := resolveGofileWebsiteToken(ctx, client, base, "")
	var lastErr error
	var lastStatus int
	for attempt := 0; attempt < 3; attempt++ {
		acctReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/accounts", bytes.NewReader([]byte("{}")))
		if err != nil {
			return "", 0, err
		}
		acctReq.Header.Set("Content-Type", "application/json")
		setGofileHeaders(acctReq, "", wt)
		acctResp, err := client.Do(acctReq)
		if err != nil {
			if ctx.Err() != nil {
				return "", 0, ctx.Err()
			}
			lastErr = fmt.Errorf("API unreachable: %w", err)
			if attempt < 2 {
				if serr := sleepWithContext(ctx, gofileRetryBaseDelay*(1<<attempt)); serr != nil {
					return "", 0, serr
				}
				continue
			}
			return "", 0, lastErr
		}
		acctBody, _ := io.ReadAll(io.LimitReader(acctResp.Body, 1<<20))
		acctResp.Body.Close()
		lastStatus = acctResp.StatusCode

		var acct struct {
			Status string `json:"status"`
			Data   struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		parsedOK := json.Unmarshal(acctBody, &acct) == nil
		if parsedOK && acct.Status == "ok" && acct.Data.Token != "" {
			tok := acct.Data.Token
			gofileStateMu.Lock()
			st.token = tok
			gofileStateMu.Unlock()
			if base == "https://api.gofile.io" || gofileCacheDir != "" {
				persistGofileGuestToken(tok)
			}
			return tok, acctResp.StatusCode, nil
		}
		rateLimited := (parsedOK && acct.Status == "error-rateLimit") || acctResp.StatusCode == http.StatusTooManyRequests
		if attempt < 2 && (rateLimited || isRetryableHTTPStatus(acctResp.StatusCode)) {
			if serr := sleepWithContext(ctx, gofileRetryBaseDelay*(1<<attempt)); serr != nil {
				return "", 0, serr
			}
			continue
		}
		if rateLimited {
			return "", acctResp.StatusCode, errors.New(gofileRateLimit)
		}
		if !parsedOK {
			return "", acctResp.StatusCode, fmt.Errorf("HTTP %d from API (open in browser)", acctResp.StatusCode)
		}
		if acct.Status != "" && acct.Status != "ok" {
			return "", acctResp.StatusCode, fmt.Errorf("account creation failed: %s", acct.Status)
		}
		return "", acctResp.StatusCode, errors.New("API did not issue a guest token (open in browser)")
	}
	if lastErr != nil {
		return "", lastStatus, lastErr
	}
	return "", lastStatus, errors.New("account creation failed after all retries")
}

func isGofileTokenAuthError(status int, apiStatus, msg string) bool {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return true
	}
	switch apiStatus {
	case "error-wrongToken", "error-notAuthenticated", "error-notPremium":
		return true
	}
	lower := strings.ToLower(msg)
	for _, pat := range []string{"invalid or expired", "notauthenticated", "wrongtoken", "badtoken", "notpremium", "denied access", "authorization"} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func gofilePasswordProtected(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var b bool
	if json.Unmarshal(trimmed, &b) == nil {
		return b
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return strings.TrimSpace(s) != ""
	}
	return false
}

func gofileStatusMessage(apiStatus, id string) string {
	switch apiStatus {
	case "error-notFound":
		return fmt.Sprintf("content not found: %s", id)
	case "error-notPremium":
		return "Gofile denied access with error-notPremium (open in browser)"
	case "error-passwordRequired":
		return "password-protected (open in browser)"
	case "error-passwordWrong":
		return "password is incorrect (open in browser)"
	case "error-wrongToken", "error-notAuthenticated":
		return "token invalid or expired"
	default:
		if apiStatus != "" {
			return fmt.Sprintf("%s (open in browser)", apiStatus)
		}
		return "content unavailable (open in browser)"
	}
}

type gofileContentData struct {
	Type           string                 `json:"type"`
	Name           string                 `json:"name"`
	Link           string                 `json:"link"`
	Size           int64                  `json:"size"`
	CanAccess      *bool                  `json:"canAccess"`
	Public         *bool                  `json:"public"`
	Expire         json.RawMessage        `json:"expire"`
	Password       json.RawMessage        `json:"password"`
	PasswordStatus string                 `json:"passwordStatus"`
	Children       map[string]gofileEntry `json:"children"`
}

type gofileEntry struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	Link      string          `json:"link"`
	Size      int64           `json:"size"`
	CanAccess *bool           `json:"canAccess"`
	Password  json.RawMessage `json:"password"`
}

type gofileAPIError struct {
	status    int
	apiStatus string
	reason    string
	password  bool
}

func (e *gofileAPIError) Error() string { return e.reason }

func fetchGofileContentPage(ctx context.Context, client *http.Client, base, id, token string, page int, password string) (gofileContentData, int, error) {
	q := url.Values{}
	q.Set("page", strconv.Itoa(page))
	q.Set("pageSize", strconv.Itoa(gofilePageSize))
	q.Set("sortField", "createTime")
	q.Set("sortDirection", "-1")
	if password != "" {
		q.Set("password", gofileHashPassword(password))
	}
	wt := resolveGofileWebsiteToken(ctx, client, base, token)
	endpoint := fmt.Sprintf("%s/contents/%s?%s", base, url.PathEscape(id), q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return gofileContentData{}, 1, err
	}
	setGofileHeaders(req, token, wt)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return gofileContentData{}, 1, ctx.Err()
		}
		return gofileContentData{}, 1, &gofileAPIError{reason: "API unreachable: " + err.Error()}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	resp.Body.Close()

	var envelope struct {
		Status   string            `json:"status"`
		Data     gofileContentData `json:"data"`
		Metadata struct {
			TotalPages int `json:"totalPages"`
		} `json:"metadata"`
	}
	parsedOK := json.Unmarshal(body, &envelope) == nil
	if (parsedOK && envelope.Status == "error-rateLimit") || resp.StatusCode == http.StatusTooManyRequests {
		return gofileContentData{}, 1, &gofileAPIError{status: resp.StatusCode, apiStatus: "error-rateLimit", reason: gofileRateLimit}
	}
	if !parsedOK {
		return gofileContentData{}, 1, &gofileAPIError{
			status: resp.StatusCode,
			reason: fmt.Sprintf("HTTP %d from API (open in browser)", resp.StatusCode),
		}
	}
	if resp.StatusCode != http.StatusOK || envelope.Status != "ok" {
		isPW := envelope.Status == "error-passwordRequired" || envelope.Status == "error-passwordWrong"
		return gofileContentData{}, 1, &gofileAPIError{
			status:    resp.StatusCode,
			apiStatus: envelope.Status,
			reason:    gofileStatusMessage(envelope.Status, id),
			password:  isPW,
		}
	}
	if envelope.Data.CanAccess != nil && !*envelope.Data.CanAccess {
		reason := fmt.Sprintf("content %s is not accessible (open in browser)", id)
		isPW := false
		if gofilePasswordProtected(envelope.Data.Password) {
			isPW = true
			switch envelope.Data.PasswordStatus {
			case "passwordWrong":
				reason = "password is incorrect (open in browser)"
			default:
				reason = "password-protected (open in browser)"
			}
		} else if envelope.Data.Public != nil && !*envelope.Data.Public {
			reason = "content is private (open in browser)"
		}
		return gofileContentData{}, 1, &gofileAPIError{status: resp.StatusCode, reason: reason, password: isPW}
	}
	if password == "" && gofilePasswordProtected(envelope.Data.Password) {
		return gofileContentData{}, 1, &gofileAPIError{
			status:   resp.StatusCode,
			reason:   "password-protected (open in browser)",
			password: true,
		}
	}
	totalPages := envelope.Metadata.TotalPages
	if totalPages < 1 {
		totalPages = 1
	}
	return envelope.Data, totalPages, nil
}

func collectGofileFiles(ctx context.Context, client *http.Client, base, id, token, password string, visited map[string]bool) ([]gofileChild, error) {
	if visited[id] {
		return nil, nil
	}
	visited[id] = true

	first, totalPages, err := fetchGofileContentPage(ctx, client, base, id, token, 1, password)
	if err != nil {
		return nil, err
	}
	pages := []gofileContentData{first}
	for p := 2; p <= totalPages; p++ {
		next, _, perr := fetchGofileContentPage(ctx, client, base, id, token, p, password)
		if perr != nil {
			return nil, perr
		}
		pages = append(pages, next)
	}

	var files []gofileChild
	for _, content := range pages {
		switch content.Type {
		case "file":
			if content.Link != "" {
				name := ""
				if strings.TrimSpace(content.Name) != "" {
					name = filepath.Base(content.Name)
				}
				files = append(files, gofileChild{name: name, link: content.Link, size: content.Size})
			}
			return files, nil
		case "folder", "":
			// Continue walking children below.
		default:
			return nil, &gofileAPIError{reason: "unsupported Gofile content type: " + content.Type}
		}

		// Sort child keys for deterministic traversal order.
		keys := make([]string, 0, len(content.Children))
		for k := range content.Children {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			ch := content.Children[k]
			switch ch.Type {
			case "file":
				if ch.Link == "" {
					continue
				}
				if ch.CanAccess != nil && !*ch.CanAccess {
					continue
				}
				name := ""
				if strings.TrimSpace(ch.Name) != "" {
					name = filepath.Base(ch.Name)
				}
				files = append(files, gofileChild{name: name, link: ch.Link, size: ch.Size})
			case "folder":
				if ch.CanAccess != nil && !*ch.CanAccess {
					continue
				}
				childID := strings.TrimSpace(ch.ID)
				if childID == "" {
					childID = k
				}
				if childID == "" || visited[childID] {
					continue
				}
				nested, nerr := collectGofileFiles(ctx, client, base, childID, token, password, visited)
				if nerr != nil {
					return nil, nerr
				}
				files = append(files, nested...)
			}
		}
	}
	return files, nil
}

func checkGofileDownloadURL(ctx context.Context, client *http.Client, link, token string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, link, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", gofileUserAgent())
	req.Header.Set("Cookie", "accountToken="+token)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return errors.New(gofileRateLimit)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("failed to validate download URL: HTTP %d", resp.StatusCode)
	}
	return nil
}

func probeGofileAltCDN(ctx context.Context, client *http.Client, apiBase, id string) string {
	altBase := strings.TrimRight(strings.TrimSpace(gofileAltCDNBase), "/")
	if altBase == "" {
		return ""
	}
	// Avoid live outbound probes during offline unit tests against mock apiBase.
	if apiBase != "https://api.gofile.io" && altBase == "https://gofilecdn.eu.cc" {
		return ""
	}
	st := getGofileState(apiBase)
	gofileStateMu.Lock()
	if cached, ok := st.probes[id]; ok && cached.expires.After(time.Now()) {
		gofileStateMu.Unlock()
		return cached.link
	}
	gofileStateMu.Unlock()

	probeURL := altBase + "/" + url.PathEscape(id)
	pctx, cancel := context.WithTimeout(ctx, gofileAltCDNTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, probeURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", gofileUserAgent())
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Range", "bytes=0-0")

	result := ""
	if resp, err := client.Do(req); err == nil {
		ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
		resp.Body.Close()
		isErrorBody := strings.Contains(ct, "text/html") ||
			strings.Contains(ct, "application/xhtml") ||
			strings.Contains(ct, "text/plain") ||
			strings.Contains(ct, "application/json")
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && !isErrorBody {
			result = probeURL
		}
	}

	now := time.Now()
	gofileStateMu.Lock()
	st.probes[id] = gofileAltProbe{link: result, expires: now.Add(gofileAltCDNProbeTTL)}
	for k, v := range st.probes {
		if !v.expires.After(now) {
			delete(st.probes, k)
		}
	}
	gofileStateMu.Unlock()
	return result
}

func resolveGofileLinks(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.HasPrefix(u.Path, "/d/") {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "folder link requires browser", BrowserURL: rawURL}
	}
	contentID := strings.Trim(strings.TrimPrefix(u.Path, "/d/"), "/")
	if i := strings.IndexByte(contentID, '/'); i >= 0 {
		contentID = contentID[:i]
	}
	if contentID == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "missing content id", BrowserURL: rawURL}
	}
	password := strings.TrimSpace(u.Query().Get("password"))
	client = hosterHTTPClient(client)
	base := strings.TrimRight(gofileAPIBase, "/")

	officialErr := func(reason string, status int) error {
		return &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: status}
	}

	tryOfficial := func() ([]ResolvedLink, bool, error) {
		token, status, aerr := gofileAuthorize(ctx, client, base, false)
		if aerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			return nil, false, officialErr(aerr.Error(), status)
		}

		files, cerr := collectGofileFiles(ctx, client, base, contentID, token, password, map[string]bool{})
		if cerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			var gerr *gofileAPIError
			if errors.As(cerr, &gerr) {
				if gerr.password {
					return nil, true, officialErr(gerr.reason, gerr.status)
				}
				if gofileConfiguredToken() == "" && isGofileTokenAuthError(gerr.status, gerr.apiStatus, gerr.reason) {
					if newTok, nstatus, nerr := gofileAuthorize(ctx, client, base, true); nerr == nil {
						token = newTok
						files, cerr = collectGofileFiles(ctx, client, base, contentID, token, password, map[string]bool{})
					} else {
						if ctx.Err() != nil {
							return nil, false, ctx.Err()
						}
						return nil, false, officialErr(nerr.Error(), nstatus)
					}
				}
			}
		}
		if cerr != nil {
			if ctx.Err() != nil {
				return nil, false, ctx.Err()
			}
			var gerr *gofileAPIError
			if errors.As(cerr, &gerr) {
				return nil, gerr.password, officialErr(gerr.reason, gerr.status)
			}
			return nil, false, officialErr(cerr.Error(), 0)
		}
		if len(files) == 0 {
			return nil, false, officialErr("no downloadable file in folder (open in browser)", 0)
		}

		headers := map[string]string{
			"Cookie":     "accountToken=" + token,
			"User-Agent": gofileUserAgent(),
		}

		// Select multi-part archive set if present, else best single file.
		var chosen []gofileChild
		if parts := selectMultiPartGroup(files); len(parts) > 1 {
			chosen = parts
		} else {
			bestIdx := 0
			bestArchive := IsArchive(files[0].name)
			for i := 1; i < len(files); i++ {
				isArch := IsArchive(files[i].name)
				better := (isArch && !bestArchive) ||
					(isArch == bestArchive && files[i].size > files[bestIdx].size) ||
					(isArch == bestArchive && files[i].size == files[bestIdx].size && files[i].name < files[bestIdx].name)
				if better {
					bestIdx = i
					bestArchive = isArch
				}
			}
			chosen = []gofileChild{files[bestIdx]}
		}

		// Validate direct link with HEAD + accountToken cookie in production
		// or when explicitly targeting the mock server host.
		baseParsed, _ := url.Parse(base)
		linkParsed, _ := url.Parse(chosen[0].link)
		shouldCheck := gofileCheckHEAD || base == "https://api.gofile.io" || (baseParsed != nil && linkParsed != nil && linkParsed.Host == baseParsed.Host)
		if shouldCheck {
			if verr := checkGofileDownloadURL(ctx, client, chosen[0].link, token); verr != nil {
				if ctx.Err() != nil {
					return nil, false, ctx.Err()
				}
				return nil, false, officialErr(verr.Error(), 0)
			}
		}

		out := make([]ResolvedLink, 0, len(chosen))
		for _, ch := range chosen {
			out = append(out, ResolvedLink{URL: ch.link, Name: ch.name, Headers: headers})
		}
		return out, false, nil
	}

	links, noFallback, err := tryOfficial()
	if err == nil {
		return links, nil
	}
	if ctx.Err() != nil || noFallback {
		return nil, err
	}
	if alt := probeGofileAltCDN(ctx, client, base, contentID); alt != "" {
		return []ResolvedLink{{URL: alt, Headers: map[string]string{"User-Agent": gofileUserAgent()}}}, nil
	}
	return nil, err
}

// ---- PixelDrain ----------------------------------------------------------

func resolvePixelDrainLinks(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	apiBase := strings.TrimRight(pixeldrainAPIBase, "/")
	if apiBase == "https://pixeldrain.com/api" && u.Scheme != "" && u.Host != "" {
		apiBase = u.Scheme + "://" + u.Host + "/api"
	}
	client = hosterHTTPClient(client)

	switch {
	case strings.HasPrefix(u.Path, "/u/"):
		id := strings.Trim(strings.TrimPrefix(u.Path, "/u/"), "/")
		if i := strings.IndexByte(id, '/'); i >= 0 {
			id = id[:i]
		}
		if id == "" {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "missing file id", BrowserURL: rawURL}
		}
		infoURL := apiBase + "/file/" + url.PathEscape(id) + "/info"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, infoURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", BrowserUserAgent())
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "API unreachable: " + err.Error(), BrowserURL: rawURL}
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file not found", BrowserURL: rawURL, StatusCode: resp.StatusCode}
		}
		var info struct {
			Success      *bool  `json:"success"`
			Name         string `json:"name"`
			CanDownload  *bool  `json:"can_download"`
			Availability string `json:"availability"`
			Message      string `json:"message"`
		}
		_ = json.Unmarshal(body, &info)
		if resp.StatusCode >= 400 || (info.Success != nil && !*info.Success) ||
			strings.TrimSpace(info.Availability) != "" ||
			(info.CanDownload != nil && !*info.CanDownload) {
			reason := "file unavailable"
			if a := strings.TrimSpace(info.Availability); a != "" {
				reason = "file unavailable (" + a + ")"
			} else if msg := strings.TrimSpace(info.Message); msg != "" {
				reason = msg
			} else if resp.StatusCode >= 400 {
				reason = fmt.Sprintf("HTTP %d from API", resp.StatusCode)
			}
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: resp.StatusCode}
		}
		name := ""
		if strings.TrimSpace(info.Name) != "" {
			name = filepath.Base(info.Name)
		}
		return []ResolvedLink{{
			URL:  apiBase + "/file/" + url.PathEscape(id) + "?download",
			Name: name,
		}}, nil

	case strings.HasPrefix(u.Path, "/l/"):
		listID := strings.Trim(strings.TrimPrefix(u.Path, "/l/"), "/")
		if i := strings.IndexByte(listID, '/'); i >= 0 {
			listID = listID[:i]
		}
		if listID == "" {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "missing list id", BrowserURL: rawURL}
		}
		listURL := apiBase + "/list/" + url.PathEscape(listID)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", BrowserUserAgent())
		req.Header.Set("Accept", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "API unreachable: " + err.Error(), BrowserURL: rawURL}
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "list not found", BrowserURL: rawURL, StatusCode: resp.StatusCode}
		}
		var list struct {
			Success *bool `json:"success"`
			Files   []struct {
				ID           string `json:"id"`
				Name         string `json:"name"`
				Size         int64  `json:"size"`
				CanDownload  *bool  `json:"can_download"`
				Availability string `json:"availability"`
			} `json:"files"`
		}
		if err := json.Unmarshal(body, &list); err != nil || resp.StatusCode >= 400 || (list.Success != nil && !*list.Success) {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: fmt.Sprintf("HTTP %d from list API", resp.StatusCode), BrowserURL: rawURL, StatusCode: resp.StatusCode}
		}
		var files []gofileChild
		for _, f := range list.Files {
			if strings.TrimSpace(f.ID) == "" {
				continue
			}
			if f.CanDownload != nil && !*f.CanDownload {
				continue
			}
			if strings.TrimSpace(f.Availability) != "" {
				continue
			}
			name := ""
			if strings.TrimSpace(f.Name) != "" {
				name = filepath.Base(f.Name)
			}
			files = append(files, gofileChild{
				name: name,
				link: apiBase + "/file/" + url.PathEscape(f.ID) + "?download",
				size: f.Size,
			})
		}
		if len(files) == 0 {
			return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "no downloadable files in list", BrowserURL: rawURL}
		}
		var chosen []gofileChild
		if parts := selectMultiPartGroup(files); len(parts) > 1 {
			chosen = parts
		} else {
			sort.SliceStable(files, func(i, j int) bool {
				return naturalLess(strings.ToLower(files[i].name), strings.ToLower(files[j].name))
			})
			chosen = files
		}
		out := make([]ResolvedLink, 0, len(chosen))
		for _, f := range chosen {
			out = append(out, ResolvedLink{URL: f.link, Name: f.name})
		}
		return out, nil

	case strings.HasPrefix(u.Path, "/api/file/"):
		q := u.Query()
		if !q.Has("download") {
			q.Set("download", "")
			// Match Hydra's canonical `?download` without trailing `=`.
			if u.RawQuery == "" {
				u.RawQuery = "download"
			} else {
				u.RawQuery += "&download"
			}
		}
		return []ResolvedLink{{URL: u.String()}}, nil

	default:
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     "unsupported pixeldrain link — open in browser",
			BrowserURL: rawURL,
		}
	}
}

// ---- MediaFire -----------------------------------------------------------

var (
	mediafirePreDownloadRe = regexp.MustCompile(`['"]((?:https?:)?(?://)?(?:www\.)?mediafire\.com/(?:file|view|download)/[^'"?]+\?dkey=[^'"]+)['"]`)
	mediafireDynamicCDNRe  = regexp.MustCompile(`['"](https?://download\d+\.mediafire\.com/[^'"]+)['"]`)
)

func processMediafireURL(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "http://") {
		s = "https://" + strings.TrimPrefix(s, "http://")
	}
	allAlnum := s != ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			allAlnum = false
			break
		}
	}
	if allAlnum {
		return "https://mediafire.com/?" + s
	}
	if !strings.HasPrefix(s, "http://") && !strings.HasPrefix(s, "https://") {
		if strings.HasPrefix(s, "//") {
			return "https:" + s
		}
		return "https://" + s
	}
	return s
}

func extractMediafireDirectURL(body string) string {
	if m := mediafirePreDownloadRe.FindStringSubmatch(body); m != nil {
		link := html.UnescapeString(m[1])
		if strings.HasPrefix(link, "//") {
			return "https:" + link
		}
		if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
			return "https://" + strings.TrimPrefix(link, "//")
		}
		return link
	}
	if m := mediafireDynamicCDNRe.FindStringSubmatch(body); m != nil {
		return html.UnescapeString(m[1])
	}
	return ""
}

func resolveMediafire(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	client = hosterHTTPClient(client)
	target := processMediafireURL(rawURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	req.Header.Set("User-Agent", BrowserUserAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     fmt.Sprintf("HTTP %d from MediaFire (open in browser)", resp.StatusCode),
			BrowserURL: rawURL, StatusCode: resp.StatusCode,
		}
	}
	direct := extractMediafireDirectURL(string(body))
	if direct == "" {
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason: "no valid download link found (open in browser)", BrowserURL: rawURL,
		}
	}
	name := ""
	if du, perr := url.Parse(direct); perr == nil {
		if base := filepath.Base(du.Path); base != "" && base != "/" && base != "." {
			if unesc, uerr := url.PathUnescape(base); uerr == nil {
				name = filepath.Base(unesc)
			} else {
				name = base
			}
		}
	}
	return []ResolvedLink{{
		URL:     direct,
		Name:    name,
		Headers: map[string]string{"User-Agent": BrowserUserAgent()},
	}}, nil
}

// ---- FuckingFast ---------------------------------------------------------

var (
	ffLegacyRe = regexp.MustCompile(`window\.open\("(https://fuckingfast\.co/dl/[^"]+)"\)`)
	ffHxPostRe = regexp.MustCompile(`(?i)hx-post=["'](/f/[^"']+/go)["']`)
)

func isFuckingFastHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "fuckingfast.co" || strings.HasSuffix(h, ".fuckingfast.co") ||
		h == "fuckingfast.net" || strings.HasSuffix(h, ".fuckingfast.net")
}

func isCloudflareChallenge(resp *http.Response, body string) bool {
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusServiceUnavailable {
		lower := strings.ToLower(body)
		if strings.Contains(lower, "just a moment") ||
			strings.Contains(lower, "cf-browser-verification") ||
			strings.Contains(lower, "attention required") ||
			strings.Contains(lower, "cloudflare") ||
			resp.Header.Get("Cf-Mitigated") != "" {
			return true
		}
	}
	return false
}

func resolveFuckingFast(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	pageURL := strings.SplitN(rawURL, "#", 2)[0]
	u, err := url.Parse(pageURL)
	if err != nil || u.Host == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	jar, _ := cookiejar.New(nil)
	hc := hosterHTTPClient(client)
	pageClient := &http.Client{
		Transport: hc.Transport,
		Timeout:   hc.Timeout,
		Jar:       jar,
	}
	if hc.Jar != nil {
		pageClient.Jar = hc.Jar
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	req.Header.Set("User-Agent", BrowserUserAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	resp, err := pageClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	body := string(bodyBytes)

	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file not found", BrowserURL: rawURL, StatusCode: resp.StatusCode}
	case http.StatusTooManyRequests:
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "rate limit exceeded", BrowserURL: rawURL, StatusCode: resp.StatusCode}
	case http.StatusForbidden:
		reason := "access denied (open in browser)"
		if isCloudflareChallenge(resp, body) {
			reason = "Cloudflare challenge requires browser"
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode >= 400 {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: fmt.Sprintf("HTTP %d", resp.StatusCode), BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}
	if strings.Contains(body, "File Not Found Or Deleted") {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file not found or deleted", BrowserURL: rawURL}
	}
	if strings.Contains(strings.ToLower(body), "rate limit") {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "rate limit exceeded", BrowserURL: rawURL}
	}

	// Legacy window.open("https://fuckingfast.co/dl/...") direct link.
	if match := ffLegacyRe.FindStringSubmatch(body); match != nil {
		return []ResolvedLink{{
			URL:     match[1],
			Headers: map[string]string{"User-Agent": BrowserUserAgent()},
		}}, nil
	}

	// Modern HTMX flow: POST /f/{id}/go with HX-Request + HX-Current-URL.
	goPath := ""
	if match := ffHxPostRe.FindStringSubmatch(body); match != nil {
		goPath = match[1]
	} else {
		segs := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(segs) > 0 && segs[0] != "" {
			goPath = "/f/" + url.PathEscape(segs[0]) + "/go"
		}
	}
	if goPath == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "could not extract download link (open in browser)", BrowserURL: rawURL}
	}
	postURL := u.Scheme + "://" + u.Host + goPath
	postClient := noRedirectClient(pageClient, pageClient.Jar)
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	postReq.Header.Set("User-Agent", BrowserUserAgent())
	postReq.Header.Set("HX-Request", "true")
	postReq.Header.Set("HX-Current-URL", pageURL)
	postReq.Header.Set("Referer", pageURL)
	postResp, err := postClient.Do(postReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	postBody, _ := io.ReadAll(io.LimitReader(postResp.Body, 512<<10))
	postResp.Body.Close()

	if postResp.StatusCode == http.StatusTooManyRequests {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "rate limit exceeded", BrowserURL: rawURL, StatusCode: postResp.StatusCode}
	}
	if postResp.StatusCode == http.StatusForbidden {
		reason := "access denied (open in browser)"
		if isCloudflareChallenge(postResp, string(postBody)) {
			reason = "Cloudflare challenge requires browser"
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: postResp.StatusCode}
	}

	hxRedirect := strings.TrimSpace(postResp.Header.Get("HX-Redirect"))
	if hxRedirect == "" {
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     fmt.Sprintf("could not extract download link (HTTP %d)", postResp.StatusCode),
			BrowserURL: rawURL, StatusCode: postResp.StatusCode,
		}
	}
	resolved, err := u.Parse(hxRedirect)
	if err != nil || resolved.Host == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid HX-Redirect target", BrowserURL: rawURL}
	}
	if !isFuckingFastHost(resolved.String()) && !strings.EqualFold(resolved.Host, u.Host) {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "unexpected redirect host: " + resolved.Host, BrowserURL: rawURL}
	}
	return []ResolvedLink{{
		URL:     resolved.String(),
		Headers: map[string]string{"User-Agent": BrowserUserAgent()},
	}}, nil
}

// ---- Rootz ---------------------------------------------------------------

func extractRootzPageToken(htmlBody string) (string, bool) {
	rest := htmlBody
	for {
		idx := strings.Index(rest, "pageToken")
		if idx < 0 {
			return "", false
		}
		after := rest[idx+len("pageToken"):]
		after = strings.TrimPrefix(after, `\`)
		if !strings.HasPrefix(after, `"`) {
			rest = rest[idx+1:]
			continue
		}
		after = strings.TrimLeft(after[1:], " \t\r\n")
		if !strings.HasPrefix(after, ":") {
			rest = rest[idx+1:]
			continue
		}
		after = strings.TrimLeft(after[1:], " \t\r\n")
		after = strings.TrimPrefix(after, `\`)
		if !strings.HasPrefix(after, `"`) {
			rest = rest[idx+1:]
			continue
		}
		after = after[1:]
		end := strings.IndexAny(after, `"\`)
		if end < 0 {
			end = len(after)
		}
		token := strings.TrimSpace(after[:end])
		if token != "" {
			return token, true
		}
		rest = rest[idx+1:]
	}
}

func resolveRootz(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 2 || segs[0] != "d" || segs[1] == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid rootz URL format", BrowserURL: rawURL}
	}
	shortID := segs[1]
	base := strings.TrimRight(rootzBaseURL, "/")
	pageURL := base + "/d/" + url.PathEscape(shortID)
	apiURL := base + "/api/files/download-by-short?shortId=" + url.QueryEscape(shortID)
	client = hosterHTTPClient(client)

	pageReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	pageReq.Header.Set("User-Agent", BrowserUserAgent())
	pageReq.Header.Set("Accept", "text/html")
	pageResp, err := client.Do(pageReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	pageBody, _ := io.ReadAll(io.LimitReader(pageResp.Body, 4<<20))
	pageResp.Body.Close()
	if pageResp.StatusCode >= 400 {
		reason := fmt.Sprintf("HTTP %d", pageResp.StatusCode)
		if pageResp.StatusCode == http.StatusNotFound {
			reason = "file not found"
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: pageResp.StatusCode}
	}
	pageToken, ok := extractRootzPageToken(string(pageBody))
	if !ok {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "page token not found", BrowserURL: rawURL}
	}

	apiReq, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	apiReq.Header.Set("User-Agent", BrowserUserAgent())
	apiReq.Header.Set("Accept", "application/json")
	apiReq.Header.Set("Referer", pageURL)
	apiReq.Header.Set("X-Page-Token", pageToken)
	apiResp, err := client.Do(apiReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	apiBody, _ := io.ReadAll(io.LimitReader(apiResp.Body, 1<<20))
	apiResp.Body.Close()

	var payload struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
		Data    struct {
			FileID            string `json:"fileId"`
			FileName          string `json:"fileName"`
			Name              string `json:"name"`
			Status            string `json:"status"`
			DownloadAllowed   *bool  `json:"downloadAllowed"`
			PasswordProtected *bool  `json:"passwordProtected"`
		} `json:"data"`
	}
	_ = json.Unmarshal(apiBody, &payload)
	if apiResp.StatusCode >= 400 {
		reason := strings.TrimSpace(payload.Error)
		if reason == "" {
			if apiResp.StatusCode == http.StatusNotFound {
				reason = "file not found"
			} else {
				reason = fmt.Sprintf("HTTP %d", apiResp.StatusCode)
			}
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL, StatusCode: apiResp.StatusCode}
	}
	if !payload.Success || strings.TrimSpace(payload.Data.FileID) == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "failed to get download URL from Rootz API", BrowserURL: rawURL}
	}
	if st := strings.TrimSpace(payload.Data.Status); st != "" && st != "active" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file is " + st, BrowserURL: rawURL}
	}
	if payload.Data.DownloadAllowed != nil && !*payload.Data.DownloadAllowed {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "download is not allowed", BrowserURL: rawURL}
	}
	if payload.Data.PasswordProtected != nil && *payload.Data.PasswordProtected {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file is password protected", BrowserURL: rawURL}
	}
	name := strings.TrimSpace(payload.Data.FileName)
	if name == "" {
		name = strings.TrimSpace(payload.Data.Name)
	}
	if name != "" {
		name = filepath.Base(name)
	}
	return []ResolvedLink{{
		URL:     base + "/api/files/proxy-download/" + url.PathEscape(payload.Data.FileID),
		Name:    name,
		Headers: map[string]string{"User-Agent": BrowserUserAgent()},
	}}, nil
}

// ---- FileKeeper ----------------------------------------------------------

func readDataAttr(htmlBody, name string) (string, bool) {
	for _, quote := range []byte{'"', '\''} {
		needle := fmt.Sprintf("data-%s=%c", name, quote)
		if idx := strings.Index(htmlBody, needle); idx >= 0 {
			rest := htmlBody[idx+len(needle):]
			if end := strings.IndexByte(rest, quote); end >= 0 {
				return html.UnescapeString(rest[:end]), true
			}
		}
	}
	return "", false
}

func originOfURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func resolveFileKeeper(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	expectedOrigin := strings.ToLower(strings.TrimRight(filekeeperOrigin, "/"))
	startURL := rawURL
	if expectedOrigin != "https://filekeeper.net" {
		if origU, err := url.Parse(rawURL); err == nil {
			if baseU, berr := url.Parse(expectedOrigin); berr == nil {
				origU.Scheme = baseU.Scheme
				origU.Host = baseU.Host
				startURL = origU.String()
			}
		}
	}
	if originOfURL(startURL) != expectedOrigin {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid FileKeeper URL", BrowserURL: rawURL}
	}

	fkClient := noRedirectClient(client, nil)
	cookies := map[string]string{}

	type fkPage struct {
		status   int
		body     string
		url      string
		leftSite bool
	}
	doReq := func(curURL, referer, formBody string) (fkPage, error) {
		method := http.MethodGet
		var bodyReader io.Reader
		if formBody != "" {
			method = http.MethodPost
			bodyReader = strings.NewReader(formBody)
		}
		for hop := 0; hop <= filekeeperMaxHops; hop++ {
			req, err := http.NewRequestWithContext(ctx, method, curURL, bodyReader)
			if err != nil {
				return fkPage{}, err
			}
			req.Header.Set("User-Agent", BrowserUserAgent())
			if method == http.MethodPost {
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				if referer != "" {
					req.Header.Set("Referer", referer)
				}
			}
			if len(cookies) > 0 {
				var parts []string
				keys := make([]string, 0, len(cookies))
				for k := range cookies {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					parts = append(parts, k+"="+cookies[k])
				}
				req.Header.Set("Cookie", strings.Join(parts, "; "))
			}
			resp, err := fkClient.Do(req)
			if err != nil {
				return fkPage{}, err
			}
			for _, sc := range resp.Cookies() {
				if sc.Name != "" {
					cookies[sc.Name] = sc.Value
				}
			}
			loc := strings.TrimSpace(resp.Header.Get("Location"))
			if loc == "" {
				b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
				resp.Body.Close()
				return fkPage{status: resp.StatusCode, body: string(b), url: curURL}, nil
			}
			resp.Body.Close()
			baseU, err := url.Parse(curURL)
			if err != nil {
				return fkPage{}, err
			}
			nextU, err := baseU.Parse(loc)
			if err != nil {
				return fkPage{}, err
			}
			curURL = nextU.String()
			if originOfURL(curURL) != expectedOrigin {
				return fkPage{status: resp.StatusCode, url: curURL, leftSite: true}, nil
			}
			// After same-origin redirect, follow with GET.
			method = http.MethodGet
			bodyReader = nil
		}
		return fkPage{}, errors.New("FileKeeper redirected too many times")
	}

	page, err := doReq(startURL, "", "")
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	if page.status == http.StatusNotFound {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file not found or deleted", BrowserURL: rawURL, StatusCode: page.status}
	}
	if page.status < 200 || page.status >= 300 || page.leftSite {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: fmt.Sprintf("HTTP %d", page.status), BrowserURL: rawURL, StatusCode: page.status}
	}
	code, ok := readDataAttr(page.body, "code")
	if !ok || strings.TrimSpace(code) == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "could not find download form", BrowserURL: rawURL}
	}
	if v, _ := readDataAttr(page.body, "has-password"); strings.EqualFold(v, "true") {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file is password protected", BrowserURL: rawURL}
	}
	if v, _ := readDataAttr(page.body, "has-captcha"); strings.EqualFold(v, "true") {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "requires captcha (open in browser)", BrowserURL: rawURL}
	}
	if rawWait, ok := readDataAttr(page.body, "countdown"); ok {
		if secs, perr := strconv.ParseFloat(strings.TrimSpace(rawWait), 64); perr == nil && !math.IsNaN(secs) && !math.IsInf(secs, 0) && secs > 0 {
			wait := time.Duration(secs * float64(time.Second))
			if wait > filekeeperMaxCountdown {
				wait = filekeeperMaxCountdown
			}
			if err := sleepWithContext(ctx, wait); err != nil {
				return nil, err
			}
		}
	}

	randVal, _ := readDataAttr(page.body, "rand")
	refVal, _ := readDataAttr(page.body, "referer")
	methodVal, _ := readDataAttr(page.body, "method")
	if strings.TrimSpace(methodVal) == "" {
		methodVal = "Free download"
	}
	form := url.Values{}
	form.Set("op", "download2")
	form.Set("id", code)
	form.Set("rand", randVal)
	form.Set("referer", refVal)
	form.Set("method_free", methodVal)
	form.Set("down_direct", "1")

	res, err := doReq(page.url, page.url, form.Encode())
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	if !res.leftSite {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "FileKeeper did not return a download link", BrowserURL: rawURL, StatusCode: res.status}
	}
	return []ResolvedLink{{
		URL:     res.url,
		Headers: map[string]string{"User-Agent": BrowserUserAgent()},
	}}, nil
}

// ---- Archive.org ---------------------------------------------------------

func normalizeArchiveOrgURL(u *url.URL) (string, bool) {
	if u == nil {
		return "", false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	p := u.Path
	var rest string
	switch {
	case host == "archive.org" && strings.HasPrefix(p, "/download/"):
		rest = strings.TrimPrefix(p, "/download/")
	case strings.HasSuffix(host, ".archive.org") && strings.HasPrefix(p, "/items/"):
		rest = strings.TrimPrefix(p, "/items/")
	default:
		return "", false
	}
	if strings.HasSuffix(rest, "/") {
		return "", false
	}
	rawSegs := strings.Split(strings.TrimPrefix(rest, "/"), "/")
	if len(rawSegs) < 2 {
		return "", false
	}
	encoded := make([]string, 0, len(rawSegs))
	for _, seg := range rawSegs {
		if seg == "" || seg == "." || seg == ".." {
			return "", false
		}
		unesc, err := url.PathUnescape(seg)
		if err != nil || unesc == "" || unesc == "." || unesc == ".." || strings.ContainsAny(unesc, "/\\") {
			return "", false
		}
		encoded = append(encoded, url.PathEscape(unesc))
	}
	lastSeg := encoded[len(encoded)-1]
	if path.Ext(lastSeg) == "" {
		return "", false
	}
	return "https://archive.org/download/" + strings.Join(encoded, "/"), true
}

func resolveArchiveOrg(rawURL string, m Mirror) ([]ResolvedLink, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	normalized, ok := normalizeArchiveOrgURL(u)
	if !ok {
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     "item page — open in browser to pick a file",
			BrowserURL: rawURL,
		}
	}
	name := ""
	if nu, perr := url.Parse(normalized); perr == nil {
		if unesc, uerr := url.PathUnescape(path.Base(nu.Path)); uerr == nil {
			name = filepath.Base(unesc)
		}
	}
	return []ResolvedLink{{URL: normalized, Name: name}}, nil
}

// ---- BuzzHeavier ---------------------------------------------------------

func resolveBuzzheavier(ctx context.Context, client *http.Client, rawURL string, m Mirror) ([]ResolvedLink, error) {
	pageURL := strings.SplitN(rawURL, "#", 2)[0]
	jar, _ := cookiejar.New(nil)
	hc := hosterHTTPClient(client)
	pageClient := &http.Client{
		Transport: hc.Transport,
		Timeout:   hc.Timeout,
		Jar:       jar,
	}
	if hc.Jar != nil {
		pageClient.Jar = hc.Jar
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	req.Header.Set("User-Agent", BrowserUserAgent())
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	resp, err := pageClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512<<10))
	resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "file not found", BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode == http.StatusForbidden {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "access denied (open in browser)", BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "rate limit exceeded", BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}
	if resp.StatusCode >= 400 {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: fmt.Sprintf("HTTP %d", resp.StatusCode), BrowserURL: rawURL, StatusCode: resp.StatusCode}
	}

	canonURL := pageURL
	if resp.Request != nil && resp.Request.URL != nil {
		canonURL = resp.Request.URL.String()
	}
	cu, err := url.Parse(canonURL)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	dlU := *cu
	dlU.RawQuery = ""
	dlU.Fragment = ""
	dlU.Path = strings.TrimRight(dlU.Path, "/") + "/download"

	dlClient := noRedirectClient(pageClient, pageClient.Jar)
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, dlU.String(), nil)
	if err != nil {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	dlReq.Header.Set("User-Agent", BrowserUserAgent())
	dlReq.Header.Set("HX-Request", "true")
	dlReq.Header.Set("HX-Current-URL", canonURL)
	dlReq.Header.Set("Referer", canonURL)
	dlResp, err := dlClient.Do(dlReq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: err.Error(), BrowserURL: rawURL}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(dlResp.Body, 256<<10))
	dlResp.Body.Close()

	hxRedirect := strings.TrimSpace(dlResp.Header.Get("HX-Redirect"))
	if hxRedirect == "" {
		return nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     fmt.Sprintf("could not extract download link (HTTP %d)", dlResp.StatusCode),
			BrowserURL: rawURL, StatusCode: dlResp.StatusCode,
		}
	}
	resolved, err := dlU.Parse(hxRedirect)
	if err != nil || (resolved.Scheme != "http" && resolved.Scheme != "https") || resolved.Host == "" {
		return nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid HX-Redirect target", BrowserURL: rawURL}
	}
	return []ResolvedLink{{
		URL:     resolved.String(),
		Headers: map[string]string{"User-Agent": BrowserUserAgent()},
	}}, nil
}

// ---- Multi-part archive grouping ----------------------------------------

type gofileChild struct {
	name string
	link string
	size int64
}

var (
	partRarRe = regexp.MustCompile(`(?i)^(.+?)\.part(\d+)\.(rar|7z|zip|exe)$`)
	numVolRe  = regexp.MustCompile(`(?i)^(.+?)\.(\d{3,})$`)
	rarSeqRe  = regexp.MustCompile(`(?i)^(.+?)\.(rar|r\d{2,})$`)
	zipSeqRe  = regexp.MustCompile(`(?i)^(.+?)\.(zip|z\d{2,})$`)
)

// archivePartKey classifies a filename belonging to a multi-part archive set,
// returning its normalized set key, sort order (head volume smallest), and ok.
func archivePartKey(name string) (key string, order int, ok bool) {
	base := strings.ToLower(filepath.Base(name))
	if m := partRarRe.FindStringSubmatch(base); m != nil {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return "", 0, false
		}
		return m[1] + ".part." + m[3], n, true
	}
	if m := numVolRe.FindStringSubmatch(base); m != nil {
		n, err := strconv.Atoi(m[2])
		if err != nil {
			return "", 0, false
		}
		return m[1] + ".num", n, true
	}
	if m := rarSeqRe.FindStringSubmatch(base); m != nil {
		if m[2] == "rar" {
			return m[1] + ".rarseq", -1, true
		}
		n, err := strconv.Atoi(m[2][1:])
		if err != nil {
			return "", 0, false
		}
		return m[1] + ".rarseq", n, true
	}
	if m := zipSeqRe.FindStringSubmatch(base); m != nil {
		if m[2] == "zip" {
			return m[1] + ".zipseq", -1, true
		}
		n, err := strconv.Atoi(m[2][1:])
		if err != nil {
			return "", 0, false
		}
		return m[1] + ".zipseq", n, true
	}
	return "", 0, false
}

func selectMultiPartGroup(files []gofileChild) []gofileChild {
	type item struct {
		child gofileChild
		order int
	}
	groups := map[string][]item{}
	for _, f := range files {
		key, order, ok := archivePartKey(f.name)
		if !ok {
			continue
		}
		groups[key] = append(groups[key], item{child: f, order: order})
	}
	var bestKey string
	var bestSize int64
	var bestCount int
	for k, items := range groups {
		if len(items) < 2 {
			continue
		}
		var total int64
		for _, it := range items {
			total += it.child.size
		}
		if len(items) > bestCount || (len(items) == bestCount && total > bestSize) || (len(items) == bestCount && total == bestSize && k < bestKey) {
			bestKey = k
			bestSize = total
			bestCount = len(items)
		}
	}
	if bestCount < 2 {
		return nil
	}
	items := groups[bestKey]
	sort.Slice(items, func(i, j int) bool {
		if items[i].order != items[j].order {
			return items[i].order < items[j].order
		}
		return strings.ToLower(items[i].child.name) < strings.ToLower(items[j].child.name)
	})
	out := make([]gofileChild, len(items))
	for i, it := range items {
		out[i] = it.child
	}
	return out
}

func naturalLess(a, b string) bool {
	ia, ib := 0, 0
	for ia < len(a) && ib < len(b) {
		da := a[ia] >= '0' && a[ia] <= '9'
		db := b[ib] >= '0' && b[ib] <= '9'
		if da && db {
			ja := ia
			for ja < len(a) && a[ja] >= '0' && a[ja] <= '9' {
				ja++
			}
			jb := ib
			for jb < len(b) && b[jb] >= '0' && b[jb] <= '9' {
				jb++
			}
			na := strings.TrimLeft(a[ia:ja], "0")
			nb := strings.TrimLeft(b[ib:jb], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			ia, ib = ja, jb
			continue
		}
		if a[ia] != b[ib] {
			return a[ia] < b[ib]
		}
		ia++
		ib++
	}
	return len(a) < len(b)
}
