// Package ryoget delegates HTTP/HTTPS and magnet downloads to Ryoku's ryoget
// CLI download manager when it is installed, while leaving verification and
// fallback HTTP handling to each caller.
package ryoget

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Progress reports one polled snapshot from ryoget.
type Progress struct {
	ID      string  `json:"id"`
	State   string  `json:"state"`
	Done    int64   `json:"done"`
	Total   int64   `json:"total"`
	Speed   int64   `json:"speed"`
	ETA     int64   `json:"eta"`
	Percent float64 `json:"percent"`
}

// ProgressFunc receives polled progress snapshots from ryoget.
type ProgressFunc func(Progress)

// Result describes a finished ryoget download.
type Result struct {
	ID   string
	Path string
	Size int64
}

type itemFile struct {
	Size int64 `json:"size"`
	Done int64 `json:"done"`
}

type item struct {
	ID    string          `json:"id"`
	URL   string          `json:"url"`
	Name  string          `json:"name"`
	Dir   string          `json:"dir"`
	Path  string          `json:"path"`
	Size  int64           `json:"size"`
	Done  int64           `json:"done"`
	Speed int64           `json:"speed"`
	ETA   int64           `json:"eta"`
	State string          `json:"state"`
	Error json.RawMessage `json:"error"`
	Files []itemFile      `json:"files"`
}

type errObj struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

var (
	pollInterval    = 1 * time.Second
	cleanupWait     = 3 * time.Second
	maxMissingPolls = 15
	maxListErrors   = 10
)

// Binary returns the ryoget executable to use, or "" if unavailable or disabled
// via HIKARI_RYOGET=0/off/false/no.
func Binary() string {
	override := strings.TrimSpace(os.Getenv("HIKARI_RYOGET"))
	switch strings.ToLower(override) {
	case "0", "false", "off", "no":
		return ""
	}
	if override != "" && override != "1" && strings.ToLower(override) != "true" {
		if st, err := os.Stat(override); err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0 {
			return override
		}
		return ""
	}
	p, err := exec.LookPath("ryoget")
	if err != nil {
		return ""
	}
	return p
}

// Available reports whether ryoget is installed and not disabled.
func Available() bool {
	return Binary() != ""
}

// ShouldUse reports whether an HTTP downloader with client should try ryoget.
// Callers injecting a custom http.RoundTripper (tests) bypass ryoget so they
// never escape to a host daemon.
func ShouldUse(client *http.Client) bool {
	if client != nil && client.Transport != nil {
		return false
	}
	return Available()
}

// DownloadFile downloads an HTTP/HTTPS URL via ryoget into a private temp
// directory inside filepath.Dir(dest) and moves the resulting file to dest.
// maxBytes > 0 rejects oversized files before moving them into place.
func DownloadFile(ctx context.Context, rawURL, dest string, maxBytes int64, onProgress func(Progress)) error {
	if !isHTTPURL(rawURL) {
		return fmt.Errorf("ryoget: unsupported url scheme in %q", rawURL)
	}
	destDir := filepath.Dir(dest)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}
	workDir, err := os.MkdirTemp(destDir, ".ryoget-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)

	res, err := DownloadToDir(ctx, rawURL, workDir, onProgress)
	if err != nil {
		return err
	}
	st, err := os.Stat(res.Path)
	if err != nil {
		return fmt.Errorf("ryoget: output file missing: %w", err)
	}
	if maxBytes > 0 && st.Size() > maxBytes {
		return fmt.Errorf("ryoget: file exceeds %d bytes (%d)", maxBytes, st.Size())
	}
	// Try atomic rename first (same parent dir), fall back to copy.
	if err := os.Rename(res.Path, dest); err == nil {
		return nil
	}
	return copyFile(res.Path, dest)
}

