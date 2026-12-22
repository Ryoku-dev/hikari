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
	"hikari/internal/library"
	"hikari/internal/providers/local"
	"hikari/internal/sources"
)

// registerSources wires the external download source namespace: Hydra-style
// JSON catalogs the user adds by URL, searched and downloaded like any store.
func (d *daemon) registerSources(srv *api.Server) {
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
		// Fetch right away so a bad catalog fails here instead of at search.
		mf, ferr := d.srcs.Fetch(c, src)
		if ferr != nil {
			d.log.Warn("source added but its catalog failed to fetch", "source", src.URL, "err", ferr)
			return map[string]any{"source": src, "fetched": false, "error": ferr.Error()}, nil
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
			Offset int    `json:"offset"`
			Limit  int    `json:"limit"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {query?, url?, offset?, limit?}")
			}
		}
		if p.URL != "" {
			if _, ok := d.srcs.Get(p.URL); !ok {
				return nil, api.Errorf(api.CodeNotFound, "no source %q", p.URL)
			}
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
		raw, total := d.srcs.CatalogPage(p.Query, p.URL, p.Offset, p.Limit)
		games := make([]library.Game, 0, len(raw))
		for _, g := range raw {
			games = append(games, sourceLibraryGame(g))
		}
		d.decorateArtwork(games)
		d.decorateState(games)
		return map[string]any{
			"games": games, "total": total, "offset": p.Offset, "limit": p.Limit,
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
				hits = append(hits, hit{Source: src.Name, SourceURL: src.URL, Game: g})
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
					return map[string]any{"source": src.Name, "game": g}, nil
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
			AddGame  *bool  `json:"add_game"`  // default true
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id, url?, option?|option_by?, add_game?}")
		}
		addGame := true
		if p.AddGame != nil {
			addGame = *p.AddGame
		}
		res, err := d.resolveSourceDownload(c, p.ID, p.URL, p.Option, p.OptionBy)
		if err != nil {
			return nil, err
		}
		game, src, opt := res.game, res.src, res.opt

		key := "sources/" + src.URL + "/" + game.ID
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "a download is already running for %s", game.ID)
		}
		job := fmt.Sprintf("sources-download-%d", time.Now().UnixNano())
		jobCtx, cancel := context.WithCancel(context.Background())
		if !d.ownJob(key, &installJob{id: job, cancel: cancel}) {
			cancel()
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
			defer d.endJob(key)
			result, err := sources.Download(jobCtx, dlDir, game, opt, func(pr sources.Progress) {
				emit("running", map[string]any{
					"phase": pr.Phase, "percent": pr.Percent,
					"bytes_done": pr.BytesDone, "bytes_total": pr.BytesTotal,
					"message": pr.Message,
				})
			})
			if err != nil {
				if errors.Is(err, context.Canceled) {
					d.log.Info("source download canceled", "game", game.ID)
					emit("canceled", nil)
					return
				}
				d.log.Error("source download failed", "game", game.ID, "err", err)
				emit("error", map[string]any{"message": err.Error()})
				return
			}
			emit("done", map[string]any{"percent": 100})
			if !addGame {
				return
			}
			g, aerr := d.local.Add(local.Spec{
				Title:      game.Title,
				Executable: result.Executable,
				Platform:   "Windows",
				Artwork:    coverIfLocal(result, game),
			})
			if aerr != nil {
				d.log.Error("could not register downloaded game", "game", game.ID, "err", aerr)
				return
			}
			srv.Publish("library.changed", map[string]any{"store": library.StoreLocal, "added": []string{g.ID}})
		}()
		return map[string]any{"job": job, "state": "running", "dir": filepath.Join(dlDir, sources.Slug(game.ID+"-"+game.Title))}, nil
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
	coverURL, known := d.srcs.Cover(id)
	if known {
		if coverURL != "" {
			if p, err := d.art.Fetch(ctx, coverURL); err == nil {
				path = p
			}
		}
	} else {
		lookup := d.coverURLs
		if lookup == nil {
			lookup = d.artwork.CoverURLs
		}
		urls, err := lookup(ctx, game.Title)
		if err != nil {
			d.log.Debug("source cover lookup failed", "game", id, "err", err)
		} else if len(urls) == 0 {
			_ = d.srcs.SetCover(id, "")
		} else {
			for _, candidate := range urls {
				p, err := d.art.Fetch(ctx, candidate)
				if err != nil {
					d.log.Debug("source cover fetch failed", "game", id, "url", candidate, "err", err)
					continue
				}
				path = p
				_ = d.srcs.SetCover(id, candidate)
				break
			}
		}
	}
	srv.Publish("sources.cover", map[string]any{"id": id, "path": path})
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
			return sourceDownload{game: g, src: src, opt: g.Options[idx], optIndex: idx}, nil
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
		for i, o := range sg.Options {
			if o.Title == chosen.Title && o.Title != "" {
				idx = i
				break
			}
		}
		if idx < 0 && chosen.OptionIndex >= 0 && chosen.OptionIndex < len(sg.Options) {
			idx = chosen.OptionIndex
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
			return sourceDownload{game: g, src: s, opt: g.Options[idx], optIndex: idx}, nil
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

// coverIfLocal passes the game's cover URL through; the local provider only
// accepts http(s) artwork, so empty stays empty.
func coverIfLocal(result sources.Result, game sources.Game) string {
	if strings.HasPrefix(game.Cover, "http://") || strings.HasPrefix(game.Cover, "https://") {
		return game.Cover
	}
	return ""
}
