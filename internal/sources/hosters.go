package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
)

// Delivery modes for external download mirrors.
const (
	ModeTorrent = "torrent"
	ModeDirect  = "direct"
	ModeAPI     = "api"
	ModeBrowser = "browser"
)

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
	// Public API-resolvable hosters (no CAPTCHA or anti-bot bypass)
	{suffix: "pixeldrain.com", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "pixeldrain.dev", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "pixeldrain.net", host: "pixeldrain", label: "PixelDrain", mode: ModeAPI, auto: true},
	{suffix: "gofile.io", host: "gofile", label: "Gofile", mode: ModeAPI, auto: true},

	// Direct file hosters (still validated against HTML error pages)
	{suffix: "fileditchfiles.st", host: "fileditch", label: "FileDitch", mode: ModeDirect, auto: true},
	{suffix: "fileditch.com", host: "fileditch", label: "FileDitch", mode: ModeDirect, auto: true},

	// Known browser-only / gated / interstitial hosters
	{suffix: "megadb.net", host: "megadb", label: "MegaDB", mode: ModeBrowser, auto: false},
	{suffix: "bzzhr.to", host: "buzzheavier", label: "BuzzHeavier", mode: ModeBrowser, auto: false},
	{suffix: "buzzheavier.com", host: "buzzheavier", label: "BuzzHeavier", mode: ModeBrowser, auto: false},
	{suffix: "1fichier.com", host: "1fichier", label: "1fichier", mode: ModeBrowser, auto: false},
	{suffix: "datanodes.to", host: "datanodes", label: "DataNodes", mode: ModeBrowser, auto: false},
	{suffix: "vikingfile.com", host: "vikingfile", label: "VikingFile", mode: ModeBrowser, auto: false},
	{suffix: "mediafire.com", host: "mediafire", label: "MediaFire", mode: ModeBrowser, auto: false},
	{suffix: "fuckingfast.co", host: "fuckingfast", label: "FuckingFast", mode: ModeBrowser, auto: false},
	{suffix: "rootz.so", host: "rootz", label: "Rootz", mode: ModeBrowser, auto: false},
	{suffix: "rapidgator.net", host: "rapidgator", label: "Rapidgator", mode: ModeBrowser, auto: false},
	{suffix: "mega.nz", host: "mega", label: "MEGA", mode: ModeBrowser, auto: false},
	{suffix: "qiwi.gg", host: "qiwi", label: "Qiwi", mode: ModeBrowser, auto: false},
	{suffix: "send.cm", host: "sendcm", label: "Send.cm", mode: ModeBrowser, auto: false},
	{suffix: "send.now", host: "sendnow", label: "Send.now", mode: ModeBrowser, auto: false},
	{suffix: "workupload.com", host: "workupload", label: "Workupload", mode: ModeBrowser, auto: false},
	{suffix: "drive.google.com", host: "gdrive", label: "Google Drive", mode: ModeBrowser, auto: false},
	{suffix: "dropbox.com", host: "dropbox", label: "Dropbox", mode: ModeBrowser, auto: false},
	{suffix: "freegogpcgames.com", host: "freegog", label: "FreeGOG", mode: ModeBrowser, auto: false},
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
		if strings.HasPrefix(u.Path, "/download/") {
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
			// Special cases where a URL shape is a list/folder browser page.
			if rule.host == "pixeldrain" && !strings.HasPrefix(u.Path, "/u/") && !strings.HasPrefix(u.Path, "/api/file/") {
				m.Mode = ModeBrowser
				m.Auto = false
			}
			if rule.host == "gofile" && !strings.HasPrefix(u.Path, "/d/") {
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
	mode = strings.ToLower(strings.TrimSpace(mode))
	if mode == "" || mode == "all" {
		return true
	}
	s := SummarizeGame(g)
	switch mode {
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

// gofileAPIBase is overridable in tests.
var gofileAPIBase = "https://api.gofile.io"

// ResolveMirror converts supported public API hoster links (PixelDrain,
// Gofile) into direct download URLs without bypassing any CAPTCHA or
// anti-bot gate. Other URLs are returned unchanged.
func ResolveMirror(ctx context.Context, client *http.Client, rawURL string) (string, map[string]string, error) {
	m := ClassifyURI(rawURL)
	switch m.Host {
	case "pixeldrain":
		return resolvePixelDrain(rawURL, m)
	case "gofile":
		return resolveGofile(ctx, client, rawURL, m)
	case "archive":
		if m.Mode == ModeBrowser {
			return "", nil, &MirrorError{
				URI: rawURL, Host: m.Host, Label: m.Label,
				Reason:     "item page — open in browser to pick a file",
				BrowserURL: rawURL,
			}
		}
	}
	return rawURL, nil, nil
}

func resolvePixelDrain(rawURL string, m Mirror) (string, map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "invalid URL", BrowserURL: rawURL}
	}
	switch {
	case strings.HasPrefix(u.Path, "/u/"):
		id := strings.Trim(strings.TrimPrefix(u.Path, "/u/"), "/")
		if i := strings.IndexByte(id, '/'); i >= 0 {
			id = id[:i]
		}
		if id == "" {
			return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "missing file id", BrowserURL: rawURL}
		}
		return fmt.Sprintf("%s://%s/api/file/%s?download", u.Scheme, u.Host, id), nil, nil
	case strings.HasPrefix(u.Path, "/api/file/"):
		if !strings.Contains(u.RawQuery, "download") {
			if u.RawQuery == "" {
				u.RawQuery = "download"
			} else {
				u.RawQuery += "&download"
			}
		}
		return u.String(), nil, nil
	default:
		return "", nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     "album/list link — open in browser",
			BrowserURL: rawURL,
		}
	}
}

