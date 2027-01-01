package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"time"

	"hikari/internal/api"
	"hikari/internal/art"
	"hikari/internal/config"
	"hikari/internal/library"
)

const (
	maxArtworkCoversBatch = 64
	coverThumbWidth       = 400
	artworkCoverWorkers   = 8
	artworkEmitBatchSize  = 8
	artworkEmitIdleWindow = 150 * time.Millisecond
)

type artworkCoverRequest struct {
	Store   string `json:"store"`
	ID      string `json:"id"`
	Variant string `json:"variant"`
}

type artworkCoverTask struct {
	key        string
	pendingKey string
	source     string
	variant    string
	remote     bool
}

func (d *daemon) registerLibrary(srv *api.Server) {
	srv.Register("library.list", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Store         string `json:"store"`
			InstalledOnly bool   `json:"installed_only"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {store?, installed_only?}")
			}
		}
		games, err := d.library.List(c, p.Store, p.InstalledOnly)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if games == nil {
			games = []library.Game{}
		}
		d.decorateArtwork(games)
		d.decorateState(games)
		return map[string]any{"games": games}, nil
	})
	srv.Register("library.get", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Store string `json:"store"`
			ID    string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Store == "" || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id}")
		}
		g, err := d.library.Get(c, p.Store, p.ID)
		if err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		games := []library.Game{g}
		d.decorateArtwork(games)
		d.decorateState(games)
		return games[0], nil
	})
	// artwork.covers returns cached/scaled cover paths immediately for a
	// bounded batch of visible tiles and fetches/scales missing ones in a
	// bounded background pool, publishing targeted artwork.updated events.
	srv.Register("artwork.covers", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Games []artworkCoverRequest `json:"games"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {games: [{store, id, variant?}]}")
			}
		}
		reqs := p.Games
		if len(reqs) > maxArtworkCoversBatch {
			reqs = reqs[:maxArtworkCoversBatch]
		}
		covers := make(map[string]string, len(reqs))
		var todo []artworkCoverTask
		seenReq := make(map[string]bool, len(reqs))

		for _, req := range reqs {
			if req.Store == "" || req.ID == "" {
				continue
			}
			variant := req.Variant
			if variant != "banner" {
				variant = "cover"
			}
			key := config.GameKey(req.Store, req.ID)
			pendingKey := key + "/" + variant
			if seenReq[pendingKey] {
				continue
			}
			seenReq[pendingKey] = true

			g, err := d.library.Get(c, req.Store, req.ID)
			if err != nil {
				continue
			}
			src := preferredArtworkSource(g.Artwork, variant)
			if src == "" {
				continue
			}
			remote := isRemoteArt(src)
			var localPath string
			if remote {
				localPath = d.art.LocalPath(src)
			} else {
				localPath = d.art.LocalFilePath(src)
			}
			if localPath != "" {
				if variant == "banner" {
					covers[key] = localPath
					continue
				}
				if scaled := d.art.CachedScaled(localPath, coverThumbWidth); scaled != "" {
					covers[key] = scaled
					continue
				}
			}
			if d.claimArtFetch(pendingKey) {
				todo = append(todo, artworkCoverTask{
					key:        key,
					pendingKey: pendingKey,
					source:     src,
					variant:    variant,
					remote:     remote,
				})
			}
		}
		if len(todo) > 0 {
			go d.fetchArtworkCoversBatch(srv, todo)
		}
		return map[string]any{"covers": covers}, nil
	})
}

func preferredArtworkSource(a library.Artwork, variant string) string {
	if variant == "banner" {
		if a.Cover != "" {
			return a.Cover
		}
		return a.Square
	}
	if a.Square != "" {
		return a.Square
	}
	return a.Cover
}

func (d *daemon) claimArtFetch(pendingKey string) bool {
	d.artFetchMu.Lock()
	defer d.artFetchMu.Unlock()
	if d.artFetchPending == nil {
		d.artFetchPending = map[string]bool{}
	}
	if d.artFetchPending[pendingKey] {
		return false
	}
	d.artFetchPending[pendingKey] = true
	return true
}

func (d *daemon) releaseArtFetch(pendingKey string) {
	d.artFetchMu.Lock()
	delete(d.artFetchPending, pendingKey)
	d.artFetchMu.Unlock()
}

func (d *daemon) artSemaphore() chan struct{} {
	d.artFetchMu.Lock()
	defer d.artFetchMu.Unlock()
	if d.artCoverSem == nil {
		d.artCoverSem = make(chan struct{}, artworkCoverWorkers)
	}
	return d.artCoverSem
}

