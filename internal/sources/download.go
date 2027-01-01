package sources

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"hikari/internal/archive"
	"hikari/internal/ryoget"
)

// Overridable download engine knobs (used by offline unit tests).
var (
	parallelThresholdBytes int64 = 16 << 20 // 16 MiB
	parallelMaxWorkers           = 4
	downloadStallTimeout         = 30 * time.Second
	preflightTimeout             = 15 * time.Second
	downloadRetryBaseDelay       = time.Second
	downloadMaxRetries           = 4
	downloadMaxRetryAfter        = 60 * time.Second
	minFreeDiskBytes       int64 = 1 << 30 // 1 GiB
	statfsAvailable              = defaultAvailableDiskBytes
)

func defaultAvailableDiskBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func checkFreeDiskSpace(dir string, needed int64) error {
	avail, err := statfsAvailable(dir)
	if err != nil {
		return nil // fail open if statfs isn't supported on this fs
	}
	req := minFreeDiskBytes
	if needed > req {
		req = needed
	}
	if req > 0 && avail < req {
		return fmt.Errorf("insufficient disk space in %s: %s free, need at least %s",
			dir, formatBytes(avail), formatBytes(req))
	}
	return nil
}

func formatBytes(n int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GiB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MiB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KiB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// rootDomain returns a rough eTLD+1 for preserving Cookie/Referer across
// same-domain subdomain redirects (e.g. gofile.io -> store5.gofile.io).
func rootDomain(host string) string {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if i := strings.IndexByte(h, ':'); i >= 0 {
		h = h[:i]
	}
	parts := strings.Split(h, ".")
	if len(parts) <= 2 {
		return h
	}
	// Preserve common two-label public suffixes.
	last2 := parts[len(parts)-2] + "." + parts[len(parts)-1]
	if len(parts) >= 3 && (last2 == "co.uk" || last2 == "org.uk" || last2 == "com.br" || last2 == "eu.cc") {
		return parts[len(parts)-3] + "." + last2
	}
	return last2
}

func sameRootDomain(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	ha, hb := strings.ToLower(a.Hostname()), strings.ToLower(b.Hostname())
	if ha == hb {
		return true
	}
	return rootDomain(ha) != "" && rootDomain(ha) == rootDomain(hb)
}

func downloadHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			ResponseHeaderTimeout: 30 * time.Second,
			MaxIdleConnsPerHost:   8,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			prev := via[len(via)-1]
			if sameRootDomain(prev.URL, req.URL) {
				if c := prev.Header.Get("Cookie"); c != "" && req.Header.Get("Cookie") == "" {
					req.Header.Set("Cookie", c)
				}
				if r := prev.Header.Get("Referer"); r != "" && req.Header.Get("Referer") == "" {
					req.Header.Set("Referer", r)
				}
			}
			if ua := prev.Header.Get("User-Agent"); ua != "" && req.Header.Get("User-Agent") == "" {
				req.Header.Set("User-Agent", ua)
			}
			return nil
		},
	}
}

func clientWithRedirectCookies(base *http.Client) *http.Client {
	if base == nil {
		return downloadHTTPClient()
	}
	if base.CheckRedirect != nil {
		return base
	}
	c := *base
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		prev := via[len(via)-1]
		if sameRootDomain(prev.URL, req.URL) {
			if ck := prev.Header.Get("Cookie"); ck != "" && req.Header.Get("Cookie") == "" {
				req.Header.Set("Cookie", ck)
			}
			if rf := prev.Header.Get("Referer"); rf != "" && req.Header.Get("Referer") == "" {
				req.Header.Set("Referer", rf)
			}
		}
		if ua := prev.Header.Get("User-Agent"); ua != "" && req.Header.Get("User-Agent") == "" {
			req.Header.Set("User-Agent", ua)
		}
		return nil
	}
	return &c
}

// Progress is one progress update while downloading or extracting a game.
type Progress struct {
	Phase      string  `json:"phase"` // download, extract, install
	Percent    float64 `json:"percent"`
	BytesDone  int64   `json:"bytes_done"`
	BytesTotal int64   `json:"bytes_total"`
	Speed      int64   `json:"speed,omitempty"` // bytes/sec
	ETA        int64   `json:"eta,omitempty"`   // seconds, -1 unknown
	Message    string  `json:"message,omitempty"`
}

type ProgressFunc func(Progress)

// Result is what a finished download produced.
type Result struct {
	Dir         string `json:"dir"`
	Executable  string `json:"executable"`
	Platform    string `json:"platform,omitempty"`
	Extracted   bool   `json:"extracted"`
	IsInstaller bool   `json:"is_installer,omitempty"`
}

// DownloadParams controls which mirror of a DownloadOption is attempted.
type DownloadParams struct {
	MirrorURI   string // explicit mirror URI chosen by the user
	MirrorIndex int    // 0-based index into BuildMirrors, or -1 when unset
	Strict      bool   // when true and a mirror is explicitly chosen, try only that mirror/group
}

// DownloadError summarizes one or more failed mirror attempts and surfaces a
// browser fallback URL when a hoster returned 403, HTML, or requires a browser.
type DownloadError struct {
	Message    string
	BrowserURL string
	Host       string
	MirrorURI  string
	Errors     []error
}

func (e *DownloadError) Error() string { return e.Message }

// Download fetches the chosen option's files into dir/<slug>/, extracts them
// when they are an archive, and returns the path of the game's executable.
func Download(ctx context.Context, downloadDir string, game Game, opt DownloadOption, onProgress ProgressFunc) (Result, error) {
	return DownloadWithOptions(ctx, downloadDir, game, opt, DownloadParams{MirrorIndex: -1}, onProgress)
}

