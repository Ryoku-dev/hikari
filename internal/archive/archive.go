package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// maxArchiveEntryBytes bounds how much of one member is written. A variable
// rather than a constant so the truncation guard can be tested cheaply.
var maxArchiveEntryBytes int64 = 512 << 20

const (
	maxArchiveExtractionPasses = 2
	maxDiagBytes               = 1000
	maxLineBufBytes            = 4096
)

var (
	errPasswordRequired = errors.New("archive requires a password (or password was incorrect)")
	progressRe          = regexp.MustCompile(`^\s*(\d{1,3}(?:\.\d+)?)%(?:\s|$)`)
)

// ExtractOptions configures extraction behavior, including optional archive
// passwords and monotonic percentage progress callbacks (0..100).
type ExtractOptions struct {
	Password   string
	OnProgress func(percent float64)
}

func Extract(ctx context.Context, archive, dest string) error {
	return ExtractWithOptions(ctx, archive, dest, ExtractOptions{})
}

// ExtractWithOptions extracts archivePath into dest using 7zz/7z when available
// (with -p and -bsp1 progress parsing), falling back to stdlib zip, gzip/tar,
// unrar, or tar when 7z is missing or hits an unsupported RAR codec. At most
// two extraction passes run so nested archives (such as .tar.gz or an outer
// archive containing a lone .zip/.7z/.rar/.tar/.iso) unpack transparently.
func ExtractWithOptions(ctx context.Context, archivePath, dest string, opts ExtractOptions) error {
	opts.OnProgress = newMonotonicProgress(opts.OnProgress)

	if err := extractSinglePass(ctx, archivePath, dest, opts); err != nil {
		return err
	}
	if maxArchiveExtractionPasses < 2 {
		return nil
	}
	inner, err := loneNestedArchive(dest)
	if err != nil || inner == "" {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractSinglePass(ctx, inner, stage, opts); err != nil {
		_ = os.Remove(inner)
		if errors.Is(err, errPasswordRequired) {
			return err
		}
		return fmt.Errorf("extracting nested archive %s: %w", filepath.Base(inner), err)
	}
	if err := os.Remove(inner); err != nil {
		return err
	}
	return merge(stage, dest)
}

func extractSinglePass(ctx context.Context, archivePath, dest string, opts ExtractOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if bin := findBin("7zz", "7z"); bin != "" {
		err := run7z(ctx, bin, archivePath, dest, opts)
		if err == nil {
			return nil
		}
		if errors.Is(err, errPasswordRequired) {
			return err
		}
		if strings.EqualFold(filepath.Ext(archivePath), ".rar") && isUnsupportedRARError(err.Error()) {
			if unrarBin := findBin("unrar"); unrarBin != "" {
				return extractUnrar(ctx, unrarBin, archivePath, dest, opts)
			}
		}
		return err
	}

	lower := strings.ToLower(archivePath)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return extractZip(ctx, archivePath, dest, opts)
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return ExtractTgz(archivePath, dest)
	case strings.HasSuffix(lower, ".rar"):
		if unrarBin := findBin("unrar"); unrarBin != "" {
			return extractUnrar(ctx, unrarBin, archivePath, dest, opts)
		}
		return fmt.Errorf("7z or unrar not found; install 7zip or unrar so %s can be extracted", filepath.Base(archivePath))
	case strings.HasSuffix(lower, ".tar"),
		strings.HasSuffix(lower, ".tar.xz"),
		strings.HasSuffix(lower, ".tar.bz2"),
		strings.HasSuffix(lower, ".tar.zst"):
		if tarBin := findBin("tar"); tarBin != "" {
			return extractTar(ctx, tarBin, archivePath, dest)
		}
		return fmt.Errorf("7z or tar not found; install 7zip or tar so %s can be extracted", filepath.Base(archivePath))
	default:
		return fmt.Errorf("7z not found; install 7zip so release archives can be extracted")
	}
}

func findBin(names ...string) string {
	for _, cand := range names {
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
	}
	return ""
}

func merge(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		target := filepath.Join(dst, e.Name())
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(src, e.Name()), target); err != nil {
			return err
		}
	}
	return nil
}

func run7z(ctx context.Context, bin, archive, dest string, opts ExtractOptions) error {
	args := []string{"x", "-y", "-bsp1", "-p" + opts.Password, "-o" + dest, "--", archive}
	cmd := exec.CommandContext(ctx, bin, args...)
	state := newDiagState(opts.OnProgress)
	stdout := &diagStream{state: state}
	stderr := &diagStream{state: state}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	stdout.flush()
	stderr.flush()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if state.sawPasswordErr() {
			return errPasswordRequired
		}
		return fmt.Errorf("7z extraction failed: %s", state.tailString())
	}
	return nil
}

