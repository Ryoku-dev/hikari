package sources

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"hikari/internal/archive"
	"hikari/internal/ryoget"
)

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
	Dir        string `json:"dir"`
	Executable string `json:"executable"`
	Extracted  bool   `json:"extracted"`
}

// DownloadParams controls which mirror of a DownloadOption is attempted.
type DownloadParams struct {
	MirrorURI   string // explicit mirror URI chosen by the user
	MirrorIndex int    // 0-based index into BuildMirrors, or -1 when unset
	Strict      bool   // when true and a mirror is explicitly chosen, try only that mirror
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

// DownloadWithOptions fetches the chosen option (or a single user-selected
// mirror) into dir/<slug>/, resolves supported public API hosters, rejects
// HTML interstitial pages, extracts archives, and returns the game executable.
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

	candidates, err := selectMirrorCandidates(mirrors, opt.Name, params)
	if err != nil {
		return Result{}, err
	}

	var files []string
	var errs []error
	client := &http.Client{}
	for _, m := range candidates {
		if m.Mode == ModeTorrent {
			f, derr := downloadMagnet(ctx, m.URI, dest, onProgress)
			if derr != nil {
				if ctx.Err() != nil {
					return Result{}, ctx.Err()
				}
				errs = append(errs, &MirrorError{URI: m.URI, Host: m.Host, Label: m.Label, Reason: derr.Error()})
				continue
			}
			files = []string{f}
			break
		}
		targetURL, headers, rerr := ResolveMirror(ctx, client, m.URI)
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
			continue
		}
		f, derr := downloadHTTPWithHeaders(ctx, targetURL, m.URI, m, headers, dest, onProgress)
		if derr != nil {
			if ctx.Err() != nil {
				return Result{}, ctx.Err()
			}
			errs = append(errs, derr)
			continue
		}
		if title, isHTML := htmlPageTitle(f); isHTML {
			_ = os.Remove(f)
			reason := "returned a web page instead of a game file (open in browser)"
			if title != "" {
				reason = fmt.Sprintf("web page (%s)", title)
			}
			errs = append(errs, &MirrorError{
				URI: m.URI, Host: m.Host, Label: m.Label,
				Reason: reason, BrowserURL: m.URI, IsHTML: true,
			})
			continue
		}
		files = []string{f}
		break
	}
	if len(files) == 0 {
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

	// Extract archives into their own subdirectory so the download root keeps
	// the original files alongside. Detect archive magic bytes too, since
	// hoster URLs often omit the file extension.
	var gameDir string
	extracted := false
	for _, f := range files {
		if IsArchive(f) || isArchiveMagic(f) {
			gameDir = filepath.Join(dest, "game")
			if err := os.MkdirAll(gameDir, 0o755); err != nil {
				return Result{}, err
			}
			if onProgress != nil {
				onProgress(Progress{Phase: "extract", Message: filepath.Base(f)})
			}
			if err := archive.Extract(ctx, f, gameDir); err != nil {
				return Result{}, fmt.Errorf("extracting %s: %w", filepath.Base(f), err)
			}
			extracted = true
		} else {
			gameDir = dest
		}
	}
	if gameDir == "" {
		gameDir = dest
	}

	exe, err := findExecutable(gameDir, game.Title)
	if err != nil {
		return Result{}, err
	}
	return Result{Dir: dest, Executable: exe, Extracted: extracted}, nil
}