// DownloadWithOptions fetches the chosen option (or a user-selected mirror /
// multi-part group) into dir/<slug>/, resolves supported hosters, rejects
// HTML interstitial pages, extracts archives, and returns the game executable
// (or repack installer when no game executable exists).
func DownloadWithOptions(ctx context.Context, downloadDir string, game Game, opt DownloadOption, params DownloadParams, onProgress ProgressFunc) (Result, error) {
	mirrors := BuildMirrors(opt.URIs, opt.URIGroups)
	if len(mirrors) == 0 {
		return Result{}, fmt.Errorf("download option %q has no valid uris", opt.Name)
	}
	slug := Slug(game.ID + "-" + game.Title)
	if slug == "" {
		slug = "download"
	}
	dest := filepath.Join(downloadDir, slug)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return Result{}, err
	}
	if err := checkFreeDiskSpace(dest, 0); err != nil {
		return Result{}, err
	}

	candidates, err := selectMirrorCandidates(mirrors, opt.Name, params)
	if err != nil {
		return Result{}, err
	}

	var files []string
	var unpackedDir string
	var errs []error
	client := downloadHTTPClient()
	attempts := groupMirrorAttempts(candidates)
	for _, attempt := range attempts {
		if len(attempt) == 1 && attempt[0].Mode == ModeTorrent {
			m := attempt[0]
			attemptDir, aerr := os.MkdirTemp(dest, ".attempt-*")
			if aerr != nil {
				errs = append(errs, &MirrorError{URI: m.URI, Host: m.Host, Label: m.Label, Reason: aerr.Error()})
				continue
			}
			_, derr := downloadMagnet(ctx, m.URI, attemptDir, onProgress)
			if derr != nil {
				_ = os.RemoveAll(attemptDir)
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				errs = append(errs, &MirrorError{URI: m.URI, Host: m.Host, Label: m.Label, Reason: derr.Error()})
				continue
			}
			selFiles, selDir := selectDownloadedPayload(attemptDir, game.Title)
			if len(selFiles) == 0 && selDir == "" {
				_ = os.RemoveAll(attemptDir)
				errs = append(errs, &MirrorError{URI: m.URI, Host: m.Host, Label: m.Label, Reason: "torrent finished but produced no usable files"})
				continue
			}
			if selDir != "" {
				gameDir := filepath.Join(dest, "game")
				if err := replaceDir(selDir, gameDir); err != nil {
					_ = os.RemoveAll(attemptDir)
					return Result{}, fmt.Errorf("replacing %s: %w", gameDir, err)
				}
				unpackedDir = gameDir
				break
			}
			files = selFiles
			// Keep attemptDir until extraction and executable detection complete.
			defer os.RemoveAll(attemptDir)
			break
		}

		var groupFiles []string
		var groupMetas []string
		groupFailed := false
		for _, m := range attempt {
			links, rerr := ResolveMirrorLinks(ctx, client, m.URI)
			if rerr != nil {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				var me *MirrorError
				if errors.As(rerr, &me) {
					errs = append(errs, me)
				} else {
					errs = append(errs, &MirrorError{URI: m.URI, Host: m.Host, Label: m.Label, Reason: rerr.Error(), BrowserURL: m.URI})
				}
				groupFailed = true
				break
			}
			for _, lnk := range links {
				f, derr := downloadHTTPNamed(ctx, client, lnk.URL, m.URI, lnk.Name, m, lnk.Headers, dest, onProgress)
				if derr != nil {
					if ctx.Err() != nil {
						return Result{}, ctx.Err()
					}
					errs = append(errs, derr)
					groupFailed = true
					break
				}
				if title, isHTML := htmlPageTitle(f); isHTML {
					_ = os.Remove(f)
					_ = os.Remove(partMetaPath(dest, lnk.Name, lnk.URL, m.URI))
					reason := "returned a web page instead of a game file (open in browser)"
					if title != "" {
						reason = fmt.Sprintf("web page (%s)", title)
					}
					errs = append(errs, &MirrorError{
						URI: m.URI, Host: m.Host, Label: m.Label,
						Reason: reason, BrowserURL: m.URI, IsHTML: true,
					})
					groupFailed = true
					break
				}
				groupFiles = append(groupFiles, f)
				groupMetas = append(groupMetas, partMetaPath(dest, lnk.Name, lnk.URL, m.URI))
			}
			if groupFailed {
				break
			}
		}
		if groupFailed {
			// Delete all previously downloaded parts of the failed group before
			// moving on to the next mirror.
			if len(attempt) > 1 || len(groupFiles) > 0 {
				for _, gf := range groupFiles {
					_ = os.Remove(gf)
				}
				for _, gm := range groupMetas {
					_ = os.Remove(gm)
				}
			}
			continue
		}
		if len(groupFiles) > 0 {
			files = sortArchiveParts(groupFiles)
			break
		}
	}
	if len(files) == 0 && unpackedDir == "" {
		msg := FormatMirrorErrors(errs)
		if msg == "" {
			msg = fmt.Sprintf("no download mirror succeeded for option %q", opt.Name)
		}
		dlErr := &DownloadError{
			Message:    msg,
			BrowserURL: PrimaryBrowserURL(errs),
			Errors:     errs,
		}
		if len(errs) == 1 {
			var me *MirrorError
			if errors.As(errs[0], &me) {
				dlErr.Host = me.Label
				dlErr.MirrorURI = me.URI
			}
		}
		return Result{}, dlErr
	}

	// Extract archives into a fresh staging directory inside dest and swap it
	// into dest/game on success. Keep downloaded archives until AFTER exe /
	// installer detection succeeds.
	gameDir := unpackedDir
	extracted := false
	var archivesToClean []string
	if gameDir == "" {
		files = sortArchiveParts(files)
		head := files[0]
		if IsArchive(head) || isArchiveMagic(head) {
			var totalArchSize int64
			for _, f := range files {
				if st, serr := os.Stat(f); serr == nil {
					totalArchSize += st.Size()
				}
			}
			if err := checkFreeDiskSpace(dest, totalArchSize); err != nil {
				return Result{}, err
			}
			stageDir, err := os.MkdirTemp(dest, ".extract-*")
			if err != nil {
				return Result{}, err
			}
			if onProgress != nil {
				onProgress(Progress{Phase: "extract", Message: filepath.Base(head)})
			}
			extractOpts := archive.ExtractOptions{
				Password: opt.FilePassword,
			}
			if onProgress != nil {
				extractOpts.OnProgress = func(pct float64) {
					onProgress(Progress{
						Phase:   "extract",
						Percent: pct,
						Message: filepath.Base(head),
					})
				}
			}
			if err := archive.ExtractWithOptions(ctx, head, stageDir, extractOpts); err != nil {
				_ = os.RemoveAll(stageDir)
				return Result{}, fmt.Errorf("extracting %s: %w", filepath.Base(head), err)
			}
			gameDir = filepath.Join(dest, "game")
			if err := replaceDir(stageDir, gameDir); err != nil {
				_ = os.RemoveAll(stageDir)
				return Result{}, fmt.Errorf("replacing %s: %w", gameDir, err)
			}
			archivesToClean = files
			extracted = true
		} else {
			gameDir = dest
		}
	}
	if gameDir == "" {
		gameDir = dest
	}

	exe, platform, isInstaller, err := findExecutableDetailed(gameDir, game.Title)
	if err != nil {
		return Result{}, err
	}
	// Reclaim archive disk space only after exe/installer detection succeeds.
	for _, f := range archivesToClean {
		_ = os.Remove(f)
	}
	if platform == "Linux" {
		_ = os.Chmod(exe, 0o755)
	}
	return Result{
		Dir:         dest,
		Executable:  exe,
		Platform:    platform,
		Extracted:   extracted,
		IsInstaller: isInstaller,
	}, nil
}

// groupMirrorAttempts groups mirrors sharing the same positive Group number so
// multi-part releases (uri_groups) are downloaded together as one attempt.
func groupMirrorAttempts(candidates []Mirror) [][]Mirror {
	var attempts [][]Mirror
	groupIdx := map[int]int{}
	for _, m := range candidates {
		if m.Group > 0 {
			if idx, ok := groupIdx[m.Group]; ok {
				attempts[idx] = append(attempts[idx], m)
				continue
			}
			groupIdx[m.Group] = len(attempts)
		}
		attempts = append(attempts, []Mirror{m})
	}
	return attempts
}

func sortArchiveParts(paths []string) []string {
	if len(paths) <= 1 {
		return paths
	}
	out := make([]string, len(paths))
	copy(out, paths)
	sort.SliceStable(out, func(i, j int) bool {
		ki, oi, oki := archivePartKey(out[i])
		kj, oj, okj := archivePartKey(out[j])
		if oki && okj && ki == kj && oi != oj {
			return oi < oj
		}
		if oki != okj {
			return oki
		}
		return strings.ToLower(filepath.Base(out[i])) < strings.ToLower(filepath.Base(out[j]))
	})
	return out
}

func selectDownloadedPayload(attemptDir, gameTitle string) (files []string, unpackedDir string) {
	_, exeErr := findExecutable(attemptDir, gameTitle)
	// Prefer a top-level (or single wrapper dir) archive/multi-part head over
	// arbitrary largestFile so multi-part torrents pick part 1 and pre-installed
	// games with internal/auxiliary archives aren't mis-extracted.
	if head, allParts, shallow := findArchiveHead(attemptDir, true); head != "" {
		if exeErr != nil {
			return allParts, ""
		}
		if len(allParts) > 1 {
			return allParts, ""
		}
		if shallow {
			totalBytes := dirTotalBytes(attemptDir)
			var archBytes int64
			for _, p := range allParts {
				if st, err := os.Stat(p); err == nil {
					archBytes += st.Size()
				}
			}
			if totalBytes > 0 && float64(archBytes) > 0.75*float64(totalBytes) {
				return allParts, ""
			}
		}
	}
	if exeErr == nil {
		return nil, attemptDir
	}
	if head, allParts, _ := findArchiveHead(attemptDir, false); head != "" {
		return allParts, ""
	}
	if best := largestFile(attemptDir); best != "" {
		return []string{best}, ""
	}
	return nil, ""
}

func dirTotalBytes(root string) int64 {
	var total int64
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if strings.HasSuffix(base, ".part") || strings.HasPrefix(base, ".") {
			return nil
		}
		total += info.Size()
		return nil
	})
	return total
}

var assetArchiveDirs = map[string]bool{
	"data": true, "assets": true, "asset": true, "mods": true, "mod": true,
	"content": true, "res": true, "resources": true, "sounds": true, "audio": true,
	"textures": true, "maps": true, "music": true, "base": true, "pak": true,
	"bonus": true, "soundtrack": true, "ost": true, "artbook": true, "extras": true,
	"dlc": true, "goodies": true, "manual": true, "patch": true, "update": true,
	"crack": true, "nodvd": true, "redist": true, "_commonredist": true,
}

