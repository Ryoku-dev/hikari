package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/art"
	"hikari/internal/library"
	"hikari/internal/providers/local"
	"hikari/internal/sources"
)

// registerSources wires the external download source namespace: Hydra-style
// JSON catalogs the user adds by URL, searched and downloaded like any store.
func (d *daemon) registerSources(srv *api.Server) {
	if d.paths.DataDir != "" {
		sources.SetGofileCacheDir(d.paths.DataDir)
	}
	srv.Register("sources.list", func(c context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"sources": d.srcs.List()}, nil
	})

	srv.Register("sources.add", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		}
		if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.URL) == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {url, name?}")
		}
		src, err := d.srcs.Add(p.Name, p.URL)
		if err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		// Fetch right away so a bad catalog fails cleanly and rolls back.
		mf, ferr := d.srcs.Fetch(c, src)
		if ferr != nil {
			_ = d.srcs.Remove(src.URL)
			d.log.Warn("source catalog failed to fetch; rolled back", "source", src.URL, "err", ferr)
			return nil, api.Errorf(api.CodeNotAvailable, "failed to fetch catalog %s: %s", src.URL, ferr)
		}
		if updated, ok := d.srcs.Get(src.URL); ok {
			src = updated
		}
		src.GameCount = len(mf.Games)
		srv.Publish("sources.changed", map[string]any{"url": src.URL})
		srv.Publish("library.changed", map[string]any{"store": library.StoreSources})
		return map[string]any{"source": src, "fetched": true, "games": len(mf.Games)}, nil
	})

	srv.Register("sources.remove", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			URL string `json:"url"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.URL == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {url}")
		}
		if err := d.srcs.Remove(p.URL); err != nil {
			return nil, api.Errorf(api.CodeNotFound, "%s", err)
		}
		srv.Publish("sources.changed", map[string]any{"url": p.URL})
		srv.Publish("library.changed", map[string]any{"store": library.StoreSources})
		return map[string]any{"removed": true}, nil
	})

	srv.Register("sources.refresh", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(params, &p) // empty params refreshes everything
		var out []map[string]any
		srcs := d.srcs.List()
		if p.URL != "" {
			src, ok := d.srcs.Get(p.URL)
			if !ok {
				return nil, api.Errorf(api.CodeNotFound, "no source %q", p.URL)
			}
			srcs = []sources.Source{src}
		}
		changed := false
		for _, src := range srcs {
			mf, err := d.srcs.Fetch(c, src)
			if err != nil {
				out = append(out, map[string]any{"url": src.URL, "name": src.Name, "ok": false, "error": err.Error()})
				continue
			}
			changed = true
			name := src.Name
			if updated, ok := d.srcs.Get(src.URL); ok {
				name = updated.Name
			}
			out = append(out, map[string]any{"url": src.URL, "name": name, "ok": true, "games": len(mf.Games)})
		}
		srv.Publish("sources.changed", map[string]any{"url": p.URL})
		if changed {
			srv.Publish("library.changed", map[string]any{"store": library.StoreSources})
		}
		return map[string]any{"refreshed": out}, nil
	})

	// sources.catalog is the Store's lazy catalogue feed: one page of the
	// merged catalog, optionally restricted to one source tab and a search
	// query. It keeps the window from ever receiving ten thousand games at
	// once, and only builds/reads the merged catalogue when actually asked.
	srv.Register("sources.catalog", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Query  string `json:"query"`
			URL    string `json:"url"`
			Mode   string `json:"mode"`
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {query?, url?, mode?, offset?, limit?}")
			}
		}
		sourceURL := ""
		if p.URL != "" {
			src, ok := d.srcs.Get(p.URL)
			if !ok {
				return nil, api.Errorf(api.CodeNotFound, "no source %q", p.URL)
			}
			sourceURL = src.URL
		}
		if p.Offset < 0 {
			p.Offset = 0
		}
		if p.Limit <= 0 {
			p.Limit = 60
		}
		if p.Limit > 200 {
			p.Limit = 200
		}
		raw, total, modeCounts := d.srcs.CatalogPageFiltered(p.Query, sourceURL, p.Mode, p.Offset, p.Limit)
		games := make([]library.Game, 0, len(raw))
		for _, g := range raw {
			games = append(games, sourceLibraryGame(g))
		}
		d.decorateArtwork(games)
		d.decorateState(games)
		return map[string]any{
			"games": games, "total": total, "offset": p.Offset, "limit": p.Limit,
			"mode_counts": modeCounts,
		}, nil
	})

	// sources.covers returns already-cached cover file paths for the visible
	// source tiles and starts bounded background lookups for the rest. The UI
	// calls it for realized tiles only, then patches covers from sources.cover
	// events, so browsing a 10k catalog does not trigger 10k network lookups.
	srv.Register("sources.covers", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {ids: [string]}")
		}
		covers := map[string]string{}
		pending := make([]string, 0, len(p.IDs))
		seen := map[string]bool{}
		for _, id := range p.IDs {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			if _, ok := d.srcs.CatalogGame(id); !ok {
				continue
			}
			coverURL, known := d.srcs.Cover(id)
			if known {
				if coverURL == "" {
					covers[id] = ""
					continue
				}
				if d.art.Has(coverURL) {
					covers[id] = d.art.PathFor(coverURL)
					continue
				}
			}
			pending = append(pending, id)
		}
		for _, id := range pending {
			d.queueSourceCover(srv, id)
		}
		return map[string]any{"covers": covers, "pending": pending}, nil
	})

	srv.Register("sources.search", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Query string `json:"query"`
			URL   string `json:"url"` // restrict to one source
		}
		_ = json.Unmarshal(params, &p)
		srcs := d.srcs.List()
		if p.URL != "" {
			src, ok := d.srcs.Get(p.URL)
			if !ok {
				return nil, api.Errorf(api.CodeNotFound, "no source %q", p.URL)
			}
			srcs = []sources.Source{src}
		}
		type hit struct {
			Source    string       `json:"source"`
			SourceURL string       `json:"source_url"`
			Game      sources.Game `json:"game"`
		}
		var hits []hit
		for _, src := range srcs {
			mf, cached := d.srcs.Cached(src)
			if !cached {
				var err error
				mf, err = d.srcs.Fetch(c, src)
				if err != nil {
					return nil, api.Errorf(api.CodeNotAvailable, "source %s: %s", src.Name, err)
				}
			}
			for _, g := range sources.Search(mf, p.Query) {
				hits = append(hits, hit{Source: src.Name, SourceURL: src.URL, Game: withMirrors(g)})
			}
		}
		return map[string]any{"games": hits, "query": p.Query}, nil
	})

	srv.Register("sources.game", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID   string `json:"id"`
			URL  string `json:"url"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(params, &p); err != nil || (p.ID == "" && p.Name == "") {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id} or {name, url?}")
		}
		// Without a URL restriction the merged catalogue is authoritative: a
		// game offered by several sources is answered with every source's
		// options together, the way the Store shows it.
		if p.URL == "" && p.Name == "" && p.ID != "" {
			if g, ok := d.srcs.CatalogGame(p.ID); ok {
				return map[string]any{"source": "", "game": g, "merged": true}, nil
			}
		}
		srcs := d.srcs.List()
		if p.URL != "" {
			src, ok := d.srcs.Get(p.URL)
			if !ok {
				return nil, api.Errorf(api.CodeNotFound, "no source %q", p.URL)
			}
			srcs = []sources.Source{src}
		}
		for _, src := range srcs {
			mf, cached := d.srcs.Cached(src)
			if !cached {
				var err error
				mf, err = d.srcs.Fetch(c, src)
				if err != nil {
					continue
				}
			}
			for _, g := range mf.Games {
				if g.ID == p.ID || (p.Name != "" && strings.EqualFold(g.Title, p.Name)) {
					return map[string]any{"source": src.Name, "game": withMirrors(g)}, nil
				}
			}
		}
		return nil, api.Errorf(api.CodeNotFound, "no game %q in any source", p.ID)
	})

	srv.Register("sources.download", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID       string `json:"id"`
			URL      string `json:"url"`
			Option   int    `json:"option"`    // index into the game's download_options
			OptionBy string `json:"option_by"` // or match by name/title
			URI      string `json:"uri"`       // optional explicit mirror URI
			Mirror   *int   `json:"mirror"`    // optional 0-based mirror index
			Strict   *bool  `json:"strict"`    // when true, try only the selected mirror/group
			AddGame  *bool  `json:"add_game"`  // default true
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id, url?, option?|option_by?, uri?, mirror?, strict?, add_game?}")
		}
		addGame := true
		if p.AddGame != nil {
			addGame = *p.AddGame
		}
		dlParams := sources.DownloadParams{MirrorIndex: -1}
		if strings.TrimSpace(p.URI) != "" {
			dlParams.MirrorURI = strings.TrimSpace(p.URI)
		} else if p.Mirror != nil {
			dlParams.MirrorIndex = *p.Mirror
		}
		if p.Strict != nil && *p.Strict {
			dlParams.Strict = true
		}
		res, err := d.resolveSourceDownload(c, p.ID, p.URL, p.Option, p.OptionBy)
		if err != nil {
			return nil, err
		}
		game, src, opt := res.game, res.src, res.opt
		if dlParams.MirrorURI != "" || dlParams.MirrorIndex >= 0 {
			mirrors := sources.BuildMirrors(opt.URIs, opt.URIGroups)
			if dlParams.MirrorURI != "" {
				found := false
				for _, m := range mirrors {
					if m.URI == dlParams.MirrorURI {
						found = true
						break
					}
				}
				if !found {
					return nil, api.Errorf(api.CodeInvalidParams, "mirror %q is not offered by option %q", dlParams.MirrorURI, optionTitle(opt))
				}
			} else if dlParams.MirrorIndex < 0 || dlParams.MirrorIndex >= len(mirrors) {
				return nil, api.Errorf(api.CodeInvalidParams, "mirror index %d out of range (0..%d)", dlParams.MirrorIndex, len(mirrors)-1)
			}
		}

		slug := sources.Slug(game.ID + "-" + game.Title)
		if slug == "" {
			slug = "download"
		}
		key := "sources/" + src.URL + "/" + game.ID
		slugKey := "sources-dest/" + slug
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "a download is already running for %s", game.ID)
		}
		if !d.beginJob(slugKey) {
			d.endJob(key)
			return nil, api.Errorf(api.CodeBusy, "another download is already writing to %s", slug)
		}
		job := fmt.Sprintf("sources-download-%d", time.Now().UnixNano())
		baseCtx := d.baseCtx
		if baseCtx == nil {
			baseCtx = context.Background()
		}
		jobCtx, cancel := context.WithCancel(baseCtx)
		if !d.ownJob(key, &installJob{id: job, cancel: cancel}) {
			cancel()
			d.endJob(slugKey)
			return nil, api.Errorf(api.CodeBusy, "a download is already running for %s", game.ID)
		}
		dlDir := filepath.Join(d.paths.DataDir, "downloads")
		emit := func(state string, extra map[string]any) {
			ev := map[string]any{
				"id": game.ID, "game_id": game.ID, "title": game.Title,
				"source": src.Name, "source_url": src.URL,
				"option": res.optIndex, "option_title": optionTitle(opt),
				"state": state,
			}
			if res.catalogID != "" {
				ev["catalog_id"] = res.catalogID
			}
			for k, v := range extra {
				ev[k] = v
			}
			srv.Publish("sources.progress", ev)
		}
		go func() {
			defer cancel()
			defer d.endJob(key)
			defer d.endJob(slugKey)
			result, err := sources.DownloadWithOptions(jobCtx, dlDir, game, opt, dlParams, func(pr sources.Progress) {
				extra := map[string]any{
					"phase": pr.Phase, "percent": pr.Percent,
					"message": pr.Message,
				}
				if pr.Phase != "extract" || pr.BytesTotal > 0 {
					extra["bytes_done"] = pr.BytesDone
					extra["bytes_total"] = pr.BytesTotal
				}
				if pr.Speed > 0 {
					extra["speed"] = pr.Speed
				}
				if pr.ETA >= 0 {
					extra["eta"] = pr.ETA
				}
				emit("running", extra)
			})
			if err != nil {
				if errors.Is(err, context.Canceled) {
					d.log.Info("source download canceled", "game", game.ID)
					emit("canceled", nil)
					return
				}
				d.log.Error("source download failed", "game", game.ID, "err", err)
				extra := map[string]any{"message": err.Error()}
				var dlErr *sources.DownloadError
				if errors.As(err, &dlErr) {
					if dlErr.BrowserURL != "" {
						extra["browser_url"] = dlErr.BrowserURL
					}
					if dlErr.Host != "" {
						extra["host"] = dlErr.Host
					}
					if dlErr.MirrorURI != "" {
						extra["mirror_uri"] = dlErr.MirrorURI
					}
				}
				emit("error", extra)
				return
			}
			doneExtra := map[string]any{"percent": 100}
			if result.IsInstaller {
				doneExtra["is_installer"] = true
			}
			if addGame {
				cover := coverIfLocal(result, game)
				if cover == "" {
					id := res.catalogID
					if id == "" {
						id = game.ID
					}
					if c, ok := d.srcs.Cover(id); ok && (strings.HasPrefix(c, "http://") || strings.HasPrefix(c, "https://")) {
						cover = c
					}
				}
				platform := result.Platform
				if platform == "" {
					platform = "Windows"
				}
				g, aerr := d.local.Upsert(local.Spec{
					Title:       game.Title,
					Executable:  result.Executable,
					InstallPath: result.Dir,
					Platform:    platform,
					Artwork:     cover,
					Args:        splitCommandArgs(opt.DefaultCommandArgs),
				})
				if aerr != nil {
					d.log.Error("could not register downloaded game", "game", game.ID, "err", aerr)
					doneExtra["warning"] = "downloaded, but could not add to library: " + aerr.Error()
				} else {
					doneExtra["added_game_id"] = g.ID
					srv.Publish("library.changed", map[string]any{"store": library.StoreLocal, "added": []string{g.ID}})
				}
			}
			emit("done", doneExtra)
		}()
		return map[string]any{"job": job, "state": "running", "dir": filepath.Join(dlDir, slug)}, nil
	})

	srv.Register("sources.cancel", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID  string `json:"id"`
			URL string `json:"url"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id, url?}")
		}
		resolvedURL := p.URL
		if resolvedURL != "" {
			if src, ok := d.srcs.Get(resolvedURL); ok {
				resolvedURL = src.URL
			}
		}
		d.jobsMu.Lock()
		var job *installJob
		ambiguous := false
		if resolvedURL != "" {
			job = d.jobs["sources/"+resolvedURL+"/"+p.ID]
			if job == nil && p.URL != resolvedURL {
				job = d.jobs["sources/"+p.URL+"/"+p.ID]
			}
		} else {
			job = d.jobs["sources/"+p.ID]
			if job == nil {
				for k, j := range d.jobs {
					if strings.HasPrefix(k, "sources/") && strings.HasSuffix(k, "/"+p.ID) {
						if job != nil {
							ambiguous = true
							break
						}
						job = j
					}
				}
			}
		}
		var cancel context.CancelFunc
		if job != nil && !ambiguous {
			cancel = job.cancel
		}
		d.jobsMu.Unlock()
		if ambiguous {
			return nil, api.Errorf(api.CodeInvalidParams, "multiple downloads are running for %s; pass url to disambiguate", p.ID)
		}
		if job == nil {
			return nil, api.Errorf(api.CodeBusy, "no download is running for %s", p.ID)
		}
		if cancel == nil {
			return nil, api.Errorf(api.CodeUnsupported, "the running download for %s cannot be canceled", p.ID)
		}
		cancel()
		return map[string]any{"state": "canceled"}, nil
	})
}

// queueSourceCover starts at most one background lookup per catalogue id.
func (d *daemon) queueSourceCover(srv *api.Server, id string) {
	d.coverMu.Lock()
	if d.coverPending[id] {
		d.coverMu.Unlock()
		return
	}
	d.coverPending[id] = true
	d.coverMu.Unlock()
	go d.resolveSourceCover(srv, id)
}

func (d *daemon) lookupCoverURLs(ctx context.Context, title string) ([]string, error) {
	if d.coverURLs != nil {
		return d.coverURLs(ctx, title)
	}
	return d.artwork.CoverURLs(ctx, title)
}

func (d *daemon) refreshCoverURLs(ctx context.Context, candidates []string) ([]string, error) {
	if d.coverAssets != nil {
		return d.coverAssets(ctx, candidates)
	}
	return d.artwork.AssetCoverURLs(ctx, candidates)
}

// tryCoverURLs downloads the first usable candidate. missingOnly reports
// that every candidate was definitively gone (404/410); otherwise the failure
// was transient or the context expired and a later attempt may get past it.
func (d *daemon) tryCoverURLs(ctx context.Context, urls []string) (path, working string, missingOnly bool) {
	missingOnly = true
	tried := map[string]bool{}
	for _, u := range urls {
		if u == "" || tried[u] {
			continue
		}
		tried[u] = true
		p, err := d.art.Fetch(ctx, u)
		if err == nil {
			return p, u, false
		}
		d.log.Debug("cover fetch failed", "url", u, "err", err)
		if !errors.Is(err, art.ErrNotFound) || ctx.Err() != nil {
			missingOnly = false
		}
	}
	return "", "", missingOnly
}

// tryRefreshedCoverURLs asks Steam's store browse service for the app's
// current hashed asset URLs and downloads the first that works.
func (d *daemon) tryRefreshedCoverURLs(ctx context.Context, candidates []string) (path, working string, retry, noCover bool) {
	refreshed, err := d.refreshCoverURLs(ctx, candidates)
	if err != nil {
		d.log.Debug("cover asset lookup failed", "err", err)
		return "", "", true, false
	}
	if len(refreshed) == 0 {
		return "", "", false, true
	}
	p, u, missingOnly := d.tryCoverURLs(ctx, refreshed)
	if p != "" {
		return p, u, false, false
	}
	if !missingOnly {
		return "", "", true, false
	}
	return "", "", false, true
}

// fetchCoverWithAssets tries candidate URLs and, if each one is definitively
// gone, resolves the app's current hashed Steam CDN assets and tries those.
func (d *daemon) fetchCoverWithAssets(ctx context.Context, urls []string) (path, working string, retry, noCover bool) {
	p, u, missingOnly := d.tryCoverURLs(ctx, urls)
	if p != "" {
		return p, u, false, false
	}
	if !missingOnly {
		return "", "", true, false
	}
	return d.tryRefreshedCoverURLs(ctx, urls)
}

// resolveSourceCover finds and caches a cover for one source game. Lookup
// results are persisted (including an empty negative result); a candidate
// image URL is tried until one downloads into the artwork cache, then the
// path is published so any visible tile can show it immediately.
func (d *daemon) resolveSourceCover(srv *api.Server, id string) {
	defer func() {
		d.coverMu.Lock()
		delete(d.coverPending, id)
		d.coverMu.Unlock()
	}()
	select {
	case d.coverSem <- struct{}{}:
	case <-d.baseCtx.Done():
		return
	}
	defer func() { <-d.coverSem }()

	game, ok := d.srcs.CatalogGame(id)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(d.baseCtx, 25*time.Second)
	defer cancel()
	path := ""
	retry := false
	working := ""
	noCover := false
	coverURL, known := d.srcs.Cover(id)
	if known && coverURL != "" {
		if p, err := d.art.Fetch(ctx, coverURL); err == nil {
			path = p
		} else {
			d.log.Debug("source cover fetch failed", "game", id, "url", coverURL, "err", err)
			// The cached URL may be stale or dead on the image host. Look
			// the title up again and try a different candidate before
			// reporting a retryable failure.
			urls, lerr := d.lookupCoverURLs(ctx, game.Title)
			if lerr != nil {
				d.log.Debug("source cover relookup failed", "game", id, "err", lerr)
				retry = true
			} else {
				candidates := make([]string, 0, len(urls))
				for _, u := range urls {
					if u != "" && u != coverURL {
						candidates = append(candidates, u)
					}
				}
				if len(candidates) > 0 {
					path, working, retry, noCover = d.fetchCoverWithAssets(ctx, candidates)
				} else {
					// Every lookup agrees on the dead URL; ask Steam for the
					// app's current hashed assets directly.
					path, working, retry, noCover = d.tryRefreshedCoverURLs(ctx, append([]string{coverURL}, urls...))
				}
			}
		}
	} else if !known {
		urls, err := d.lookupCoverURLs(ctx, game.Title)
		if err != nil {
			d.log.Debug("source cover lookup failed", "game", id, "err", err)
			retry = true
		} else if len(urls) == 0 {
			noCover = true
		} else {
			path, working, retry, noCover = d.fetchCoverWithAssets(ctx, urls)
		}
	}
	if path != "" {
		if working != "" {
			_ = d.srcs.SetCover(id, working)
		}
	} else if noCover && !retry {
		_ = d.srcs.SetCover(id, "")
	}
	ev := map[string]any{"id": id, "path": path}
	if retry {
		ev["retry"] = true
	}
	srv.Publish("sources.cover", ev)
}

func withMirrors(g sources.Game) sources.Game {
	out := g
	out.Options = make([]sources.DownloadOption, len(g.Options))
	for i, o := range g.Options {
		opt := o
		if len(opt.Mirrors) == 0 {
			opt.Mirrors = sources.BuildMirrors(opt.URIs, opt.URIGroups)
		}
		out.Options[i] = opt
	}
	return out
}

func optionTitle(o sources.DownloadOption) string {
	if strings.TrimSpace(o.Title) != "" {
		return o.Title
	}
	return o.Name
}

type sourceDownload struct {
	game      sources.Game
	src       sources.Source
	opt       sources.DownloadOption
	optIndex  int
	catalogID string
}

// resolveSourceDownload finds what to download. With a source URL (from the
// Sources page or a Store option) it resolves that source's game and option
// directly. Without one, the merged catalogue is authoritative: option N of a
// Hydra-style combined list resolves back to the source and release that
// offered it, falling back to a per-source scan for an id that is not in the
// merged catalogue.
func (d *daemon) resolveSourceDownload(ctx context.Context, id, rawURL string, option int, optionBy string) (sourceDownload, error) {
	if rawURL != "" {
		src, ok := d.srcs.Get(rawURL)
		if !ok {
			return sourceDownload{}, api.Errorf(api.CodeNotFound, "no source %q", rawURL)
		}
		mf, cached := d.srcs.Cached(src)
		if !cached {
			var err error
			mf, err = d.srcs.Fetch(ctx, src)
			if err != nil {
				return sourceDownload{}, api.Errorf(api.CodeNotAvailable, "source %s: %s", src.Name, err)
			}
		}
		for _, g := range mf.Games {
			if g.ID != id {
				continue
			}
			idx, err := pickOptionIndex(g, option, optionBy)
			if err != nil {
				return sourceDownload{}, api.Errorf(api.CodeInvalidParams, "%s", err)
			}
			return sourceDownload{
				game: g, src: src, opt: g.Options[idx], optIndex: idx,
				catalogID: d.findCatalogID(src.URL, g.ID),
			}, nil
		}
		return sourceDownload{}, api.Errorf(api.CodeNotFound, "no game %q in source %s", id, src.Name)
	}

	if merged, ok := d.srcs.CatalogGame(id); ok {
		mergedIdx, err := pickOptionIndex(merged, option, optionBy)
		if err != nil {
			return sourceDownload{}, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		chosen := merged.Options[mergedIdx]
		src, ok := d.srcs.Get(chosen.SourceURL)
		if !ok {
			return sourceDownload{}, api.Errorf(api.CodeNotFound, "the source for option %q is no longer added", optionTitle(chosen))
		}
		mf, cached := d.srcs.Cached(src)
		if !cached {
			mf, err = d.srcs.Fetch(ctx, src)
			if err != nil {
				return sourceDownload{}, api.Errorf(api.CodeNotAvailable, "source %s: %s", src.Name, err)
			}
		}
		var sg *sources.Game
		for i := range mf.Games {
			if mf.Games[i].ID == chosen.SourceGameID {
				sg = &mf.Games[i]
				break
			}
		}
		if sg == nil {
			return sourceDownload{}, api.Errorf(api.CodeNotFound, "no game %q in source %s", chosen.SourceGameID, src.Name)
		}
		idx := -1
		wantTitle := optionTitle(chosen)
		if chosen.OptionIndex >= 0 && chosen.OptionIndex < len(sg.Options) &&
			(wantTitle == "" || optionTitle(sg.Options[chosen.OptionIndex]) == wantTitle) {
			idx = chosen.OptionIndex
		} else if wantTitle != "" {
			for i, o := range sg.Options {
				if optionTitle(o) == wantTitle {
					idx = i
					break
				}
			}
		}
		if idx < 0 {
			return sourceDownload{}, api.Errorf(api.CodeNotFound, "the download option %q is no longer offered by %s", optionTitle(chosen), src.Name)
		}
		return sourceDownload{
			game: *sg, src: src, opt: sg.Options[idx], optIndex: idx, catalogID: merged.ID,
		}, nil
	}

	for _, s := range d.srcs.List() {
		mf, cached := d.srcs.Cached(s)
		if !cached {
			var err error
			mf, err = d.srcs.Fetch(ctx, s)
			if err != nil {
				continue
			}
		}
		for _, g := range mf.Games {
			if g.ID != id {
				continue
			}
			idx, err := pickOptionIndex(g, option, optionBy)
			if err != nil {
				return sourceDownload{}, api.Errorf(api.CodeInvalidParams, "%s", err)
			}
			return sourceDownload{
				game: g, src: s, opt: g.Options[idx], optIndex: idx,
				catalogID: d.findCatalogID(s.URL, g.ID),
			}, nil
		}
	}
	return sourceDownload{}, api.Errorf(api.CodeNotFound, "no game %q in any source", id)
}

func pickOptionIndex(game sources.Game, index int, byName string) (int, error) {
	if len(game.Options) == 0 {
		return 0, fmt.Errorf("game %q has no download options", game.Title)
	}
	if byName != "" {
		for i, o := range game.Options {
			if strings.EqualFold(o.Name, byName) || strings.EqualFold(o.Title, byName) {
				return i, nil
			}
		}
		return 0, fmt.Errorf("no download option named %q", byName)
	}
	if index < 0 || index >= len(game.Options) {
		return 0, fmt.Errorf("option index %d out of range (0..%d)", index, len(game.Options)-1)
	}
	return index, nil
}

// findCatalogID returns the merged catalogue entry ID matching a raw source
// URL and source-local game ID so progress events and cover lookups match.
func (d *daemon) findCatalogID(sourceURL, sourceGameID string) string {
	for _, g := range d.srcs.Catalog() {
		for _, o := range g.Options {
			if o.SourceURL == sourceURL && o.SourceGameID == sourceGameID {
				return g.ID
			}
		}
	}
	return ""
}

// splitCommandArgs splits a HydraLinks defaultCommandArgs string into argv
// tokens, respecting single/double quotes and backslash escapes.
func splitCommandArgs(raw string) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	var args []string
	var cur strings.Builder
	var quote rune
	escaped := false
	inToken := false
	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			inToken = true
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

// coverIfLocal passes the game's cover URL through; the local provider only
// accepts http(s) artwork, so empty stays empty.
func coverIfLocal(result sources.Result, game sources.Game) string {
	if strings.HasPrefix(game.Cover, "http://") || strings.HasPrefix(game.Cover, "https://") {
		return game.Cover
	}
	return ""
}
