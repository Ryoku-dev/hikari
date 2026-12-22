package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hikari/internal/atomicfile"
)

type artCoverEntry struct {
	URL     string    `json:"url,omitempty"`
	Checked time.Time `json:"checked,omitempty"`
}

type artCoverResult struct {
	URL   string `json:"url"`
	Path  string `json:"path"`
	Retry bool   `json:"retry,omitempty"`
}

const artCoverNegativeTTL = 24 * time.Hour

func artCoverKey(title string) string {
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func (d *daemon) artworkCoversPath() string {
	return filepath.Join(d.paths.DataDir, "artwork-covers.json")
}

func (d *daemon) loadArtCoversLocked() {
	if d.artCoversReady {
		return
	}
	d.artCoversReady = true
	d.artCovers = map[string]artCoverEntry{}
	data, err := os.ReadFile(d.artworkCoversPath())
	if err != nil {
		return
	}
	if json.Unmarshal(data, &d.artCovers) != nil || d.artCovers == nil {
		d.artCovers = map[string]artCoverEntry{}
	}
}

func (d *daemon) artCoverEntryFor(title string) (artCoverEntry, bool) {
	key := artCoverKey(title)
	d.artCoverMu.Lock()
	defer d.artCoverMu.Unlock()
	d.loadArtCoversLocked()
	entry, ok := d.artCovers[key]
	if !ok {
		return artCoverEntry{}, false
	}
	if entry.URL != "" {
		return entry, true
	}
	if !entry.Checked.IsZero() && time.Since(entry.Checked) < artCoverNegativeTTL {
		return entry, true
	}
	return artCoverEntry{}, false
}

func (d *daemon) setArtCover(title, url string) error {
	key := artCoverKey(title)
	if key == "" {
		return nil
	}
	d.artCoverMu.Lock()
	d.loadArtCoversLocked()
	if old, ok := d.artCovers[key]; ok && old.URL == url {
		if url != "" || (!old.Checked.IsZero() && time.Since(old.Checked) < artCoverNegativeTTL) {
			d.artCoverMu.Unlock()
			return nil
		}
	}
	d.artCovers[key] = artCoverEntry{URL: url, Checked: time.Now().UTC()}
	data, err := json.MarshalIndent(d.artCovers, "", "  ")
	d.artCoverMu.Unlock()
	if err != nil {
		return err
	}
	if dir := filepath.Dir(d.artworkCoversPath()); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	return atomicfile.Write(d.artworkCoversPath(), data)
}

// resolveArtworkCover resolves a title to a cached cover file or warms a
// manually chosen URL. A transient lookup or download failure is reported with
// retry instead of being stored as a negative result.
func (d *daemon) resolveArtworkCover(ctx context.Context, rawTitle, rawURL string) (artCoverResult, error) {
	title := strings.TrimSpace(rawTitle)
	rawURL = strings.TrimSpace(rawURL)
	if title == "" && rawURL == "" {
		return artCoverResult{}, fmt.Errorf("a title or url is required")
	}
	if rawURL != "" {
		res := d.cacheArtworkURL(ctx, rawURL)
		if title != "" && res.Path != "" {
			_ = d.setArtCover(title, rawURL)
		}
		return res, nil
	}

	// Demo mode has no network: offer the seeded local demo cover.
	if len(d.demo) > 0 {
		for _, c := range d.demoArtwork(title) {
			for _, cover := range c.Covers {
				if cover.URL != "" {
					return artCoverResult{URL: cover.URL, Path: cover.URL}, nil
				}
			}
		}
		_ = d.setArtCover(title, "")
		return artCoverResult{}, nil
	}

	url := ""
	if entry, known := d.artCoverEntryFor(title); known {
		if entry.URL == "" {
			return artCoverResult{}, nil
		}
		url = entry.URL
	}
	if url == "" {
		urls, err := d.lookupCoverURLs(ctx, title)
		if err != nil {
			return artCoverResult{}, err
		}
		if len(urls) == 0 {
			_ = d.setArtCover(title, "")
			return artCoverResult{}, nil
		}
		path, working, retry, noCover := d.fetchCoverWithAssets(ctx, urls)
		if path != "" {
			_ = d.setArtCover(title, working)
			return artCoverResult{URL: working, Path: path}, nil
		}
		if noCover && !retry {
			_ = d.setArtCover(title, "")
			return artCoverResult{}, nil
		}
		// Do not persist a negative entry for a failed download.
		return artCoverResult{URL: urls[0], Path: "", Retry: true}, nil
	}

	p, err := d.art.Fetch(ctx, url)
	if err == nil {
		return artCoverResult{URL: url, Path: p}, nil
	}
	// The remembered URL can go stale on the image host. Search again and
	// cache a different working candidate instead of retrying the dead URL.
	urls, lerr := d.lookupCoverURLs(ctx, title)
	if lerr != nil {
		return artCoverResult{URL: url, Path: "", Retry: true}, nil
	}
	candidates := make([]string, 0, len(urls))
	for _, candidate := range urls {
		if candidate != "" && candidate != url {
			candidates = append(candidates, candidate)
		}
	}
	var path, working string
	var retry, noCover bool
	if len(candidates) > 0 {
		path, working, retry, noCover = d.fetchCoverWithAssets(ctx, candidates)
	} else {
		path, working, retry, noCover = d.tryRefreshedCoverURLs(ctx, append([]string{url}, urls...))
	}
	if path != "" {
		_ = d.setArtCover(title, working)
		return artCoverResult{URL: working, Path: path}, nil
	}
	if noCover && !retry {
		_ = d.setArtCover(title, "")
		return artCoverResult{}, nil
	}
	return artCoverResult{URL: url, Path: "", Retry: true}, nil
}

func (d *daemon) cacheArtworkURL(ctx context.Context, rawURL string) artCoverResult {
	if !isRemoteArt(rawURL) {
		if info, err := os.Stat(rawURL); err == nil && !info.IsDir() {
			return artCoverResult{URL: rawURL, Path: rawURL}
		}
		return artCoverResult{URL: rawURL, Path: "", Retry: true}
	}
	p, err := d.art.Fetch(ctx, rawURL)
	if err != nil {
		d.log.Debug("artwork cover fetch failed", "url", rawURL, "err", err)
		return artCoverResult{URL: rawURL, Path: "", Retry: true}
	}
	return artCoverResult{URL: rawURL, Path: p}
}