func findArchiveHead(root string, topOnly bool) (head string, allParts []string, isRootLevel bool) {
	var archFiles []string
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		base := filepath.Base(path)
		if strings.HasSuffix(base, ".part") || strings.HasPrefix(base, ".") {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if topOnly {
			if len(parts) > 2 {
				return nil
			}
			if len(parts) == 2 && assetArchiveDirs[strings.ToLower(parts[0])] {
				return nil
			}
		}
		if IsArchive(path) || isArchiveMagic(path) {
			archFiles = append(archFiles, path)
		}
		return nil
	})
	if len(archFiles) == 0 {
		return "", nil, false
	}
	// Check for multi-part archive sets first.
	groups := map[string][]string{}
	for _, p := range archFiles {
		if key, _, ok := archivePartKey(p); ok {
			groups[key] = append(groups[key], p)
		}
	}
	var bestKey string
	var bestCount int
	for k, list := range groups {
		if len(list) > bestCount || (len(list) == bestCount && k < bestKey) {
			bestKey = k
			bestCount = len(list)
		}
	}
	if bestCount > 1 {
		sorted := sortArchiveParts(groups[bestKey])
		rel, _ := filepath.Rel(root, sorted[0])
		return sorted[0], sorted, len(strings.Split(rel, string(filepath.Separator))) == 1
	}
	// Single archive: prefer shallowest, then largest.
	sort.Slice(archFiles, func(i, j int) bool {
		ri, _ := filepath.Rel(root, archFiles[i])
		rj, _ := filepath.Rel(root, archFiles[j])
		di := len(strings.Split(ri, string(filepath.Separator)))
		dj := len(strings.Split(rj, string(filepath.Separator)))
		if di != dj {
			return di < dj
		}
		si, _ := os.Stat(archFiles[i])
		sj, _ := os.Stat(archFiles[j])
		var bi, bj int64
		if si != nil {
			bi = si.Size()
		}
		if sj != nil {
			bj = sj.Size()
		}
		if bi != bj {
			return bi > bj
		}
		return archFiles[i] < archFiles[j]
	})
	head = archFiles[0]
	rel, _ := filepath.Rel(root, head)
	return head, []string{head}, len(strings.Split(rel, string(filepath.Separator))) == 1
}

var (
	percentRe   = regexp.MustCompile(`\((\d+(?:\.\d+)?)%\)`)
	ariaSpeedRe = regexp.MustCompile(`DL:([\d.]+)(B|KiB|MiB|GiB|KB|MB|GB)`)
	ariaETARe   = regexp.MustCompile(`ETA:((?:\d+h)?(?:\d+m)?(?:\d+s))`)
)

func parseAriaSpeed(line string) int64 {
	m := ariaSpeedRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch m[2] {
	case "KiB":
		return int64(val * 1024)
	case "MiB":
		return int64(val * 1024 * 1024)
	case "GiB":
		return int64(val * 1024 * 1024 * 1024)
	case "KB":
		return int64(val * 1000)
	case "MB":
		return int64(val * 1000 * 1000)
	case "GB":
		return int64(val * 1000 * 1000 * 1000)
	default:
		return int64(val)
	}
}

func parseAriaETA(line string) int64 {
	m := ariaETARe.FindStringSubmatch(line)
	if m == nil {
		return -1
	}
	d, err := time.ParseDuration(m[1])
	if err != nil {
		return -1
	}
	return int64(d.Seconds())
}

func selectMirrorCandidates(mirrors []Mirror, optName string, params DownloadParams) ([]Mirror, error) {
	chosen := -1
	if want := strings.TrimSpace(params.MirrorURI); want != "" {
		for i, m := range mirrors {
			if m.URI == want {
				chosen = i
				break
			}
		}
		if chosen < 0 {
			return nil, fmt.Errorf("mirror %q is not offered by option %q", want, optName)
		}
	} else if params.MirrorIndex >= 0 {
		if params.MirrorIndex >= len(mirrors) {
			return nil, fmt.Errorf("mirror index %d out of range (0..%d)", params.MirrorIndex, len(mirrors)-1)
		}
		chosen = params.MirrorIndex
	}
	if chosen >= 0 {
		grp := mirrors[chosen].Group
		var preferred []Mirror
		var rest []Mirror
		if grp > 0 {
			for _, m := range mirrors {
				if m.Group == grp {
					preferred = append(preferred, m)
				} else {
					rest = append(rest, m)
				}
			}
		} else {
			preferred = []Mirror{mirrors[chosen]}
			for i, m := range mirrors {
				if i != chosen {
					rest = append(rest, m)
				}
			}
		}
		if params.Strict {
			return preferred, nil
		}
		// Keep non-browser fallbacks after the preferred mirror/group.
		out := make([]Mirror, 0, len(mirrors))
		out = append(out, preferred...)
		for _, m := range rest {
			if m.Mode != ModeBrowser {
				out = append(out, m)
			}
		}
		return out, nil
	}
	// Default ordering: HTTP/API mirrors first, then magnet torrents.
	var httpMirrors, magnetMirrors []Mirror
	for _, m := range mirrors {
		if m.Mode == ModeTorrent {
			magnetMirrors = append(magnetMirrors, m)
		} else {
			httpMirrors = append(httpMirrors, m)
		}
	}
	return append(httpMirrors, magnetMirrors...), nil
}

type partMeta struct {
	OrigURL      string `json:"orig_url"`
	ResolvedURL  string `json:"resolved_url"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
}

func resolveDownloadName(rawURL, suggested string) string {
	name := strings.TrimSpace(suggested)
	if name == "" {
		base := strings.Split(strings.Split(rawURL, "#")[0], "?")[0]
		name = filepath.Base(base)
		if unesc, err := url.PathUnescape(name); err == nil && unesc != "" {
			name = unesc
		}
	}
	name = strings.Split(name, "#")[0]
	name = filepath.Base(name)
	if name == "" || name == "/" || name == "." {
		name = "download"
	}
	return name
}

func parseContentDispositionFilename(hdr string) string {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(hdr)
	if err == nil {
		if fn := strings.TrimSpace(params["filename"]); fn != "" {
			if unesc, uerr := url.PathUnescape(fn); uerr == nil && unesc != "" {
				fn = unesc
			}
			fn = strings.Split(fn, "#")[0]
			fn = filepath.Base(fn)
			if fn != "" && fn != "." && fn != "/" {
				return fn
			}
		}
	}
	// Fallback RFC 5987 filename*=UTF-8''...
	lower := strings.ToLower(hdr)
	if idx := strings.Index(lower, "filename*="); idx >= 0 {
		val := strings.TrimSpace(hdr[idx+len("filename*="):])
		if semi := strings.IndexByte(val, ';'); semi >= 0 {
			val = val[:semi]
		}
		val = strings.Trim(val, `"'`)
		if q := strings.Index(val, "''"); q >= 0 {
			val = val[q+2:]
		}
		if unesc, uerr := url.PathUnescape(val); uerr == nil && unesc != "" {
			unesc = strings.Split(unesc, "#")[0]
			unesc = filepath.Base(unesc)
			if unesc != "" && unesc != "." && unesc != "/" {
				return unesc
			}
		}
	}
	return ""
}

func isHTMLContentType(ct string) bool {
	lower := strings.ToLower(strings.TrimSpace(ct))
	return strings.HasPrefix(lower, "text/html") || strings.HasPrefix(lower, "application/xhtml")
}

func strongValidator(resp *http.Response) string {
	if resp == nil {
		return ""
	}
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" && !strings.HasPrefix(etag, "W/") {
		return etag
	}
	if lm := strings.TrimSpace(resp.Header.Get("Last-Modified")); lm != "" {
		return lm
	}
	return ""
}

func parseRetryAfter(hdr string) time.Duration {
	hdr = strings.TrimSpace(hdr)
	if hdr == "" {
		return 0
	}
	if secs, err := strconv.Atoi(hdr); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > downloadMaxRetryAfter {
			return downloadMaxRetryAfter
		}
		return d
	}
	if t, err := http.ParseTime(hdr); err == nil {
		d := time.Until(t)
		if d <= 0 {
			return 0
		}
		if d > downloadMaxRetryAfter {
			return downloadMaxRetryAfter
		}
		return d
	}
	return 0
}

func partKey(rawURL, origURL string) string {
	keySrc := strings.TrimSpace(origURL)
	if keySrc == "" {
		keySrc = strings.TrimSpace(rawURL)
	}
	return fmt.Sprintf("%016x", fnv64(keySrc))
}

func partFilePath(dest, name, rawURL, origURL string) string {
	return filepath.Join(dest, fmt.Sprintf(".%s.%s.part", name, partKey(rawURL, origURL)))
}

func partMetaPath(dest, suggestedName, rawURL, origURL string) string {
	name := resolveDownloadName(rawURL, suggestedName)
	return partFilePath(dest, name, rawURL, origURL) + ".meta"
}