func (d *daemon) fetchArtworkCoversBatch(srv *api.Server, todo []artworkCoverTask) {
	type coverUpdate struct {
		key  string
		path string
	}
	baseCtx := d.baseCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	sem := d.artSemaphore()
	results := make(chan coverUpdate, len(todo))
	var wg sync.WaitGroup
	for _, task := range todo {
		wg.Add(1)
		go func(t artworkCoverTask) {
			defer wg.Done()
			defer d.releaseArtFetch(t.pendingKey)
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-baseCtx.Done():
				return
			}
			ctx, cancel := context.WithTimeout(baseCtx, 20*time.Second)
			defer cancel()

			var localPath string
			if t.remote {
				p, err := d.art.Fetch(ctx, t.source)
				if err != nil {
					d.log.Debug("artwork cover fetch failed", "game", t.key, "url", t.source, "err", err)
					return
				}
				localPath = p
			} else {
				localPath = d.seedLocalArt(t.source)
				if localPath == "" {
					return
				}
			}
			finalPath := localPath
			if t.variant == "cover" {
				if scaled, err := d.art.Scaled(localPath, coverThumbWidth); err == nil && scaled != "" {
					finalPath = scaled
				}
			}
			results <- coverUpdate{key: t.key, path: finalPath}
		}(task)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	batch := map[string]string{}
	flush := func() {
		if len(batch) == 0 {
			return
		}
		out := batch
		batch = map[string]string{}
		srv.Publish("artwork.updated", map[string]any{"covers": out})
	}
	timer := time.NewTimer(artworkEmitIdleWindow)
	defer timer.Stop()
	timerActive := false
	for {
		select {
		case u, ok := <-results:
			if !ok {
				flush()
				return
			}
			batch[u.key] = u.path
			if len(batch) >= artworkEmitBatchSize {
				flush()
				if timerActive && !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timerActive = false
			} else if !timerActive {
				timer.Reset(artworkEmitIdleWindow)
				timerActive = true
			}
		case <-timer.C:
			timerActive = false
			flush()
		}
	}
}

func (d *daemon) decorateState(games []library.Game) {
	snap := d.state.Snapshot()
	for i := range games {
		e, ok := snap[config.GameKey(games[i].Store, games[i].ID)]
		if !ok {
			continue
		}
		if e.Favorite {
			games[i].Favorite = true
		}
		if !e.LastPlayed.IsZero() {
			at := e.LastPlayed
			games[i].LastPlayed = &at
		}
		games[i].PlayCount = e.PlayCount
	}
}

func (d *daemon) decorateArtwork(games []library.Game) {
	for i := range games {
		g := &games[i]
		square := d.cachedPath(g.Artwork.Square)
		if square != "" {
			if scaled := d.art.CachedScaled(square, coverThumbWidth); scaled != "" {
				square = scaled
			}
		}
		local := library.Artwork{
			Cover:  d.cachedPath(g.Artwork.Cover),
			Square: square,
			Logo:   d.cachedPath(g.Artwork.Logo),
			Icon:   d.cachedPath(g.Artwork.Icon),
		}
		if local != (library.Artwork{}) {
			g.ArtworkLocal = local
		}
	}
}

// cachedPath is the local copy of a piece of artwork. Providers hand over either
// a remote URL or a file they found on disk, which is what Steam does with its
// librarycache, and a window cannot read the second kind: both are copied into
// the cache so one path shape reaches the clients.
func (d *daemon) cachedPath(source string) string {
	if source == "" {
		return ""
	}
	if isRemoteArt(source) {
		return d.art.LocalPath(source)
	}
	return d.seedLocalArt(source)
}

func (d *daemon) seedLocalArt(source string) string {
	if p := d.art.LocalFilePath(source); p != "" {
		return p
	}
	info, err := os.Stat(source)
	if err != nil || info.IsDir() {
		return ""
	}
	file, err := os.Open(source)
	if err != nil {
		return ""
	}
	defer file.Close()
	path, err := d.art.SeedFile(source, file)
	if err != nil {
		d.log.Debug("local artwork could not be cached", "path", source, "err", err)
		return ""
	}
	return path
}

// anyMissing only asks about the artwork that has to travel over the network.
// A provider path is local by definition, so there is nothing to fetch for it.
func anyMissing(c *art.Cache, a library.Artwork) bool {
	for _, u := range []string{a.Cover, a.Square, a.Logo, a.Icon} {
		if isRemoteArt(u) && !c.Has(u) {
			return true
		}
	}
	return false
}

func isRemoteArt(source string) bool {
	return strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://")
}