func resolveGofile(ctx context.Context, client *http.Client, rawURL string, m Mirror) (string, map[string]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || !strings.HasPrefix(u.Path, "/d/") {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "folder link requires browser", BrowserURL: rawURL}
	}
	contentID := strings.Trim(strings.TrimPrefix(u.Path, "/d/"), "/")
	if i := strings.IndexByte(contentID, '/'); i >= 0 {
		contentID = contentID[:i]
	}
	if contentID == "" {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "missing content id", BrowserURL: rawURL}
	}
	if client == nil {
		client = &http.Client{}
	}
	base := strings.TrimRight(gofileAPIBase, "/")

	// 1. Obtain a public guest token.
	acctReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/accounts", bytes.NewReader([]byte("{}")))
	if err != nil {
		return "", nil, err
	}
	acctReq.Header.Set("Content-Type", "application/json")
	acctResp, err := client.Do(acctReq)
	if err != nil {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "API unreachable: " + err.Error(), BrowserURL: rawURL}
	}
	acctBody, _ := io.ReadAll(io.LimitReader(acctResp.Body, 1<<20))
	acctResp.Body.Close()
	if acctResp.StatusCode != http.StatusOK {
		return "", nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     fmt.Sprintf("HTTP %d from API (open in browser)", acctResp.StatusCode),
			BrowserURL: rawURL, StatusCode: acctResp.StatusCode,
		}
	}
	var acct struct {
		Status string `json:"status"`
		Data   struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(acctBody, &acct); err != nil || acct.Status != "ok" || acct.Data.Token == "" {
		return "", nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason: "API did not issue a guest token (open in browser)", BrowserURL: rawURL,
		}
	}

	// 2. Fetch folder/file metadata using the public Bearer token.
	cReq, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/contents/"+url.PathEscape(contentID), nil)
	if err != nil {
		return "", nil, err
	}
	cReq.Header.Set("Authorization", "Bearer "+acct.Data.Token)
	cResp, err := client.Do(cReq)
	if err != nil {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "API unreachable: " + err.Error(), BrowserURL: rawURL}
	}
	cBody, _ := io.ReadAll(io.LimitReader(cResp.Body, 4<<20))
	cResp.Body.Close()
	if cResp.StatusCode != http.StatusOK {
		return "", nil, &MirrorError{
			URI: rawURL, Host: m.Host, Label: m.Label,
			Reason:     fmt.Sprintf("HTTP %d from API (open in browser)", cResp.StatusCode),
			BrowserURL: rawURL, StatusCode: cResp.StatusCode,
		}
	}

	var contents struct {
		Status string `json:"status"`
		Data   struct {
			Type     string `json:"type"`
			Name     string `json:"name"`
			Link     string `json:"link"`
			Size     int64  `json:"size"`
			Password bool   `json:"password"`
			Children map[string]struct {
				Type string `json:"type"`
				Name string `json:"name"`
				Link string `json:"link"`
				Size int64  `json:"size"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal(cBody, &contents); err != nil || contents.Status != "ok" {
		reason := "content unavailable (open in browser)"
		if contents.Status != "" && contents.Status != "ok" {
			reason = fmt.Sprintf("%s (open in browser)", contents.Status)
		}
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: reason, BrowserURL: rawURL}
	}
	if contents.Data.Password {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "password-protected (open in browser)", BrowserURL: rawURL}
	}
	headers := map[string]string{"Cookie": "accountToken=" + acct.Data.Token}
	if contents.Data.Link != "" && contents.Data.Type == "file" {
		return contents.Data.Link, headers, nil
	}

	// Pick the best file inside the folder (preferring archives, then largest).
	bestLink := ""
	bestSize := int64(-1)
	bestArchive := false
	for _, ch := range contents.Data.Children {
		if ch.Type != "file" || ch.Link == "" {
			continue
		}
		isArch := IsArchive(filepath.Base(ch.Name))
		better := false
		switch {
		case bestLink == "":
			better = true
		case isArch && !bestArchive:
			better = true
		case isArch == bestArchive && ch.Size > bestSize:
			better = true
		}
		if better {
			bestLink = ch.Link
			bestSize = ch.Size
			bestArchive = isArch
		}
	}
	if bestLink == "" {
		return "", nil, &MirrorError{URI: rawURL, Host: m.Host, Label: m.Label, Reason: "no downloadable file in folder (open in browser)", BrowserURL: rawURL}
	}
	return bestLink, headers, nil
}