func extractUnrar(ctx context.Context, bin, archive, dest string, opts ExtractOptions) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	pwArg := "-p-"
	if opts.Password != "" {
		pwArg = "-p" + opts.Password
	}
	destArg := dest
	if !strings.HasSuffix(destArg, string(filepath.Separator)) {
		destArg += string(filepath.Separator)
	}
	cmd := exec.CommandContext(ctx, bin, "x", "-o+", "-y", pwArg, "--", archive, destArg)
	state := newDiagState(opts.OnProgress)
	stdout := &diagStream{state: state}
	stderr := &diagStream{state: state}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	stdout.flush()
	stderr.flush()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if state.sawPasswordErr() {
			return errPasswordRequired
		}
		return fmt.Errorf("unrar extraction failed: %s", state.tailString())
	}
	return nil
}

func extractTar(ctx context.Context, bin, archive, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, bin, "-xf", archive, "-C", dest).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("tar extraction failed: %s", trimTail(string(out), maxDiagBytes))
	}
	return nil
}

func extractZip(ctx context.Context, archivePath, dest string, opts ExtractOptions) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	realDest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer zr.Close()

	var totalBytes uint64
	for _, f := range zr.File {
		if !f.FileInfo().IsDir() {
			totalBytes += f.UncompressedSize64
		}
	}
	var doneBytes uint64
	for i, f := range zr.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.Flags&0x1 != 0 {
			return errPasswordRequired
		}
		clean := filepath.Clean(f.Name)
		if filepath.IsAbs(f.Name) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return fmt.Errorf("archive entry %s escapes destination", f.Name)
		}
		target := filepath.Join(realDest, clean)
		if !isWithin(realDest, target) {
			return fmt.Errorf("archive entry %s escapes destination", f.Name)
		}
		if err := checkNoSymlinkEscape(realDest, filepath.Dir(target)); err != nil {
			return fmt.Errorf("archive entry %s escapes destination: %w", f.Name, err)
		}

		mode := f.Mode()
		switch {
		case f.FileInfo().IsDir():
			if err := checkNoSymlinkEscape(realDest, target); err != nil {
				return fmt.Errorf("archive directory %s escapes destination: %w", f.Name, err)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case mode&os.ModeSymlink != 0:
			rc, err := f.Open()
			if err != nil {
				return err
			}
			rawLink, err := io.ReadAll(io.LimitReader(rc, maxLineBufBytes+1))
			rc.Close()
			if err != nil {
				return err
			}
			if len(rawLink) > maxLineBufBytes {
				return fmt.Errorf("archive symlink %s target exceeds limit", f.Name)
			}
			linkname := string(rawLink)
			if filepath.IsAbs(linkname) {
				return fmt.Errorf("archive symlink %s points to absolute path %q", f.Name, linkname)
			}
			realParent, err := resolveExistingPrefix(filepath.Dir(target))
			if err != nil || !isWithin(realDest, realParent) {
				return fmt.Errorf("archive symlink %s parent escapes destination", f.Name)
			}
			resolved := filepath.Clean(filepath.Join(realParent, linkname))
			if !isWithin(realDest, resolved) {
				return fmt.Errorf("archive symlink %s escapes destination via %q", f.Name, linkname)
			}
			if finalResolved, err := resolveExistingPrefix(resolved); err == nil && !isWithin(realDest, finalResolved) {
				return fmt.Errorf("archive symlink %s escapes destination via chained symlink %q", f.Name, linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(linkname, target); err != nil {
				return err
			}
		default:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := checkNoSymlinkEscape(realDest, filepath.Dir(target)); err != nil {
				return fmt.Errorf("archive entry %s escapes destination: %w", f.Name, err)
			}
			if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(target); err != nil {
					return err
				}
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				rc.Close()
				return err
			}
			perm := mode.Perm()
			if perm == 0 {
				perm = 0o644
			}
			if err := out.Chmod(perm); err != nil {
				out.Close()
				rc.Close()
				_ = os.Remove(target)
				return err
			}
			n, err := io.Copy(out, io.LimitReader(rc, maxArchiveEntryBytes+1))
			rc.Close()
			if err != nil {
				out.Close()
				_ = os.Remove(target)
				return err
			}
			if n > maxArchiveEntryBytes {
				out.Close()
				_ = os.Remove(target)
				return fmt.Errorf("archive entry %s exceeds max size %d bytes", f.Name, maxArchiveEntryBytes)
			}
			if err := out.Close(); err != nil {
				_ = os.Remove(target)
				return err
			}
			doneBytes += uint64(n)
		}

		if opts.OnProgress != nil {
			var pct float64
			if totalBytes > 0 {
				pct = 100 * float64(doneBytes) / float64(totalBytes)
			} else if len(zr.File) > 0 {
				pct = 100 * float64(i+1) / float64(len(zr.File))
			}
			opts.OnProgress(pct)
		}
	}
	if opts.OnProgress != nil {
		opts.OnProgress(100)
	}
	return nil
}