func readPartMeta(path string) (partMeta, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return partMeta{}, false
	}
	var m partMeta
	if json.Unmarshal(b, &m) != nil {
		return partMeta{}, false
	}
	return m, true
}

func writePartMeta(path string, m partMeta) {
	if b, err := json.Marshal(m); err == nil {
		_ = os.WriteFile(path, b, 0o644)
	}
}

func downloadHTTPWithHeaders(ctx context.Context, rawURL, origURL string, mirror Mirror, headers map[string]string, dest string, onProgress ProgressFunc) (string, error) {
	return downloadHTTPNamed(ctx, downloadHTTPClient(), rawURL, origURL, "", mirror, headers, dest, onProgress)
}

// stallReader wraps an io.ReadCloser with an idle timer that cancels cancel()
// if no read finishes within timeout.
type stallReader struct {
	rc      io.ReadCloser
	timeout time.Duration
	cancel  context.CancelFunc
	timer   *time.Timer
	mu      sync.Mutex
	closed  bool
}

func newStallReader(rc io.ReadCloser, timeout time.Duration, cancel context.CancelFunc) *stallReader {
	sr := &stallReader{rc: rc, timeout: timeout, cancel: cancel}
	if timeout > 0 && cancel != nil {
		sr.timer = time.AfterFunc(timeout, cancel)
	}
	return sr
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.rc.Read(p)
	s.mu.Lock()
	if !s.closed && s.timer != nil && n > 0 {
		s.timer.Reset(s.timeout)
	}
	s.mu.Unlock()
	return n, err
}

func (s *stallReader) Close() error {
	s.mu.Lock()
	s.closed = true
	if s.timer != nil {
		s.timer.Stop()
	}
	s.mu.Unlock()
	return s.rc.Close()
}

type speedTracker struct {
	startTime time.Time
	lastTime  time.Time
	lastBytes int64
	rate      float64
}

func newSpeedTracker(startBytes int64) *speedTracker {
	now := time.Now()
	return &speedTracker{startTime: now, lastTime: now, lastBytes: startBytes}
}

func (st *speedTracker) sample(done, total int64) (speed, eta int64) {
	now := time.Now()
	dt := now.Sub(st.lastTime).Seconds()
	if dt >= 0.1 {
		inst := float64(done-st.lastBytes) / dt
		if inst < 0 {
			inst = 0
		}
		if st.rate == 0 {
			st.rate = inst
		} else {
			st.rate = 0.7*st.rate + 0.3*inst
		}
		st.lastTime = now
		st.lastBytes = done
	}
	speed = int64(st.rate)
	eta = -1
	if total > 0 && speed > 0 && total >= done {
		eta = (total - done) / speed
	}
	return speed, eta
}

func isTransientNetErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return true
	}
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, pat := range []string{"connection reset", "broken pipe", "timeout", "temporarily unavailable", "eof"} {
		if strings.Contains(msg, pat) {
			return true
		}
	}
	return false
}

func htmlBodyTitle(r io.Reader) string {
	buf := make([]byte, 4096)
	n, _ := io.ReadFull(r, buf)
	if n <= 0 {
		return ""
	}
	if m := htmlTitleRe.FindSubmatch(buf[:n]); m != nil {
		title := strings.Join(strings.Fields(string(m[1])), " ")
		if len(title) > 80 {
			title = title[:80] + "…"
		}
		return title
	}
	return ""
}

func htmlMirrorError(origURL string, mirror Mirror, status int, r io.Reader) *MirrorError {
	reason := "returned a web page instead of a game file (open in browser)"
	if title := htmlBodyTitle(r); title != "" {
		reason = fmt.Sprintf("web page (%s)", title)
	}
	return &MirrorError{
		URI: origURL, Host: mirror.Host, Label: mirror.Label,
		Reason: reason, BrowserURL: origURL, IsHTML: true, StatusCode: status,
	}
}