// DownloadFileKeepName downloads an HTTP/HTTPS URL via ryoget into a private
// work directory inside dir, preserves the resolved filename and extension
// returned by ryoget (falling back to fallbackName only when the resolved name
// is empty or extensionless), moves it into dir, and removes the work directory.
func DownloadFileKeepName(ctx context.Context, rawURL, dir, fallbackName string, onProgress ProgressFunc) (Result, error) {
	if !isHTTPURL(rawURL) {
		return Result{}, fmt.Errorf("ryoget: unsupported url scheme in %q", rawURL)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, err
	}
	workDir, err := os.MkdirTemp(dir, ".ryoget-*")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(workDir)

	res, err := DownloadToDir(ctx, rawURL, workDir, onProgress)
	if err != nil {
		return Result{}, err
	}
	st, err := os.Stat(res.Path)
	if err != nil {
		return Result{}, fmt.Errorf("ryoget: output file missing: %w", err)
	}

	name := sanitizeFilename(filepath.Base(res.Path))
	if name == "" || filepath.Ext(name) == "" {
		if fb := sanitizeFilename(fallbackName); fb != "" {
			name = fb
		}
	}
	if name == "" {
		return Result{}, fmt.Errorf("ryoget: could not determine output filename for %q", rawURL)
	}
	dest := filepath.Join(dir, name)
	if !withinDir(dest, dir) {
		return Result{}, fmt.Errorf("ryoget: destination path %q escaped %q", dest, dir)
	}
	if err := os.Rename(res.Path, dest); err != nil {
		if err := copyFile(res.Path, dest); err != nil {
			return Result{}, err
		}
	}
	sz := res.Size
	if sz == 0 {
		sz = st.Size()
	}
	return Result{ID: res.ID, Path: dest, Size: sz}, nil
}

// DownloadToDir downloads an HTTP/HTTPS URL or magnet link into dir via ryoget
// and waits until it finishes (or starts seeding for torrents). It cancels and
// removes the queue entry if ctx is cancelled, and removes finished entries so
// callers own the file lifecycle cleanly.
func DownloadToDir(ctx context.Context, rawURL, dir string, onProgress func(Progress)) (Result, error) {
	bin := Binary()
	if bin == "" {
		return Result{}, fmt.Errorf("ryoget is not available")
	}
	if !isHTTPURL(rawURL) && !strings.HasPrefix(strings.ToLower(rawURL), "magnet:") {
		return Result{}, fmt.Errorf("ryoget: unsupported url %q", rawURL)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Result{}, err
	}

	id, err := add(ctx, bin, rawURL, dir)
	if err != nil {
		return Result{}, err
	}
	removed := false
	cleanup := func(cancel bool) {
		if removed {
			return
		}
		removed = true
		cctx, cancelFn := context.WithTimeout(context.Background(), cleanupWait)
		defer cancelFn()
		if cancel {
			_ = runCmd(cctx, bin, "cancel", id)
		}
		_ = runCmd(cctx, bin, "remove", id)
	}
	defer func() {
		if !removed {
			cleanup(false)
		}
	}()

	var lastDone int64 = -1
	var lastState string
	missingPolls := 0
	listErrors := 0
	isMagnet := strings.HasPrefix(strings.ToLower(rawURL), "magnet:")

	for {
		it, found, err := findItem(ctx, bin, id)
		if err != nil {
			if ctx.Err() != nil {
				cleanup(true)
				return Result{}, ctx.Err()
			}
			listErrors++
			if listErrors >= maxListErrors {
				cleanup(true)
				return Result{}, err
			}
			select {
			case <-ctx.Done():
				cleanup(true)
				return Result{}, ctx.Err()
			case <-time.After(pollInterval):
			}
			continue
		}
		listErrors = 0
		if !found {
			missingPolls++
			if missingPolls >= maxMissingPolls {
				cleanup(false)
				return Result{}, fmt.Errorf("ryoget: download %s disappeared from queue", id)
			}
		} else {
			missingPolls = 0
			done, total := itemTotals(it)
			pct := 0.0
			if total > 0 {
				pct = 100 * float64(done) / float64(total)
				if pct > 100 {
					pct = 100
				}
			}
			if onProgress != nil && (done != lastDone || it.State != lastState) {
				lastDone = done
				lastState = it.State
				onProgress(Progress{
					ID:      id,
					State:   it.State,
					Done:    done,
					Total:   total,
					Speed:   it.Speed,
					ETA:     it.ETA,
					Percent: pct,
				})
			}

			switch strings.ToLower(it.State) {
			case "done", "seeding":
				if isMagnet && strings.ToLower(it.State) == "seeding" {
					cleanup(true)
				} else {
					cleanup(false)
				}
				outPath := it.Path
				if outPath == "" && it.Name != "" {
					outPath = filepath.Join(dir, it.Name)
				}
				if outPath != "" {
					if !withinDir(outPath, dir) {
						return Result{}, fmt.Errorf("ryoget: output path %q escaped %q", outPath, dir)
					}
					if st, err := os.Stat(outPath); err == nil && !st.IsDir() {
						sz := total
						if sz == 0 {
							sz = st.Size()
						}
						return Result{ID: id, Path: outPath, Size: sz}, nil
					}
				}
				// Fallback for multi-file torrents where path points to the folder or is empty.
				if best := largestFile(dir); best != "" {
					st, _ := os.Stat(best)
					sz := total
					if st != nil && sz == 0 {
						sz = st.Size()
					}
					return Result{ID: id, Path: best, Size: sz}, nil
				}
				return Result{}, fmt.Errorf("ryoget finished %s but produced no file in %s", id, dir)
			case "error", "failed", "canceled", "cancelled", "stopped":
				cleanup(false)
				msg := formatError(it.Error)
				if msg == "" {
					msg = it.State
				}
				return Result{}, fmt.Errorf("ryoget: %s", msg)
			}
		}

		select {
		case <-ctx.Done():
			cleanup(true)
			return Result{}, ctx.Err()
		case <-time.After(pollInterval):
		}
	}
}