var percentRe = regexp.MustCompile(`\((\d+(?:\.\d+)?)%\)`)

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
		if params.Strict {
			return []Mirror{mirrors[chosen]}, nil
		}
		out := make([]Mirror, 0, len(mirrors))
		out = append(out, mirrors[chosen])
		for i, m := range mirrors {
			if i != chosen {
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

func downloadHTTPWithHeaders(ctx context.Context, rawURL, origURL string, mirror Mirror, headers map[string]string, dest string, onProgress ProgressFunc) (string, error) {
	name := filepath.Base(strings.Split(rawURL, "?")[0])
	if name == "" || name == "/" || name == "." {
		name = "download"
	}
	target := filepath.Join(dest, name)
	part := target + ".part"

	var existing int64
	if st, err := os.Stat(part); err == nil {
		existing = st.Size()
	}

	if existing == 0 && len(headers) == 0 && ryoget.Available() {
		err := ryoget.DownloadFile(ctx, rawURL, target, 0, func(p ryoget.Progress) {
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
		if err == nil {
			if onProgress != nil {
				st, _ := os.Stat(target)
				var sz int64
				if st != nil {
					sz = st.Size()
				}
				onProgress(Progress{Phase: "download", Percent: 100, BytesDone: sz, BytesTotal: sz})
			}
			return target, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if existing > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", &MirrorError{
			URI: origURL, Host: mirror.Host, Label: mirror.Label,
			Reason: err.Error(), BrowserURL: origURL,
		}
	}
	defer resp.Body.Close()

	var total int64
	switch {
	case resp.StatusCode == http.StatusPartialContent:
		total = parseRangeTotal(resp.Header.Get("Content-Range"))
		if total == 0 {
			existing = 0
			_ = os.Truncate(part, 0)
		}
	case resp.StatusCode == http.StatusOK:
		existing = 0
		total = resp.ContentLength
	default:
		return "", &MirrorError{
			URI: origURL, Host: mirror.Host, Label: mirror.Label,
			Reason:     fmt.Sprintf("HTTP %d", resp.StatusCode),
			BrowserURL: origURL, StatusCode: resp.StatusCode,
		}
	}

	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return "", err
	}
	done := existing
	buf := make([]byte, 32*1024)
	tick := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				out.Close()
				return "", werr
			}
			done += int64(n)
			if onProgress != nil && time.Since(tick) >= 250*time.Millisecond {
				tick = time.Now()
				p := Progress{Phase: "download", BytesDone: done, BytesTotal: total}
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
			out.Close()
			return "", rerr
		}
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(part, target); err != nil {
		return "", err
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "download", Percent: 100, BytesDone: done, BytesTotal: total})
	}
	return target, nil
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

func downloadMagnet(ctx context.Context, magnet, dest string, onProgress ProgressFunc) (string, error) {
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
	}
	aria, err := exec.LookPath("aria2c")
	if err != nil {
		if _, terr := exec.LookPath("transmission-remote"); terr == nil {
			return downloadMagnetTransmission(ctx, magnet, dest, onProgress)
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
		"--console-log-level=warn",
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
	for sc.Scan() {
		line := sc.Text()
		if onProgress != nil {
			if m := percentRe.FindStringSubmatch(line); m != nil {
				var pct float64
				fmt.Sscanf(m[1], "%f", &pct)
				onProgress(Progress{Phase: "download", Percent: pct, Message: strings.TrimSpace(line)})
			}
		}
		// Track which file finished so we can return it.
		if strings.Contains(line, "Download completed") || strings.Contains(line, "Installation successful") {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return "", fmt.Errorf("aria2c failed: %w", err)
	}
	// Return the largest file in dest as the downloaded payload.
	lastFile = largestFile(dest)
	if lastFile == "" {
		return "", fmt.Errorf("aria2c finished but produced no files in %s", dest)
	}
	return lastFile, nil
}

func downloadMagnetTransmission(ctx context.Context, magnet, dest string, onProgress ProgressFunc) (string, error) {
	tr, err := exec.LookPath("transmission-remote")
	if err != nil {
		return "", fmt.Errorf("magnet downloads need transmission-remote installed")
	}
	add := exec.CommandContext(ctx, tr, "-a", magnet)
	add.Env = append(os.Environ(), "TRANSMISSION_DOWNLOAD_DIR="+dest)
	if out, err := add.CombinedOutput(); err != nil {
		return "", fmt.Errorf("transmission-remote add failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "download", Message: "torrent added to transmission"})
	}
	// Poll until the torrent is done.
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
		out, err := exec.CommandContext(ctx, tr, "-st").CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("transmission-remote status failed: %v", err)
		}
		if strings.Contains(string(out), "Seeding") || strings.Contains(string(out), "Idle") {
			break
		}
	}
	f := largestFile(dest)
	if f == "" {
		return "", fmt.Errorf("transmission finished but produced no files in %s", dest)
	}
	return f, nil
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

var archiveExts = []string{".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".xz", ".zst"}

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

// isArchiveMagic detects common archive formats by file header when a hoster
// download URL omits the file extension.
func isArchiveMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var head [8]byte
	n, _ := io.ReadFull(f, head[:])
	if n < 4 {
		return false
	}
	b := head[:n]
	switch {
	case b[0] == 'P' && b[1] == 'K' && (b[2] == 3 || b[2] == 5 || b[2] == 7): // zip
		return true
	case n >= 6 && b[0] == 0x37 && b[1] == 0x7a && b[2] == 0xbc && b[3] == 0xaf && b[4] == 0x27 && b[5] == 0x1c: // 7z
		return true
	case n >= 7 && b[0] == 'R' && b[1] == 'a' && b[2] == 'r' && b[3] == '!' && b[4] == 0x1a && b[5] == 0x07: // rar
		return true
	case b[0] == 0x1f && b[1] == 0x8b: // gzip
		return true
	case n >= 6 && b[0] == 0xfd && b[1] == '7' && b[2] == 'z' && b[3] == 'X' && b[4] == 'Z' && b[5] == 0x00: // xz
		return true
	case b[0] == 0x28 && b[1] == 0xb5 && b[2] == 0x2f && b[3] == 0xfd: // zstd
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

// findExecutable picks the game's .exe out of an extracted tree, skipping
// redistributable and installer helpers.
func findExecutable(dir, title string) (string, error) {
	type cand struct {
		path string
		size int64
		name string
	}
	var cands []cand
	titleWords := words(strings.ToLower(title))
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(path), ".exe") {
			return nil
		}
		rel := strings.ToLower(strings.TrimPrefix(path, dir))
		skipped := false
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if skipExeDirs[part] || skipExeDirs[strings.Trim(part, "_-")] {
				skipped = true
				break
			}
		}
		if skipped {
			return nil
		}
		base := strings.ToLower(filepath.Base(path))
		score := int64(0)
		if info.Size() > bestCutoff {
			score += info.Size() / (1 << 20)
		}
		for _, w := range titleWords {
			if len(w) > 2 && strings.Contains(base, w) {
				score += 1 << 20
				break
			}
		}
		cands = append(cands, cand{path: path, size: info.Size(), name: base})
		return nil
	})
	if len(cands) == 0 {
		return "", fmt.Errorf("no .exe found in %s", dir)
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].size != cands[j].size {
			return cands[i].size > cands[j].size
		}
		return cands[i].name < cands[j].name
	})
	return cands[0].path, nil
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
