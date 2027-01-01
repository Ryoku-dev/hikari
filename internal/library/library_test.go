package library

import (
	"context"
	"errors"
	"testing"
)

type fakeProvider struct {
	store string
	games []Game
	err   error
}

func (f fakeProvider) Store() string { return f.store }

func (f fakeProvider) List(ctx context.Context) ([]Game, error) { return f.games, f.err }

func TestServiceListAggregatesAndSorts(t *testing.T) {
	svc := NewService(
		fakeProvider{store: StoreGOG, games: []Game{{Store: StoreGOG, ID: "2", Title: "Beta", Runner: RunnerGogdl, Source: SourceHikari}}},
		fakeProvider{store: StoreEpic, games: []Game{{Store: StoreEpic, ID: "1", Title: "Alpha", Runner: RunnerLegendary, Source: SourceHikari}}},
	)
	games, err := svc.List(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 || games[0].Title != "Alpha" || games[1].Title != "Beta" {
		t.Fatalf("bad aggregation/sort: %+v", games)
	}
}

func TestServiceListFilters(t *testing.T) {
	svc := NewService(fakeProvider{store: StoreEpic, games: []Game{
		{Store: StoreEpic, ID: "1", Title: "A", Installed: true},
		{Store: StoreEpic, ID: "2", Title: "B"},
	}})
	games, err := svc.List(context.Background(), StoreEpic, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].ID != "1" {
		t.Fatalf("installed filter failed: %+v", games)
	}
	if games, _ := svc.List(context.Background(), StoreGOG, false); len(games) != 0 {
		t.Fatalf("store filter failed: %+v", games)
	}
}

func TestServiceBrokenProviderDoesNotHideOthers(t *testing.T) {
	svc := NewService(
		fakeProvider{store: StoreGOG, err: errors.New("engine missing")},
		fakeProvider{store: StoreEpic, games: []Game{{Store: StoreEpic, ID: "1", Title: "A"}}},
	)
	games, err := svc.List(context.Background(), "", false)
	if err != nil {
		t.Fatalf("one broken provider should not fail the list: %v", err)
	}
	if len(games) != 1 {
		t.Fatalf("want 1 game from healthy provider, got %+v", games)
	}

	svc = NewService(fakeProvider{store: StoreGOG, err: errors.New("engine missing")})
	if _, err := svc.List(context.Background(), "", false); err == nil {
		t.Fatal("all-broken list should report the error")
	}
}

type countingProvider struct {
	store string
	games []Game
	lists int
}

func (p *countingProvider) Store() string { return p.store }
func (p *countingProvider) List(context.Context) ([]Game, error) {
	p.lists++
	return p.games, nil
}

type getterProvider struct {
	countingProvider
	gets int
}

func (p *getterProvider) Get(_ context.Context, id string) (Game, error) {
	p.gets++
	for _, g := range p.games {
		if g.ID == id {
			return g, nil
		}
	}
	return Game{}, errors.New("missing")
}

// The wildcard library read (window startup, Library, Now, Downloads) must
// leave the potentially huge external-source catalogue out; an explicit
// store request still lists it.
func TestServiceListWildcardSkipsSources(t *testing.T) {
	src := &countingProvider{store: StoreSources, games: []Game{
		{Store: StoreSources, ID: "hades", Title: "Hades"},
		{Store: StoreSources, ID: "hades-2", Title: "Hades II"},
	}}
	svc := NewService(
		fakeProvider{store: StoreEpic, games: []Game{{Store: StoreEpic, ID: "1", Title: "A"}}},
		src,
	)
	all, err := svc.List(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Store != StoreEpic {
		t.Fatalf("wildcard list included sources: %+v", all)
	}
	if src.lists != 0 {
		t.Fatalf("wildcard list called sources provider %d times", src.lists)
	}
	explicit, err := svc.List(context.Background(), StoreSources, false)
	if err != nil || len(explicit) != 2 || src.lists != 1 {
		t.Fatalf("explicit sources list = %+v, lists=%d, err=%v", explicit, src.lists, err)
	}
}

// library.get for a provider with the optional fast path reads one game
// without listing the whole catalogue first.
func TestServiceGetUsesFastGetter(t *testing.T) {
	p := &getterProvider{countingProvider: countingProvider{
		store: StoreSources,
		games: []Game{{Store: StoreSources, ID: "hades", Title: "Hades"}},
	}}
	svc := NewService(p)
	g, err := svc.Get(context.Background(), StoreSources, "hades")
	if err != nil || g.Title != "Hades" {
		t.Fatalf("get = %+v, %v", g, err)
	}
	if p.gets != 1 || p.lists != 0 {
		t.Fatalf("fast getter not used: gets=%d lists=%d", p.gets, p.lists)
	}
	if _, err := svc.Get(context.Background(), StoreSources, "missing"); err == nil {
		t.Fatal("missing source game should error")
	}
}

func TestServiceGet(t *testing.T) {
	svc := NewService(fakeProvider{store: StoreEpic, games: []Game{{Store: StoreEpic, ID: "1", Title: "A"}}})
	if _, err := svc.Get(context.Background(), "nope", "1"); err == nil {
		t.Fatal("unknown store should error")
	}
	if _, err := svc.Get(context.Background(), StoreEpic, "404"); err == nil {
		t.Fatal("unknown game should error")
	}
	g, err := svc.Get(context.Background(), StoreEpic, "1")
	if err != nil || g.Title != "A" {
		t.Fatalf("get failed: %v %+v", err, g)
	}
}

func TestAggregatePreservesInstalledOverUninstalled(t *testing.T) {
	svc := NewService(
		fakeProvider{store: StoreHeroic, games: []Game{{
			Store:       StoreEpic,
			ID:          "app1",
			Title:       "app1",
			Installed:   true,
			InstallPath: "/games/app1",
			Executable:  "bin/app1.exe",
			Source:      SourceHeroicImport,
			Metadata:    map[string]string{"engine_config_dir": "/heroic/legendary"},
		}}},
		fakeProvider{store: StoreEpic, games: []Game{{
			Store:     StoreEpic,
			ID:        "app1",
			Title:     "App One",
			Developer: "Studio One",
			Installed: false,
			Source:    SourceHikari,
			Artwork:   Artwork{Cover: "https://example.test/cover.jpg", Icon: "https://example.test/icon.png"},
			Metadata:  map[string]string{"other": "ignored"},
		}}},
	)
	games, err := svc.List(context.Background(), "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 {
		t.Fatalf("want 1 merged game, got %+v", games)
	}
	g := games[0]
	if !g.Installed || g.InstallPath != "/games/app1" || g.Executable != "bin/app1.exe" || g.Source != SourceHeroicImport {
		t.Fatalf("uninstalled store entry overwrote installed game: %+v", g)
	}
	if g.Metadata["engine_config_dir"] != "/heroic/legendary" {
		t.Fatalf("installed metadata lost: %+v", g.Metadata)
	}
	if g.Title != "App One" || g.Developer != "Studio One" || g.Artwork.Cover != "https://example.test/cover.jpg" {
		t.Fatalf("missing display metadata not merged: %+v", g)
	}
}