func downloadHTTPNamed(ctx context.Context, client *http.Client, rawURL, origURL, suggestedName string, mirror Mirror, headers map[string]string, dest string, onProgress ProgressFunc) (string, error) {
	client = clientWithRedirectCookies(client)
	name := resolveDownloadName(rawURL, suggestedName)
	target := filepath.Join(dest, name)
	part := partFilePath(dest, name, rawURL, origURL)
	metaPath := part + ".meta"

	var existing int64
	var meta partMeta
	hasMeta := false
	if st, err := os.Stat(part); err == nil {
		existing = st.Size()
		meta, hasMeta = readPartMeta(metaPath)
		if hasMeta && meta.OrigURL != "" && origURL != "" && meta.OrigURL != origURL {
			existing = 0
		}
	}

	setReqHeaders := func(req *http.Request) {
		req.Header.Set("User-Agent", BrowserUserAgent())
		for k, v := range headers {
			req.Header.Set(k, v)
		}
	}
	updateNameFromResp := func(resp *http.Response) {
		if cdName := parseContentDispositionFilename(resp.Header.Get("Content-Disposition")); cdName != "" {
			name = cdName
			target = filepath.Join(dest, name)
			newPart := partFilePath(dest, name, rawURL, origURL)
			if existing > 0 && newPart != part {
				_ = os.Rename(part, newPart)
				_ = os.Rename(metaPath, newPart+".meta")
			}
			part = newPart
			metaPath = part + ".meta"
		}
	}

	// Preflight check (Range: bytes=0-0, 15s timeout, retry 3x on 408/429/5xx)
	// for fresh downloads so HTML error pages are rejected BEFORE writing any
	// bytes to disk (or delegating to ryoget), and parallel byte-range
	// eligibility is detected upfront.
	var preResp *http.Response
	if existing == 0 {
		useRyoget := len(headers) == 0 && ryoget.Available()
		for attempt := 0; attempt < 3; attempt++ {
			pctx, pcancel := context.WithTimeout(ctx, preflightTimeout)
			preReq, err := http.NewRequestWithContext(pctx, http.MethodGet, rawURL, nil)
			if err != nil {
				pcancel()
				return "", err
			}
			setReqHeaders(preReq)
			preReq.Header.Set("Range", "bytes=0-0")
			resp, err := client.Do(preReq)
			if err != nil {
				pcancel()
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				if attempt < 2 && isTransientNetErr(err) {
					if serr := sleepWithContext(ctx, downloadRetryBaseDelay*(1<<attempt)); serr != nil {
						return "", serr
					}
					continue
				}
				return "", &MirrorError{URI: origURL, Host: mirror.Host, Label: mirror.Label, Reason: err.Error(), BrowserURL: origURL}
			}
			if isHTMLContentType(resp.Header.Get("Content-Type")) {
				me := htmlMirrorError(origURL, mirror, resp.StatusCode, resp.Body)
				resp.Body.Close()
				pcancel()
				return "", me
			}
			if isRetryableHTTPStatus(resp.StatusCode) && attempt < 2 {
				wait := parseRetryAfter(resp.Header.Get("Retry-After"))
				resp.Body.Close()
				pcancel()
				if wait == 0 {
					wait = downloadRetryBaseDelay * (1 << attempt)
				}
				if serr := sleepWithContext(ctx, wait); serr != nil {
					return "", serr
				}
				continue
			}
			if resp.StatusCode == http.StatusOK {
				updateNameFromResp(resp)
				if useRyoget {
					resp.Body.Close()
					pcancel()
					break
				}
				// Server ignored Range and returned the full body directly: reuse
				// this single response instead of issuing a duplicate GET.
				resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: pcancel}
				preResp = resp
				break
			}
			if resp.StatusCode == http.StatusPartialContent {
				updateNameFromResp(resp)
				_, _, preTotal := parseContentRange(resp.Header.Get("Content-Range"))
				validator := strongValidator(resp)
				enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
				resp.Body.Close()
				pcancel()
				if err := checkFreeDiskSpace(dest, preTotal); err != nil {
					return "", err
				}
				if useRyoget {
					break
				}
				if preTotal >= parallelThresholdBytes && validator != "" && (enc == "" || enc == "identity") {
					if pErr := downloadParallelRanges(ctx, client, rawURL, origURL, part, metaPath, preTotal, validator, headers, onProgress); pErr == nil {
						if err := os.Rename(part, target); err != nil {
							return "", err
						}
						_ = os.Remove(metaPath)
						if onProgress != nil {
							onProgress(Progress{Phase: "download", Percent: 100, BytesDone: preTotal, BytesTotal: preTotal})
						}
						return target, nil
					} else if ctx.Err() != nil {
						return "", ctx.Err()
					}
					// Fall through cleanly to single-stream download.
				}
				break
			}
			status := resp.StatusCode
			resp.Body.Close()
			pcancel()
			return "", &MirrorError{
				URI: origURL, Host: mirror.Host, Label: mirror.Label,
				Reason:     fmt.Sprintf("HTTP %d", status),
				BrowserURL: origURL, StatusCode: status,
			}
		}
		if useRyoget && preResp == nil {
			res, err := ryoget.DownloadFileKeepName(ctx, rawURL, dest, name, func(p ryoget.Progress) {
				if onProgress != nil {
					onProgress(Progress{
						Phase:      "download",
						Percent:    p.Percent,
						BytesDone:  p.Done,
						BytesTotal: p.Total,
						Speed:      p.Speed,
						ETA:        p.ETA,
					})
				}
			})
			if err == nil && res.Path != "" {
				if onProgress != nil {
					st, _ := os.Stat(res.Path)
					var sz int64
					if st != nil {
						sz = st.Size()
					}
					onProgress(Progress{Phase: "download", Percent: 100, BytesDone: sz, BytesTotal: sz})
				}
				return res.Path, nil
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
		}
	}

	retried416 := false
	for attempt := 0; attempt < downloadMaxRetries; attempt++ {
		var resp *http.Response
		var reqCancel context.CancelFunc
		if preResp != nil {
			resp = preResp
			preResp = nil
		} else {
			reqCtx, cancel := context.WithCancel(ctx)
			reqCancel = cancel
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
			if err != nil {
				cancel()
				return "", err
			}
			setReqHeaders(req)
			if existing > 0 {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
				if hasMeta {
					if meta.ETag != "" && !strings.HasPrefix(meta.ETag, "W/") {
						req.Header.Set("If-Range", meta.ETag)
					} else if meta.LastModified != "" {
						req.Header.Set("If-Range", meta.LastModified)
					}
				}
			}
			resp, err = client.Do(req)
			if err != nil {
				cancel()
				if ctx.Err() != nil {
					return "", ctx.Err()
				}
				if attempt < downloadMaxRetries-1 && isTransientNetErr(err) {
					if serr := sleepWithContext(ctx, downloadRetryBaseDelay*(1<<attempt)); serr != nil {
						return "", serr
					}
					continue
				}
				return "", &MirrorError{
					URI: origURL, Host: mirror.Host, Label: mirror.Label,
					Reason: err.Error(), BrowserURL: origURL,
				}
			}
		}

		// Handle HTML response before touching disk.
		if isHTMLContentType(resp.Header.Get("Content-Type")) {
			me := htmlMirrorError(origURL, mirror, resp.StatusCode, resp.Body)
			resp.Body.Close()
			if reqCancel != nil {
				reqCancel()
			}
			return "", me
		}

		// Handle HTTP 416 Range Not Satisfiable recovery.
		if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && existing > 0 {
			cr := resp.Header.Get("Content-Range")
			resp.Body.Close()
			if reqCancel != nil {
				reqCancel()
			}
			_, _, total := parseContentRange(cr)
			if total > 0 && total == existing {
				if err := os.Rename(part, target); err != nil {
					return "", err
				}
				_ = os.Remove(metaPath)
				if onProgress != nil {
					onProgress(Progress{Phase: "download", Percent: 100, BytesDone: existing, BytesTotal: total})
				}
				return target, nil
			}
			if !retried416 {
				retried416 = true
				existing = 0
				hasMeta = false
				_ = os.Remove(part)
				_ = os.Remove(metaPath)
				continue
			}
			return "", &MirrorError{
				URI: origURL, Host: mirror.Host, Label: mirror.Label,
				Reason: "HTTP 416 Range Not Satisfiable", BrowserURL: origURL, StatusCode: resp.StatusCode,
			}
		}

		if isRetryableHTTPStatus(resp.StatusCode) && attempt < downloadMaxRetries-1 {
			wait := parseRetryAfter(resp.Header.Get("Retry-After"))
			resp.Body.Close()
			if reqCancel != nil {
				reqCancel()
			}
			if wait == 0 {
				wait = downloadRetryBaseDelay * (1 << attempt)
			}
			if serr := sleepWithContext(ctx, wait); serr != nil {
				return "", serr
			}
			continue
		}

		updateNameFromResp(resp)

		var total int64
		openFlags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
		switch {
		case resp.StatusCode == http.StatusPartialContent:
			start, hasStart, rngTotal := parseContentRange(resp.Header.Get("Content-Range"))
			if existing > 0 && (!hasStart || start != existing) {
				resp.Body.Close()
				if reqCancel != nil {
					reqCancel()
				}
				return "", &MirrorError{
					URI: origURL, Host: mirror.Host, Label: mirror.Label,
					Reason:     fmt.Sprintf("invalid Content-Range %q for resume offset %d", resp.Header.Get("Content-Range"), existing),
					BrowserURL: origURL, StatusCode: resp.StatusCode,
				}
			}
			total = rngTotal
		case resp.StatusCode == http.StatusOK:
			existing = 0
			total = resp.ContentLength
			openFlags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		default:
			status := resp.StatusCode
			resp.Body.Close()
			if reqCancel != nil {
				reqCancel()
			}
			return "", &MirrorError{
				URI: origURL, Host: mirror.Host, Label: mirror.Label,
				Reason:     fmt.Sprintf("HTTP %d", status),
				BrowserURL: origURL, StatusCode: status,
			}
		}

		if total > existing {
			if err := checkFreeDiskSpace(dest, total-existing); err != nil {
				resp.Body.Close()
				if reqCancel != nil {
					reqCancel()
				}
				return "", err
			}
		}

		meta = partMeta{
			OrigURL:      origURL,
			ResolvedURL:  rawURL,
			ETag:         resp.Header.Get("ETag"),
			LastModified: resp.Header.Get("Last-Modified"),
		}
		hasMeta = true
		writePartMeta(metaPath, meta)

		out, err := os.OpenFile(part, openFlags, 0o644)
		if err != nil {
			resp.Body.Close()
			if reqCancel != nil {
				reqCancel()
			}
			return "", err
		}

		sr := newStallReader(resp.Body, downloadStallTimeout, reqCancel)
		done := existing
		tracker := newSpeedTracker(done)
		buf := make([]byte, 32*1024)
		tick := time.Now()
		var readErr error
		for {
			n, rerr := sr.Read(buf)
			if n > 0 {
				if _, werr := out.Write(buf[:n]); werr != nil {
					sr.Close()
					out.Close()
					if reqCancel != nil {
						reqCancel()
					}
					return "", werr
				}
				done += int64(n)
				if onProgress != nil && time.Since(tick) >= 250*time.Millisecond {
					tick = time.Now()
					speed, eta := tracker.sample(done, total)
					p := Progress{Phase: "download", BytesDone: done, BytesTotal: total, Speed: speed, ETA: eta}
					if total > 0 {
						p.Percent = 100 * float64(done) / float64(total)
					}
					onProgress(p)
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				readErr = rerr
				break
			}
		}
		sr.Close()
		if reqCancel != nil {
			reqCancel()
		}
		if cerr := out.Close(); cerr != nil && readErr == nil {
			return "", cerr
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			existing = done
			if attempt < downloadMaxRetries-1 {
				if serr := sleepWithContext(ctx, downloadRetryBaseDelay*(1<<attempt)); serr != nil {
					return "", serr
				}
				continue
			}
			return "", &MirrorError{URI: origURL, Host: mirror.Host, Label: mirror.Label, Reason: readErr.Error(), BrowserURL: origURL}
		}
		if err := os.Rename(part, target); err != nil {
			return "", err
		}
		_ = os.Remove(metaPath)
		if onProgress != nil {
			speed, _ := tracker.sample(done, total)
			onProgress(Progress{Phase: "download", Percent: 100, BytesDone: done, BytesTotal: total, Speed: speed, ETA: 0})
		}
		return target, nil
	}
	return "", &MirrorError{URI: origURL, Host: mirror.Host, Label: mirror.Label, Reason: "download failed after retries", BrowserURL: origURL}
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
	}
	return err
}

