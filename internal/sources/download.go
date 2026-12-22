package sources

import (
	"bufio"
	"context"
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
)

// Progress is one progress update while downloading or extracting a game.
type Progress struct {
	Phase      string  `json:"phase"` // download, extract, install
	Percent    float64 `json:"percent"`
	BytesDone  int64   `json:"bytes_done"`
	BytesTotal int64   `json:"bytes_total"`
	Message    string  `json:"message,omitempty"`
}

type ProgressFunc func(Progress)

// Result is what a finished download produced.
type Result struct {
	Dir        string `json:"dir"`
	Executable string `json:"executable"`
	Extracted  bool   `json:"extracted"`
}

// Download fetches the chosen option's files into dir/<slug>/, extracts them
// when they are an archive, and returns the path of the game's executable.
func Download(ctx context.Context, downloadDir string, game Game, opt DownloadOption, onProgress ProgressFunc) (Result, error) {
	if len(opt.URIs) == 0 {
		return Result{}, fmt.Errorf("download option %q has no uris", opt.Name)
	}
	slug := Slug(game.ID + "-" + game.Title)
	if slug == "" {
		slug = "download"
	}
	dest := filepath.Join(downloadDir, slug)
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return Result{}, err
	}

	httpURI, magnetURI := "", ""
	for _, u := range opt.URIs {
		switch {
		case strings.HasPrefix(strings.ToLower(u), "magnet:"):
			if magnetURI == "" {
				magnetURI = u
			}
		case strings.HasPrefix(strings.ToLower(u), "http://"), strings.HasPrefix(strings.ToLower(u), "https://"):
			if httpURI == "" {
				httpURI = u
			}
		}
	}

	var files []string
	switch {
	case httpURI != "":
		f, err := downloadHTTP(ctx, httpURI, dest, onProgress)
		if err != nil {
			return Result{}, err
		}
		files = []string{f}
	case magnetURI != "":
		f, err := downloadMagnet(ctx, magnetURI, dest, onProgress)
		if err != nil {
			return Result{}, err
		}
		files = []string{f}
	default:
		return Result{}, fmt.Errorf("no http or magnet uri in option %q", opt.Name)
	}

	// Extract archives into their own subdirectory so the download root keeps
	// the original files alongside.
	var gameDir string
	extracted := false
	for _, f := range files {
		if IsArchive(f) {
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

func downloadHTTP(ctx context.Context, rawURL, dest string, onProgress ProgressFunc) (string, error) {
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

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	if existing > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existing))
	}
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", rawURL, err)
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
		return "", fmt.Errorf("downloading %s: status %d", rawURL, resp.StatusCode)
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