func add(ctx context.Context, bin, rawURL, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, bin, "add", rawURL, "--dir", dir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg != "" {
			return "", fmt.Errorf("ryoget add failed: %w: %s", err, msg)
		}
		return "", fmt.Errorf("ryoget add failed: %w", err)
	}
	id := parseAddID(stdout.String())
	if id == "" {
		return "", fmt.Errorf("ryoget add returned no download id")
	}
	return id, nil
}

// parseAddID accepts both JSON output ({"id": "..."}) and ryoget's plain-text
// tab-separated output ("<id>\t<name>").
func parseAddID(output string) string {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil && strings.TrimSpace(obj.ID) != "" {
			return strings.TrimSpace(obj.ID)
		}
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func itemTotals(it item) (done, total int64) {
	done, total = it.Done, it.Size
	if total == 0 && len(it.Files) > 0 {
		var sumSize, sumDone int64
		for _, f := range it.Files {
			if f.Size > 0 {
				sumSize += f.Size
			}
			if f.Done > 0 {
				sumDone += f.Done
			}
		}
		total = sumSize
		if done == 0 {
			done = sumDone
		}
	}
	return done, total
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	// Replace path separators and control characters so the file stays a single
	// segment inside the destination directory.
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case r == '/' || r == '\\':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	clean := strings.Trim(b.String(), " .")
	if clean == "" || clean == "." || clean == ".." {
		return ""
	}
	return clean
}

func findItem(ctx context.Context, bin, id string) (item, bool, error) {
	cmd := exec.CommandContext(ctx, bin, "list", "--json")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return item{}, false, fmt.Errorf("ryoget list failed: %w: %s", err, msg)
		}
		return item{}, false, fmt.Errorf("ryoget list failed: %w", err)
	}
	var list []item
	if err := json.Unmarshal(stdout.Bytes(), &list); err != nil {
		return item{}, false, fmt.Errorf("ryoget list invalid json: %w", err)
	}
	for _, it := range list {
		if it.ID == id {
			return it, true, nil
		}
	}
	return item{}, false, nil
}

func runCmd(ctx context.Context, bin string, args ...string) error {
	return exec.CommandContext(ctx, bin, args...).Run()
}

func isHTTPURL(rawURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func formatError(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var obj errObj
	if err := json.Unmarshal(raw, &obj); err == nil {
		if obj.Message != "" {
			return obj.Message
		}
		if obj.Code != "" {
			return obj.Code
		}
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return trimmed
}

func withinDir(path, dir string) bool {
	absDir, err := evalExistingPath(dir)
	if err != nil {
		return false
	}
	absPath, err := evalExistingPath(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func evalExistingPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := abs
	var tail []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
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

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0o644)
	if st, err := in.Stat(); err == nil {
		mode = (st.Mode() & 0o777) | 0o644
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}