// downloadParallelRanges fetches a file using up to parallelMaxWorkers
// concurrent HTTP byte-range requests writing into part via WriteAt.
func downloadParallelRanges(ctx context.Context, client *http.Client, rawURL, origURL, partPath, metaPath string, total int64, validator string, headers map[string]string, onProgress ProgressFunc) error {
	workers := parallelMaxWorkers
	if workers < 2 {
		return errors.New("parallel workers disabled")
	}
	chunkSize := (total + int64(workers) - 1) / int64(workers)
	if chunkSize <= 0 {
		return errors.New("invalid chunk size")
	}
	writePartMeta(metaPath, partMeta{
		OrigURL:     origURL,
		ResolvedURL: rawURL,
		ETag:        validator,
	})
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err := f.Truncate(total); err != nil {
		f.Close()
		_ = os.Remove(partPath)
		return err
	}

	pctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var doneBytes atomic.Int64
	var firstErr error
	var errMu sync.Mutex
	setErr := func(e error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
			cancel()
		}
		errMu.Unlock()
	}

	var progStop chan struct{}
	var progWG sync.WaitGroup
	if onProgress != nil {
		progStop = make(chan struct{})
		tracker := newSpeedTracker(0)
		progWG.Add(1)
		go func() {
			defer progWG.Done()
			t := time.NewTicker(250 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-progStop:
					return
				case <-t.C:
					d := doneBytes.Load()
					speed, eta := tracker.sample(d, total)
					onProgress(Progress{
						Phase:      "download",
						Percent:    100 * float64(d) / float64(total),
						BytesDone:  d,
						BytesTotal: total,
						Speed:      speed,
						ETA:        eta,
					})
				}
			}
		}()
	}

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		start := int64(i) * chunkSize
		if start >= total {
			break
		}
		end := start + chunkSize - 1
		if end >= total {
			end = total - 1
		}
		wg.Add(1)
		go func(start, end int64) {
			defer wg.Done()
			expected := end - start + 1
			offset := start
			for attempt := 0; attempt < 3; attempt++ {
				if pctx.Err() != nil {
					return
				}
				rctx, rcancel := context.WithCancel(pctx)
				req, err := http.NewRequestWithContext(rctx, http.MethodGet, rawURL, nil)
				if err != nil {
					rcancel()
					setErr(err)
					return
				}
				req.Header.Set("User-Agent", BrowserUserAgent())
				for k, v := range headers {
					req.Header.Set(k, v)
				}
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, end))
				if validator != "" {
					req.Header.Set("If-Range", validator)
				}
				resp, err := client.Do(req)
				if err != nil {
					rcancel()
					if pctx.Err() != nil {
						return
					}
					if attempt < 2 && isTransientNetErr(err) {
						_ = sleepWithContext(pctx, downloadRetryBaseDelay*(1<<attempt))
						continue
					}
					setErr(err)
					return
				}
				if resp.StatusCode != http.StatusPartialContent {
					status := resp.StatusCode
					resp.Body.Close()
					rcancel()
					setErr(fmt.Errorf("parallel range unsupported: HTTP %d", status))
					return
				}
				rStart, hasStart, rTotal := parseContentRange(resp.Header.Get("Content-Range"))
				if !hasStart || rStart != offset || (rTotal > 0 && rTotal != total) {
					resp.Body.Close()
					rcancel()
					setErr(errors.New("parallel range Content-Range mismatch"))
					return
				}
				sr := newStallReader(resp.Body, downloadStallTimeout, rcancel)
				buf := make([]byte, 32*1024)
				var chunkErr error
				for offset <= end {
					n, rerr := sr.Read(buf)
					if n > 0 {
						remain := end - offset + 1
						if int64(n) > remain {
							n = int(remain)
						}
						if _, werr := f.WriteAt(buf[:n], offset); werr != nil {
							chunkErr = werr
							break
						}
						offset += int64(n)
						doneBytes.Add(int64(n))
					}
					if rerr == io.EOF {
						break
					}
					if rerr != nil {
						chunkErr = rerr
						break
					}
				}
				sr.Close()
				rcancel()
				if chunkErr == nil && offset-start == expected {
					return
				}
				if pctx.Err() != nil {
					return
				}
				if attempt == 2 {
					if chunkErr != nil {
						setErr(chunkErr)
					} else {
						setErr(errors.New("parallel byte range ended prematurely"))
					}
					return
				}
				_ = sleepWithContext(pctx, downloadRetryBaseDelay*(1<<attempt))
			}
		}(start, end)
	}
	wg.Wait()
	if progStop != nil {
		close(progStop)
		progWG.Wait()
	}
	if cerr := f.Close(); cerr != nil && firstErr == nil {
		firstErr = cerr
	}
	if firstErr != nil {
		_ = os.Remove(partPath)
		_ = os.Remove(metaPath)
		return firstErr
	}
	return nil
}

func parseContentRange(hdr string) (start int64, hasStart bool, total int64) {
	// "bytes 1024-2047/9000", "bytes 1024-2047/*", or "bytes */9000"
	hdr = strings.TrimSpace(hdr)
	if len(hdr) >= 6 && strings.EqualFold(hdr[:6], "bytes ") {
		rng := strings.TrimSpace(hdr[6:])
		parts := strings.SplitN(rng, "/", 2)
		if len(parts) == 2 {
			span := strings.TrimSpace(parts[0])
			if dash := strings.IndexByte(span, '-'); dash > 0 {
				if _, err := fmt.Sscanf(span[:dash], "%d", &start); err == nil && start >= 0 {
					hasStart = true
				}
			}
			totStr := strings.TrimSpace(parts[1])
			if totStr != "*" {
				var n int64
				if _, err := fmt.Sscanf(totStr, "%d", &n); err == nil && n >= 0 {
					total = n
				}
			}
			return start, hasStart, total
		}
	}
	return 0, false, parseRangeTotal(hdr)
}

func parseRangeTotal(hdr string) int64 {
	// "bytes 1024-2047/9000"
	if i := strings.LastIndexByte(hdr, '/'); i >= 0 {
		var n int64
		if _, err := fmt.Sscanf(hdr[i+1:], "%d", &n); err == nil {
			return n
		}
	}
	return 0
}

func replaceDir(stageDir, dst string) error {
	parent := filepath.Dir(dst)
	if _, err := os.Stat(dst); os.IsNotExist(err) {
		return os.Rename(stageDir, dst)
	} else if err != nil {
		return err
	}
	backup := filepath.Join(parent, fmt.Sprintf(".%s-old-%d", filepath.Base(dst), time.Now().UnixNano()))
	if err := os.Rename(dst, backup); err != nil {
		return err
	}
	if err := os.Rename(stageDir, dst); err != nil {
		_ = os.Rename(backup, dst)
		return err
	}
	_ = os.RemoveAll(backup)
	return nil
}

func downloadMagnet(ctx context.Context, magnet, dest string, onProgress ProgressFunc) (string, error) {
	var ryogetErr error
	if ryoget.Available() {
		if onProgress != nil {
			onProgress(Progress{Phase: "download", Message: "starting torrent via ryoget"})
		}
		res, err := ryoget.DownloadToDir(ctx, magnet, dest, func(p ryoget.Progress) {
			if onProgress != nil {
				onProgress(Progress{
					Phase:      "download",
					Percent:    p.Percent,
					BytesDone:  p.Done,
					BytesTotal: p.Total,
					Speed:      p.Speed,
					ETA:        p.ETA,
					Message:    p.State,
				})
			}
		})
		if err == nil && res.Path != "" {
			return res.Path, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		ryogetErr = err
	}
	aria, err := exec.LookPath("aria2c")
	if err != nil {
		if _, terr := exec.LookPath("transmission-remote"); terr == nil {
			return downloadMagnetTransmission(ctx, magnet, dest, onProgress)
		}
		if ryogetErr != nil {
			return "", fmt.Errorf("ryoget failed (%v) and neither aria2c nor transmission-remote is installed", ryogetErr)
		}
		return "", fmt.Errorf("magnet downloads need aria2c (or transmission-remote) installed")
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "download", Message: "starting torrent"})
	}
	cmd := exec.CommandContext(ctx, aria,
		"--dir="+dest,
		"--seed-time=0",
		"--file-allocation=none",
		"--summary-interval=1",
		"--bt-stop-timeout=300",
		magnet,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return "", err
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var lastFile string
	done := false
	for sc.Scan() {
		line := sc.Text()
		if !done && onProgress != nil {
			if m := percentRe.FindStringSubmatch(line); m != nil {
				var pct float64
				fmt.Sscanf(m[1], "%f", &pct)
				onProgress(Progress{
					Phase:   "download",
					Percent: pct,
					Speed:   parseAriaSpeed(line),
					ETA:     parseAriaETA(line),
					Message: strings.TrimSpace(line),
				})
			}
		}
		// Keep draining stdout to EOF so aria2c never blocks on a full pipe before Wait.
		if strings.Contains(line, "Download completed") || strings.Contains(line, "Installation successful") {
			done = true
		}
	}
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("aria2c failed: %w", err)
	}
	lastFile = largestFile(dest)
	if lastFile == "" {
		return "", fmt.Errorf("aria2c finished but produced no files in %s", dest)
	}
	return lastFile, nil
}

