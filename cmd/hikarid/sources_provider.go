package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"hikari/internal/library"
	"hikari/internal/sources"
)

// sourcesProvider exposes the merged external-source catalogue as the
// "sources" store, so the games of every added HydraLinks catalog show up in
// the Store beside the storefront catalogues. A game offered by several
// sources appears once; its download options from every source are returned
// by InstallInfo and shown together on the title page. The provider is
// catalogue-only: downloads go through the sources.* RPCs, which extract the
// game and register it as a local title.
type sourcesProvider struct {
	srcs *sources.Store
}

func (p *sourcesProvider) Store() string { return library.StoreSources }

// Found is always true: sources are Hikari's own JSON catalogs.
func (p *sourcesProvider) Found() bool { return true }

func (p *sourcesProvider) List(ctx context.Context) ([]library.Game, error) {
	cat := p.srcs.Catalog()
	games := make([]library.Game, 0, len(cat))
	for _, g := range cat {
		games = append(games, sourceLibraryGame(g))
	}
	return games, nil
}

// Get reads one merged source title by id without listing the whole catalogue.
func (p *sourcesProvider) Get(ctx context.Context, id string) (library.Game, error) {
	g, ok := p.srcs.CatalogGame(id)
	if !ok {
		return library.Game{}, fmt.Errorf("no source game %q", id)
	}
	return sourceLibraryGame(g), nil
}

func sourceLibraryGame(g sources.Game) library.Game {
	sum := sources.SummarizeGame(g)
	meta := map[string]string{
		"download_options": strconv.Itoa(len(g.Options)),
		"auto_options":     strconv.Itoa(sum.AutoCount),
		"has_magnet":       strconv.FormatBool(sum.TorrentCount > 0),
		"has_direct":       strconv.FormatBool(sum.DirectCount > 0),
		"browser_only":     strconv.FormatBool(sum.BrowserOnly),
	}
	if len(sum.Hosts) > 0 {
		meta["mirror_hosts"] = strings.Join(sum.Hosts, ",")
	}
	game := library.Game{
		Store:         library.StoreSources,
		ID:            g.ID,
		Title:         g.Title,
		Platform:      "Windows",
		Runner:        library.RunnerNone,
		Source:        library.SourceSources,
		Installed:     false,
		CanRunOffline: true,
		Metadata:      meta,
	}
	if g.Description != "" {
		game.Metadata["description"] = g.Description
	}
	if g.Cover != "" {
		game.Artwork = library.Artwork{Cover: g.Cover, Square: g.Cover}
	}
	return game
}

func (p *sourcesProvider) InstallInfo(ctx context.Context, id, platform string) (library.InstallInfo, error) {
	g, ok := p.srcs.CatalogGame(id)
	if !ok {
		return library.InstallInfo{}, fmt.Errorf("no source game %q", id)
	}
	info := library.InstallInfo{Title: g.Title}
	for _, o := range g.Options {
		srcMirrors := o.Mirrors
		if len(srcMirrors) == 0 {
			srcMirrors = sources.BuildMirrors(o.URIs, o.URIGroups)
		}
		mirrors := make([]library.InstallMirror, 0, len(srcMirrors))
		for _, m := range srcMirrors {
			mirrors = append(mirrors, library.InstallMirror{
				URI: m.URI, Host: m.Host, Label: m.Label, Mode: m.Mode, Auto: m.Auto, Group: m.Group,
			})
		}
		info.DownloadOptions = append(info.DownloadOptions, library.InstallOption{
			SourceGameID: o.SourceGameID,
			Title:        o.Title,
			Name:         o.Name,
			Size:         o.Size,
			Source:       o.Source,
			SourceURL:    o.SourceURL,
			UploadDate:   o.UploadDate,
			Option:       o.OptionIndex,
			URIs:         o.URIs,
			URIGroups:    o.URIGroups,
			Mirrors:      mirrors,
		})
	}
	return info, nil
}

// Refresh re-fetches every added catalog, like the Sources page's refresh all.
func (p *sourcesProvider) Refresh(ctx context.Context) (int, error) {
	var lastErr error
	okCount := 0
	srcs := p.srcs.List()
	for _, src := range srcs {
		if _, err := p.srcs.Fetch(ctx, src); err != nil {
			lastErr = err
			continue
		}
		okCount++
	}
	if len(srcs) > 0 && okCount == 0 && lastErr != nil {
		return 0, lastErr
	}
	return len(p.srcs.Catalog()), nil
}

var _ library.Provider = (*sourcesProvider)(nil)
var _ library.GameGetter = (*sourcesProvider)(nil)
var _ library.InstallInfoProvider = (*sourcesProvider)(nil)
var _ library.Refresher = (*sourcesProvider)(nil)