func newMonotonicProgress(fn func(float64)) func(float64) {
	if fn == nil {
		return nil
	}
	var (
		mu      sync.Mutex
		last    = -1.0
		emitted bool
	)
	return func(pct float64) {
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		mu.Lock()
		if pct <= last || (emitted && pct < 100 && pct-last < 1) {
			mu.Unlock()
			return
		}
		last = pct
		emitted = true
		mu.Unlock()
		fn(pct)
	}
}

type diagState struct {
	mu          sync.Mutex
	tail        []byte
	passwordErr bool
	onProgress  func(float64)
}

func newDiagState(onProgress func(float64)) *diagState {
	return &diagState{onProgress: onProgress}
}

func (d *diagState) appendTail(p []byte) {
	const keep = maxDiagBytes * 2
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tail = append(d.tail, p...)
	if len(d.tail) > keep {
		d.tail = append(d.tail[:0], d.tail[len(d.tail)-keep:]...)
	}
}

func (d *diagState) processLine(line string) {
	if line == "" {
		return
	}
	if isPasswordErrorText(line) {
		d.mu.Lock()
		d.passwordErr = true
		d.mu.Unlock()
	}
	if d.onProgress != nil {
		if m := progressRe.FindStringSubmatch(line); len(m) == 2 {
			if pct, err := strconv.ParseFloat(m[1], 64); err == nil {
				d.onProgress(pct)
			}
		}
	}
}

func (d *diagState) sawPasswordErr() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.passwordErr
}

func (d *diagState) tailString() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return trimTail(string(d.tail), maxDiagBytes)
}

type diagStream struct {
	state *diagState
	buf   []byte
}

func (s *diagStream) Write(p []byte) (int, error) {
	s.state.appendTail(p)
	for _, b := range p {
		if b == '\r' || b == '\n' || b == '\x08' {
			s.flush()
			continue
		}
		if len(s.buf) < maxLineBufBytes {
			s.buf = append(s.buf, b)
		}
	}
	return len(p), nil
}

func (s *diagStream) flush() {
	if len(s.buf) == 0 {
		return
	}
	line := string(s.buf)
	s.buf = s.buf[:0]
	s.state.processLine(line)
}

func isPasswordErrorText(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "wrong password") ||
		strings.Contains(lower, "incorrect password") ||
		strings.Contains(lower, "password is incorrect") ||
		strings.Contains(lower, "password is required") ||
		strings.Contains(lower, "can not open encrypted archive") ||
		strings.Contains(lower, "cannot open encrypted archive") ||
		strings.Contains(lower, "data error in encrypted file")
}

func isUnsupportedRARError(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "unsupported method") ||
		strings.Contains(lower, "unknown method") ||
		strings.Contains(lower, "unsupported archive") ||
		strings.Contains(lower, "unavailable") ||
		strings.Contains(lower, "can not open the file as [rar]") ||
		strings.Contains(lower, "cannot open the file as [rar]") ||
		strings.Contains(lower, "can not open the file as archive") ||
		strings.Contains(lower, "cannot open the file as archive") ||
		strings.Contains(lower, "is not archive")
}

func trimTail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}

func loneTar(dest string) (string, error) {
	file, err := loneRootFile(dest)
	if err != nil || file == "" {
		return "", err
	}
	if !isUstarFile(file) {
		return "", nil
	}
	return file, nil
}

func loneNestedArchive(dest string) (string, error) {
	file, err := loneRootFile(dest)
	if err != nil || file == "" {
		return "", err
	}
	if isUstarFile(file) || isNestedArchiveExt(file) {
		return file, nil
	}
	return "", nil
}

func loneRootFile(dest string) (string, error) {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return "", err
	}
	var file string
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			return "", nil
		}
		if file != "" {
			return "", nil
		}
		file = filepath.Join(dest, e.Name())
	}
	return file, nil
}

