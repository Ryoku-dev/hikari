package art

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
)

// isWebP reports whether path looks like a WebP image by extension or RIFF/WEBP header.
func isWebP(path string) bool {
	if strings.EqualFold(filepath.Ext(path), ".webp") {
		return true
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return bytes.Equal(hdr[0:4], []byte("RIFF")) && bytes.Equal(hdr[8:12], []byte("WEBP"))
}

// CachedScaled returns an already-indexed scaled path for path at width
// without touching the filesystem or decoding. If a previous Scaled call
// confirmed path is already <= width, path itself is returned.
func (c *Cache) CachedScaled(path string, width int) string {
	if path == "" || width < 32 || width > 2048 {
		return ""
	}
	target := scaledPath(path, width)
	c.mu.Lock()
	c.ensureIndexLocked()
	if _, ok := c.index[target]; ok {
		c.mu.Unlock()
		return target
	}
	if widths := c.narrow[path]; widths != nil && widths[width] {
		c.mu.Unlock()
		return path
	}
	c.mu.Unlock()
	return ""
}

func (c *Cache) markNarrow(path string, width int) {
	c.mu.Lock()
	if c.narrow == nil {
		c.narrow = map[string]map[int]bool{}
	}
	if c.narrow[path] == nil {
		c.narrow[path] = map[int]bool{}
	}
	c.narrow[path][width] = true
	c.mu.Unlock()
}

// Scaled returns a width-bounded copy of a cached image, reusing an earlier
// copy when one exists. A grid cell shows a cover at a few hundred pixels, so
// handing the view a 600x900 original costs decode memory for nothing.
func (c *Cache) Scaled(path string, width int) (string, error) {
	if width < 32 || width > 2048 {
		return "", fmt.Errorf("width must be between 32 and 2048")
	}
	target := scaledPath(path, width)
	c.mu.Lock()
	c.ensureIndexLocked()
	if entry, ok := c.index[target]; ok && entry.verified {
		c.mu.Unlock()
		return target, nil
	}
	if widths := c.narrow[path]; widths != nil && widths[width] {
		c.mu.Unlock()
		return path, nil
	}
	c.mu.Unlock()
	if decodable(target) {
		if info, err := os.Stat(target); err == nil {
			c.recordPath(target, info.Size(), info.ModTime(), true)
		}
		return target, nil
	}
	source, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer source.Close()
	img, format, err := image.Decode(source)
	if err != nil {
		// No WebP decoder is vendored; serve the original file instead of failing.
		if errors.Is(err, image.ErrFormat) && isWebP(path) {
			c.markNarrow(path, width)
			return path, nil
		}
		return "", err
	}
	if format != "jpeg" && format != "png" {
		return "", fmt.Errorf("%s is a %s image", filepath.Base(path), format)
	}
	bounds := img.Bounds()
	if bounds.Dx() <= width {
		c.markNarrow(path, width)
		return path, nil
	}
	height := bounds.Dy() * width / bounds.Dx()
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(scaled, scaled.Bounds(), img, bounds, draw.Over, nil)

	if err := writeFileAtomic(target, func(w io.Writer) error {
		return jpeg.Encode(w, scaled, &jpeg.Options{Quality: 82})
	}); err != nil {
		return "", err
	}
	if info, err := os.Stat(target); err == nil {
		c.mu.Lock()
		c.recordLocked(target, info.Size(), info.ModTime(), true)
		c.evictIfNeededLocked()
		c.mu.Unlock()
	}
	return target, nil
}

// decodable reports whether path already holds a complete image. A leftover
// from a failed or interrupted encode would otherwise be reused forever.
func decodable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	_, _, err = image.DecodeConfig(f)
	return err == nil
}

func scaledPath(path string, width int) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	return filepath.Join(filepath.Dir(path), base+"-w"+strconv.Itoa(width)+".jpg")
}
