package art

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound marks an image the host says does not exist, as opposed to a
// network or server failure that may clear on retry.
var ErrNotFound = errors.New("artwork not found")

type Getter interface {
	Do(req *http.Request) (resp *http.Response, err error)
}

type cacheEntry struct {
	path     string
	size     int64
	modTime  time.Time
	verified bool // scaled file already decoded once cleanly
}

type Cache struct {
	dir           string
	client        Getter
	maxImageBytes int64
	maxTotalBytes int64

	mu          sync.Mutex
	indexLoaded bool
	index       map[string]cacheEntry
	narrow      map[string]map[int]bool // path -> widths where source is already <= width
	totalBytes  int64
}

const (
	DefaultMaxImage = 5 << 20
	DefaultMaxTotal = 512 << 20
)

func New(dir string) *Cache {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A page of covers downloads in parallel; keep enough connections to the
	// image hosts that requests do not queue behind each other.
	transport.MaxIdleConns = 128
	transport.MaxIdleConnsPerHost = 64
	transport.MaxConnsPerHost = 96
	return &Cache{
		dir:           dir,
		client:        &http.Client{Timeout: 30 * time.Second, Transport: transport},
		maxImageBytes: DefaultMaxImage,
		maxTotalBytes: DefaultMaxTotal,
	}
}

func NewWithGetter(dir string, g Getter) *Cache {
	c := New(dir)
	c.client = g
	return c
}

func (c *Cache) PathFor(url string) string {
	if url == "" || !(strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
		return ""
	}
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:16])+extOf(url))
}

func (c *Cache) ensureIndexLocked() {
	if c.indexLoaded {
		return
	}
	c.indexLoaded = true
	c.index = map[string]cacheEntry{}
	c.totalBytes = 0
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".fetch-") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		p := filepath.Join(c.dir, e.Name())
		c.index[p] = cacheEntry{
			path:    p,
			size:    info.Size(),
			modTime: info.ModTime(),
		}
		c.totalBytes += info.Size()
	}
}

func (c *Cache) recordLocked(path string, size int64, modTime time.Time, verified bool) {
	c.ensureIndexLocked()
	if prev, ok := c.index[path]; ok {
		c.totalBytes -= prev.size
	}
	c.index[path] = cacheEntry{
		path:     path,
		size:     size,
		modTime:  modTime,
		verified: verified,
	}
	c.totalBytes += size
}

func (c *Cache) recordPath(path string, size int64, modTime time.Time, verified bool) {
	c.mu.Lock()
	c.recordLocked(path, size, modTime, verified)
	c.mu.Unlock()
}

func (c *Cache) hasPath(path string) bool {
	if path == "" {
		return false
	}
	c.mu.Lock()
	c.ensureIndexLocked()
	_, ok := c.index[path]
	c.mu.Unlock()
	return ok
}

// HasPath reports whether a cached file path is present in the in-memory index
// without issuing an os.Stat syscall on warm lookups.
func (c *Cache) HasPath(path string) bool {
	return c.hasPath(path)
}

// LocalPath returns the cached path for a remote URL if it is in the index,
// or "" if missing, without issuing an os.Stat syscall on warm lookups.
func (c *Cache) LocalPath(url string) string {
	p := c.PathFor(url)
	if p == "" || !c.hasPath(p) {
		return ""
	}
	return p
}

// LocalFilePath returns the cache path for a local source image if it has
// already been seeded into the cache index, avoiding os.Stat/os.Open.
func (c *Cache) LocalFilePath(source string) string {
	if source == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(source))
	p := filepath.Join(c.dir, hex.EncodeToString(sum[:16])+extOf(source))
	if !c.hasPath(p) {
		return ""
	}
	return p
}

