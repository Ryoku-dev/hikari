package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/artwork"
	"hikari/internal/library"
	"hikari/internal/providers/local"
)

func (d *daemon) registerLocal(srv *api.Server) {
	srv.Register("game.add_local", func(c context.Context, params json.RawMessage) (any, error) {
		var p local.Spec
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {title, executable, platform, args?, artwork?}")
		}
		g, err := d.local.Add(p)
		if err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		srv.Publish("library.changed", map[string]any{"store": library.StoreLocal, "added": []string{g.ID}})
		return g, nil
	})
	srv.Register("game.remove_local", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		if err := d.local.Remove(p.ID); err != nil {
			return nil, api.Errorf(api.CodeNotFound, "%s", err)
		}
		srv.Publish("library.changed", map[string]any{"store": library.StoreLocal, "removed": []string{p.ID}})
		return map[string]any{}, nil
	})
}

func (d *daemon) registerArtwork(srv *api.Server) {
	srv.Register("artwork.search", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Title string `json:"title"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {title}")
		}
		// Demo mode has no network: offer the seeded demo covers so the add
		// game flow can be exercised offline.
		if len(d.demo) > 0 {
			cands := d.demoArtwork(p.Title)
			if cands == nil {
				cands = []artwork.Candidate{}
			}
			return map[string]any{"candidates": cands}, nil
		}
		cands, err := d.artwork.Search(c, p.Title)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if cands == nil {
			cands = []artwork.Candidate{}
		}
		return map[string]any{"candidates": cands}, nil
	})

	// artwork.cover resolves one title (or a manually chosen URL) to a cover
	// image in the durable artwork cache and remembers the choice, so Add Game
	// shows a local file at once and repeat searches stay offline.
	srv.Register("artwork.cover", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if err := json.Unmarshal(params, &p); err != nil ||
			(strings.TrimSpace(p.Title) == "" && strings.TrimSpace(p.URL) == "") {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {title?} or {url?}")
		}
		ctx, cancel := context.WithTimeout(c, 25*time.Second)
		defer cancel()
		res, err := d.resolveArtworkCover(ctx, p.Title, p.URL)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return res, nil
	})
}

// demoArtwork matches the demo library by title and offers each game's seeded
// cover, so cover search works without a SteamGridDB key or a network.
func (d *daemon) demoArtwork(title string) []artwork.Candidate {
	q := strings.ToLower(strings.TrimSpace(title))
	var out []artwork.Candidate
	for _, p := range d.demo {
		games, err := p.List(context.Background())
		if err != nil {
			continue
		}
		for _, g := range games {
			if q != "" && !strings.Contains(strings.ToLower(g.Title), q) {
				continue
			}
			cover := d.cachedPath(g.Artwork.Cover)
			if cover == "" {
				continue
			}
			out = append(out, artwork.Candidate{
				ID: g.ID, Name: g.Title, Source: "demo",
				Covers: []artwork.Cover{{URL: cover, Thumb: cover, Width: 600, Height: 900}},
			})
		}
	}
	return out
}