var transmissionPollInterval = 2 * time.Second

func downloadMagnetTransmission(ctx context.Context, magnet, dest string, onProgress ProgressFunc) (string, error) {
	tr, err := exec.LookPath("transmission-remote")
	if err != nil {
		return "", fmt.Errorf("magnet downloads need transmission-remote installed")
	}
	before := map[string]bool{}
	if out, err := exec.CommandContext(ctx, tr, "-l").CombinedOutput(); err == nil {
		for _, id := range parseTransmissionIDs(string(out)) {
			before[id] = true
		}
	}
	addOut, err := exec.CommandContext(ctx, tr, "-w", dest, "-a", magnet).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("transmission-remote add failed: %v: %s", err, strings.TrimSpace(string(addOut)))
	}
	torrentID := parseTransmissionAddedID(string(addOut))
	if torrentID == "" {
		if out, err := exec.CommandContext(ctx, tr, "-l").CombinedOutput(); err == nil {
			for _, id := range parseTransmissionIDs(string(out)) {
				if !before[id] {
					torrentID = id
					break
				}
			}
		}
	}
	if torrentID == "" {
		return "", fmt.Errorf("transmission-remote added torrent but its ID could not be determined")
	}
	removeTorrent := func() {
		cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = exec.CommandContext(cctx, tr, "-t", torrentID, "--remove-and-delete").Run()
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "download", Message: "torrent added to transmission"})
	}
	// Poll only the added torrent until it is complete.
	for {
		timer := time.NewTimer(transmissionPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			removeTorrent()
			return "", ctx.Err()
		case <-timer.C:
		}
		out, err := exec.CommandContext(ctx, tr, "-t", torrentID, "-i").CombinedOutput()
		if err != nil {
			if ctx.Err() != nil {
				removeTorrent()
				return "", ctx.Err()
			}
			return "", fmt.Errorf("transmission-remote status failed: %v", err)
		}
		info := string(out)
		if onProgress != nil {
			if pct, ok := parseTransmissionPercent(info); ok {
				onProgress(Progress{Phase: "download", Percent: pct, Message: fmt.Sprintf("torrent %s: %.0f%%", torrentID, pct)})
			}
		}
		if transmissionInfoDone(info) {
			break
		}
		if msg, failed := transmissionInfoError(info); failed {
			removeTorrent()
			return "", fmt.Errorf("transmission-remote failed: %s", msg)
		}
	}
	f := largestFile(dest)
	if f == "" {
		return "", fmt.Errorf("transmission finished but produced no files in %s", dest)
	}
	return f, nil
}

var (
	transmissionIDRe    = regexp.MustCompile(`(?i)\bid:\s*(\d+)`)
	transmissionPctRe   = regexp.MustCompile(`(?i)Percent Done:\s*([\d.]+)%`)
	transmissionStateRe = regexp.MustCompile(`(?im)^\s*State:\s*([^\r\n]+)`)
	transmissionErrorRe = regexp.MustCompile(`(?im)^\s*Error:\s*([^\r\n]+)`)
)

func transmissionInfoError(info string) (string, bool) {
	if m := transmissionErrorRe.FindStringSubmatch(info); m != nil {
		msg := strings.TrimSpace(m[1])
		if msg != "" && !strings.EqualFold(msg, "none") && msg != "0" {
			return msg, true
		}
	}
	if m := transmissionStateRe.FindStringSubmatch(info); m != nil {
		if strings.EqualFold(strings.TrimSpace(m[1]), "stopped") {
			return "torrent stopped", true
		}
	}
	return "", false
}

func parseTransmissionAddedID(out string) string {
	if m := transmissionIDRe.FindStringSubmatch(out); m != nil {
		return m[1]
	}
	return ""
}

func parseTransmissionIDs(out string) []string {
	var ids []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := strings.TrimSuffix(fields[0], "*")
		if id == "" {
			continue
		}
		allDigits := true
		for i := 0; i < len(id); i++ {
			if id[i] < '0' || id[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			ids = append(ids, id)
		}
	}
	return ids
}

func parseTransmissionPercent(info string) (float64, bool) {
	m := transmissionPctRe.FindStringSubmatch(info)
	if m == nil {
		return 0, false
	}
	var pct float64
	if _, err := fmt.Sscanf(m[1], "%f", &pct); err != nil {
		return 0, false
	}
	return pct, true
}

func transmissionInfoDone(info string) bool {
	if pct, ok := parseTransmissionPercent(info); ok && pct >= 100 {
		return true
	}
	if m := transmissionStateRe.FindStringSubmatch(info); m != nil {
		state := strings.ToLower(strings.TrimSpace(m[1]))
		if state == "seeding" || state == "finished" || state == "queued to seed" {
			return true
		}
	}
	return false
}

func largestFile(dir string) string {
	var best string
	var bestSize int64
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".part") || strings.HasPrefix(filepath.Base(path), ".") {
			return nil
		}
		if info.Size() > bestSize {
			bestSize = info.Size()
			best = path
		}
		return nil
	})
	return best
}

var archiveExts = []string{
	".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".xz", ".txz",
	".bz2", ".tbz2", ".zst", ".tzst", ".lzma", ".001",
	".iso", ".r00", ".z01", ".cab", ".part1.exe",
}

var htmlTitleRe = regexp.MustCompile(`(?is)<title[^>]*>\s*(.*?)\s*</title>`)

// htmlPageTitle reports whether path holds an HTML web page (such as a file
// hoster's error/interstitial page) instead of a downloadable game payload.
func htmlPageTitle(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := io.ReadFull(f, buf)
	if n == 0 {
		return "", false
	}
	sample := buf[:n]
	ct := http.DetectContentType(sample)
	lower := strings.ToLower(strings.TrimSpace(string(sample)))
	isHTML := strings.HasPrefix(ct, "text/html") ||
		strings.HasPrefix(lower, "<!doctype html") ||
		strings.HasPrefix(lower, "<html")
	if !isHTML {
		return "", false
	}
	if m := htmlTitleRe.FindSubmatch(sample); m != nil {
		title := strings.Join(strings.Fields(string(m[1])), " ")
		if len(title) > 80 {
			title = title[:80] + "…"
		}
		return title, true
	}
	return "", true
}

// isArchiveMagic detects common archive formats (including ISO-9660) by file
// header when a hoster download URL omits the file extension.
func isArchiveMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [262]byte
	n, _ := io.ReadFull(f, head[:])
	if n < 3 {
		return false
	}
	b := head[:n]
	switch {
	case n >= 4 && b[0] == 'P' && b[1] == 'K' && (b[2] == 3 || b[2] == 5 || b[2] == 7): // zip
		return true
	case n >= 6 && b[0] == 0x37 && b[1] == 0x7a && b[2] == 0xbc && b[3] == 0xaf && b[4] == 0x27 && b[5] == 0x1c: // 7z
		return true
	case n >= 7 && b[0] == 'R' && b[1] == 'a' && b[2] == 'r' && b[3] == '!' && b[4] == 0x1a && b[5] == 0x07: // rar
		return true
	case n >= 3 && b[0] == 0x1f && b[1] == 0x8b: // gzip
		return true
	case n >= 3 && b[0] == 'B' && b[1] == 'Z' && b[2] == 'h': // bzip2
		return true
	case n >= 6 && b[0] == 0xfd && b[1] == '7' && b[2] == 'z' && b[3] == 'X' && b[4] == 'Z' && b[5] == 0x00: // xz
		return true
	case n >= 4 && b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd: // zstd
		return true
	case n >= 262 && string(b[257:262]) == "ustar": // tar
		return true
	}
	// ISO-9660 primary volume descriptor signature "CD001" at offset 32769.
	var iso [5]byte
	if rn, err := f.ReadAt(iso[:], 32769); (err == nil || err == io.EOF) && rn == 5 && string(iso[:]) == "CD001" {
		return true
	}
	return false
}