func isUstarFile(file string) bool {
	f, err := os.Open(file)
	if err != nil {
		return false
	}
	defer f.Close()
	magic := make([]byte, 262)
	if _, err := io.ReadFull(f, magic); err != nil {
		return false
	}
	return string(magic[257:262]) == "ustar"
}

func isNestedArchiveExt(file string) bool {
	switch strings.ToLower(filepath.Ext(file)) {
	case ".zip", ".7z", ".rar", ".tar", ".iso":
		return true
	default:
		return false
	}
}

func ExtractTgz(archiveFile, dest string) error {
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	realDest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		return err
	}
	f, err := os.Open(archiveFile)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(realDest, filepath.Clean("/"+hdr.Name))
		if !isWithin(realDest, target) {
			return fmt.Errorf("archive entry %s escapes destination", hdr.Name)
		}
		if err := checkNoSymlinkEscape(realDest, filepath.Dir(target)); err != nil {
			return fmt.Errorf("archive entry %s escapes destination: %w", hdr.Name, err)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := checkNoSymlinkEscape(realDest, target); err != nil {
				return fmt.Errorf("archive directory %s escapes destination: %w", hdr.Name, err)
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := checkNoSymlinkEscape(realDest, filepath.Dir(target)); err != nil {
				return fmt.Errorf("archive entry %s escapes destination: %w", hdr.Name, err)
			}
			if fi, lerr := os.Lstat(target); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
				if err := os.Remove(target); err != nil {
					return err
				}
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			if err := out.Chmod(mode); err != nil {
				out.Close()
				_ = os.Remove(target)
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, maxArchiveEntryBytes))
			if err != nil {
				out.Close()
				_ = os.Remove(target)
				return err
			}
			if n != hdr.Size {
				out.Close()
				_ = os.Remove(target)
				return fmt.Errorf("archive entry %s was truncated: got %d bytes, want %d", hdr.Name, n, hdr.Size)
			}
			if err := out.Close(); err != nil {
				_ = os.Remove(target)
				return err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(hdr.Linkname) {
				return fmt.Errorf("archive symlink %s points to absolute path %q", hdr.Name, hdr.Linkname)
			}
			realParent, err := resolveExistingPrefix(filepath.Dir(target))
			if err != nil || !isWithin(realDest, realParent) {
				return fmt.Errorf("archive symlink %s parent escapes destination", hdr.Name)
			}
			resolved := filepath.Clean(filepath.Join(realParent, hdr.Linkname))
			if !isWithin(realDest, resolved) {
				return fmt.Errorf("archive symlink %s escapes destination via %q", hdr.Name, hdr.Linkname)
			}
			if finalResolved, err := resolveExistingPrefix(resolved); err == nil && !isWithin(realDest, finalResolved) {
				return fmt.Errorf("archive symlink %s escapes destination via chained symlink %q", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeLink:
			if filepath.IsAbs(hdr.Linkname) {
				return fmt.Errorf("archive hardlink %s points to absolute path %q", hdr.Name, hdr.Linkname)
			}
			cleanLink := filepath.Clean(hdr.Linkname)
			if cleanLink == ".." || strings.HasPrefix(cleanLink, ".."+string(filepath.Separator)) {
				return fmt.Errorf("archive hardlink %s escapes destination via %q", hdr.Name, hdr.Linkname)
			}
			linkTarget := filepath.Join(realDest, cleanLink)
			if !isWithin(realDest, linkTarget) {
				return fmt.Errorf("archive hardlink %s escapes destination via %q", hdr.Name, hdr.Linkname)
			}
			if err := checkNoSymlinkEscape(realDest, linkTarget); err != nil {
				return fmt.Errorf("archive hardlink %s escapes destination via %q: %w", hdr.Name, hdr.Linkname, err)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Link(linkTarget, target); err != nil {
				return err
			}
		}
	}
}

// resolveExistingPrefix resolves symlinks in the deepest existing prefix of p
// and reattaches the remaining non-existent suffix cleanly.
func resolveExistingPrefix(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	cur := abs
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func checkNoSymlinkEscape(realDest, path string) error {
	resolved, err := resolveExistingPrefix(path)
	if err != nil {
		return err
	}
	if !isWithin(realDest, resolved) {
		return fmt.Errorf("resolved path %q is outside %q", resolved, realDest)
	}
	return nil
}

func isWithin(base, target string) bool {
	absBase, err := filepath.Abs(base)
	if err != nil {
		return false
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