func (c *Cache) Seed(url string, r io.Reader) error {
	p := c.PathFor(url)
	if p == "" {
		return fmt.Errorf("not an http(s) artwork URL")
	}
	if c.hasPath(p) {
		return nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	if err := writeFileAtomic(p, func(w io.Writer) error {
		_, err := io.Copy(w, r)
		return err
	}); err != nil {
		return err
	}
	if info, err := os.Stat(p); err == nil {
		c.recordPath(p, info.Size(), info.ModTime(), false)
	}
	return nil
}

// writeFileAtomic writes through a temp file in the target's directory and
// renames it into place, so a reader sees either the old file or the complete
// new one and a failed write leaves no target behind. The temp name shares the
// ".fetch-" prefix that evictIfNeeded skips.
func writeFileAtomic(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".fetch-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := write(f); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// Dir is the cache root, safe to serve over the local HTTP bridge.
func (c *Cache) Dir() string { return c.dir }

// SeedFile stores an image the user picked from disk under a stable name and
// returns where it landed, so local covers live beside the fetched ones.
func (c *Cache) SeedFile(source string, r io.Reader) (string, error) {
	if source == "" {
		return "", fmt.Errorf("no source for the artwork")
	}
	sum := sha256.Sum256([]byte(source))
	p := filepath.Join(c.dir, hex.EncodeToString(sum[:16])+extOf(source))
	if c.hasPath(p) {
		return p, nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return "", err
	}
	if err := writeFileAtomic(p, func(w io.Writer) error {
		_, err := io.Copy(w, r)
		return err
	}); err != nil {
		return "", err
	}
	if info, err := os.Stat(p); err == nil {
		c.recordPath(p, info.Size(), info.ModTime(), false)
	}
	return p, nil
}

func (c *Cache) Has(url string) bool {
	return c.LocalPath(url) != ""
}

func (c *Cache) Fetch(ctx context.Context, url string) (string, error) {
	p := c.PathFor(url)
	if p == "" {
		return "", fmt.Errorf("not an http(s) artwork URL")
	}
	if c.hasPath(p) {
		return p, nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return "", fmt.Errorf("%w: status %d", ErrNotFound, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("artwork fetch status %d", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(c.dir, ".fetch-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, c.maxImageBytes+1))
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if n > c.maxImageBytes {
		os.Remove(tmpName)
		return "", fmt.Errorf("artwork exceeds %d bytes", c.maxImageBytes)
	}
	if err := os.Rename(tmpName, p); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	modTime := time.Now()
	if info, err := os.Stat(p); err == nil {
		n = info.Size()
		modTime = info.ModTime()
	}
	c.mu.Lock()
	c.recordLocked(p, n, modTime, false)
	c.evictIfNeededLocked()
	c.mu.Unlock()
	return p, nil
}

func (c *Cache) evictIfNeeded() {
	c.mu.Lock()
	c.evictIfNeededLocked()
	c.mu.Unlock()
}

func (c *Cache) evictIfNeededLocked() {
	c.ensureIndexLocked()
	if c.totalBytes <= c.maxTotalBytes {
		return
	}
	// Refresh on-disk mtimes/sizes only on the rare eviction path so callers
	// (and tests) that updated mtimes externally are ordered accurately.
	files := make([]cacheEntry, 0, len(c.index))
	var total int64
	for p, entry := range c.index {
		info, err := os.Stat(p)
		if err != nil {
			delete(c.index, p)
			delete(c.narrow, p)
			continue
		}
		entry.size = info.Size()
		entry.modTime = info.ModTime()
		c.index[p] = entry
		files = append(files, entry)
		total += entry.size
	}
	c.totalBytes = total
	if c.totalBytes <= c.maxTotalBytes {
		return
	}
	target := c.maxTotalBytes * 85 / 100
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, f := range files {
		if c.totalBytes <= target {
			break
		}
		if os.Remove(f.path) == nil {
			delete(c.index, f.path)
			delete(c.narrow, f.path)
			c.totalBytes -= f.size
		}
	}
}

func extOf(url string) string {
	base := url
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.IndexByte(base, '?'); i >= 0 {
		base = base[:i]
	}
	switch strings.ToLower(filepath.Ext(base)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return strings.ToLower(filepath.Ext(base))
	}
	return ".jpg"
}