// IsArchive reports whether the file name looks like an archive archive.Extract
// can handle.
func IsArchive(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range archiveExts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

var skipExeDirs = map[string]bool{
	"_commonredist": true, "redist": true, "vcredist": true, "dotnet": true,
	"__redist": true, "prereq": true, "prerequisites": true, "installers": true,
	"support": true, "extras": true,
}

var skipExeNames = map[string]bool{
	"unins000.exe": true, "unins001.exe": true, "uninstall.exe": true, "uninstaller.exe": true,
	"unitycrashhandler64.exe": true, "unitycrashhandler32.exe": true, "unitycrashhandler.exe": true,
	"crashreportclient.exe": true, "crashreporter.exe": true, "crashhandler.exe": true,
	"crashpad_handler.exe": true, "unrealcefsubprocess.exe": true, "epicwebhelper.exe": true,
	"start_protected_game.exe": true,
	"bugsplat.exe":             true, "bugreport.exe": true,
	"dxsetup.exe": true, "dxwebsetup.exe": true,
	"vcredist_x64.exe": true, "vcredist_x86.exe": true, "vcredist.exe": true,
	"ue4prereqsetup_x64.exe": true, "ueprereqsetup_x64.exe": true,
	"easyanticheat_setup.exe": true, "easyanticheat_eos_setup.exe": true,
	"battleye_setup.exe": true, "dotnet.exe": true, "java.exe": true, "javaw.exe": true,
	"quicksfv.exe": true, "md5sum.exe": true, "verify.exe": true, "verifier.exe": true,
	"oalinst.exe": true, "physx.exe": true, "dotnetfx.exe": true,
}

var deprioritizedExeNames = map[string]bool{
	"setup.exe": true, "install.exe": true, "installer.exe": true, "launcher_helper.exe": true,
}

var exeStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "new": true, "all": true, "pro": true,
	"edition": true, "game": true, "of": true, "to": true, "in": true, "on": true,
	"at": true, "by": true, "with": true, "from": true, "definitive": true,
	"complete": true, "ultimate": true, "deluxe": true, "remastered": true,
	"goty": true, "director": true, "cut": true, "version": true, "free": true,
	"download": true,
}

var uninsExeRe = regexp.MustCompile(`^unins\d+\.exe$`)

func isSkippedExeName(base string) bool {
	if skipExeNames[base] || uninsExeRe.MatchString(base) {
		return true
	}
	for _, prefix := range []string{"vcredist_", "vc_redist.", "ueprereqsetup_", "ue4prereqsetup_"} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

// isELFFile detects Linux ELF binaries by magic bytes even when +x isn't set
// yet (downloaded files often start as 0644).
func isELFFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 0x7f && magic[1] == 'E' && magic[2] == 'L' && magic[3] == 'F'
}

func isInstallerExeName(base string) bool {
	return base == "setup.exe" || ((strings.HasPrefix(base, "setup") || strings.HasPrefix(base, "install")) && strings.HasSuffix(base, ".exe"))
}

func isSecondaryInstallerName(base string) bool {
	for _, word := range []string{"dlc", "patch", "update", "addon", "soundtrack", "ost"} {
		for idx := 0; idx < len(base); {
			pos := strings.Index(base[idx:], word)
			if pos < 0 {
				break
			}
			start := idx + pos
			end := start + len(word)
			leftOK := start == 0 || strings.ContainsRune("_- .", rune(base[start-1]))
			rightOK := end == len(base) || strings.ContainsRune("_- .", rune(base[end]))
			if leftOK && rightOK {
				return true
			}
			idx = start + 1
		}
	}
	return false
}

// findGameInstaller matches Hydra's find_game_installer: finds setup.exe first,
// then setup*/install*.exe within depth 2 outside redist directories.
func findGameInstaller(root string) string {
	type cand struct {
		path      string
		depth     int
		priority  int
		secondary bool
		nameLen   int
	}
	var cands []cand
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			name := e.Name()
			lower := strings.ToLower(name)
			full := filepath.Join(dir, name)
			if e.IsDir() {
				if depth < 2 && !skipExeDirs[lower] && !skipExeDirs[strings.Trim(lower, "_-")] {
					walk(full, depth+1)
				}
				continue
			}
			if !isInstallerExeName(lower) || isSkippedExeName(lower) {
				continue
			}
			prio := 1
			if lower == "setup.exe" {
				prio = 0
			}
			cands = append(cands, cand{
				path:      full,
				depth:     depth,
				priority:  prio,
				secondary: isSecondaryInstallerName(lower),
				nameLen:   len(name),
			})
		}
	}
	walk(root, 0)
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		if a.priority != b.priority {
			return a.priority < b.priority
		}
		if a.secondary != b.secondary {
			return !a.secondary
		}
		if a.nameLen != b.nameLen {
			return a.nameLen < b.nameLen
		}
		return a.path < b.path
	})
	return cands[0].path
}

func scoreExecutableName(base string, size int64, titleWords []string) int64 {
	score := int64(0)
	if size > bestCutoff {
		score += size / (1 << 20)
	}
	if deprioritizedExeNames[base] {
		score -= 1 << 25
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	baseWords := map[string]bool{}
	for _, w := range words(stem) {
		baseWords[w] = true
	}
	wholeMatched := false
	subMatched := false
	for _, w := range titleWords {
		if len(w) <= 2 || exeStopwords[w] {
			continue
		}
		if baseWords[w] {
			score += 1 << 20
			wholeMatched = true
		} else if !wholeMatched && strings.Contains(stem, w) {
			subMatched = true
		}
	}
	if !wholeMatched && subMatched {
		score += 1 << 18
	}
	return score
}

func inSkippedExeDir(dir, path string) bool {
	rel := strings.ToLower(strings.TrimPrefix(path, dir))
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if skipExeDirs[part] || skipExeDirs[strings.Trim(part, "_-")] {
			return true
		}
	}
	return false
}

// findExecutable picks the game's .exe (or native Linux executable if no .exe
// exists) out of an extracted tree, skipping redistributables, crash
// handlers, verification tools, and uninstallers.
func findExecutable(dir, title string) (string, error) {
	exe, _, _, err := findExecutableDetailed(dir, title)
	return exe, err
}

func findExecutableDetailed(dir, title string) (exePath, platform string, isInstaller bool, err error) {
	type cand struct {
		path  string
		score int64
		size  int64
		name  string
	}
	var exeCands []cand
	var linuxCands []cand
	titleWords := words(strings.ToLower(title))
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, werr error) error {
		if werr != nil || info == nil || info.IsDir() {
			return nil
		}
		if inSkippedExeDir(dir, path) {
			return nil
		}
		base := strings.ToLower(filepath.Base(path))
		if strings.HasSuffix(base, ".exe") {
			if isSkippedExeName(base) {
				return nil
			}
			exeCands = append(exeCands, cand{
				path:  path,
				score: scoreExecutableName(base, info.Size(), titleWords),
				size:  info.Size(),
				name:  base,
			})
			return nil
		}
		isLinux := strings.HasSuffix(base, ".appimage") ||
			strings.HasSuffix(base, ".x86_64") ||
			strings.HasSuffix(base, ".x86") ||
			strings.HasSuffix(base, ".sh") ||
			isELFFile(path)
		if isLinux {
			if strings.Contains(base, "crashhandler") || strings.Contains(base, "uninstall") {
				return nil
			}
			linuxCands = append(linuxCands, cand{
				path:  path,
				score: scoreExecutableName(base, info.Size(), titleWords),
				size:  info.Size(),
				name:  base,
			})
		}
		return nil
	})

	// Separate real game exes from repack installers (setup.exe / install*.exe).
	var realExes []cand
	for _, c := range exeCands {
		if !isInstallerExeName(c.name) {
			realExes = append(realExes, c)
		}
	}
	sortCands := func(cs []cand) {
		sort.Slice(cs, func(i, j int) bool {
			if cs[i].score != cs[j].score {
				return cs[i].score > cs[j].score
			}
			if cs[i].size != cs[j].size {
				return cs[i].size > cs[j].size
			}
			return cs[i].name < cs[j].name
		})
	}
	if len(realExes) > 0 {
		sortCands(realExes)
		return realExes[0].path, "Windows", false, nil
	}
	if len(linuxCands) > 0 {
		sortCands(linuxCands)
		return linuxCands[0].path, "Linux", false, nil
	}
	if inst := findGameInstaller(dir); inst != "" {
		return inst, "Windows", true, nil
	}
	if len(exeCands) > 0 {
		sortCands(exeCands)
		return exeCands[0].path, "Windows", isInstallerExeName(exeCands[0].name), nil
	}
	return "", "", false, fmt.Errorf("no executable found in %s", dir)
}

const bestCutoff = 1

func words(s string) []string {
	return strings.Fields(strings.NewReplacer("-", " ", "_", " ", ":", " ", ".", " ").Replace(s))
}

// Slug makes a filesystem-safe name from arbitrary text.
func Slug(s string) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}
