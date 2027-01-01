package hubcap

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"hikari/internal/atomicfile"
	"hikari/internal/library"
)

// InstalledGame is a hubcapDB title whose manifest is already in slsteam-moon.
// kept locally so the Library has real titles and covers with no network call.
type InstalledGame struct {
	AppID        string            `json:"app_id"`
	Name         string            `json:"name"`
	HeaderImage  string            `json:"header_image"`
	ManifestSize int64             `json:"manifest_size"`
	Pins         map[string]string `json:"pins,omitempty"`     // depot id -> manifest gid last synced
	DLCPins      map[string]string `json:"dlc_pins,omitempty"` // depot id -> manifest gid from DLC installs
	InstalledAt  time.Time         `json:"installed_at"`
}

// Registry persists installed hubcapDB games as JSON under Hikari's data dir.
type Registry struct {
	path  string
	mu    sync.Mutex
	games map[string]InstalledGame
}

func NewRegistry(path string) *Registry {
	return &Registry{path: path, games: map[string]InstalledGame{}}
}

func (r *Registry) Load() error {
	b, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var games []InstalledGame
	if err := json.Unmarshal(b, &games); err != nil {
		return fmt.Errorf("%s is corrupt: %w", r.path, err)
	}
	r.mu.Lock()
	r.games = make(map[string]InstalledGame, len(games))
	for _, g := range games {
		if g.AppID != "" {
			r.games[g.AppID] = g
		}
	}
	r.mu.Unlock()
	return nil
}

func (r *Registry) saveLocked() error {
	games := make([]InstalledGame, 0, len(r.games))
	for _, g := range r.games {
		games = append(games, g)
	}
	sort.Slice(games, func(i, j int) bool { return games[i].Name < games[j].Name })
	b, err := json.MarshalIndent(games, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(r.path, b)
}

func (r *Registry) Add(g InstalledGame) error {
	if g.AppID == "" {
		return fmt.Errorf("an app id is required")
	}
	if g.InstalledAt.IsZero() {
		g.InstalledAt = time.Now().UTC()
	}
	r.mu.Lock()
	r.games[g.AppID] = g
	err := r.saveLocked()
	r.mu.Unlock()
	return err
}

func (r *Registry) Remove(appID string) error {
	r.mu.Lock()
	if _, ok := r.games[appID]; !ok {
		r.mu.Unlock()
		return fmt.Errorf("no hubcap game %q", appID)
	}
	delete(r.games, appID)
	err := r.saveLocked()
	r.mu.Unlock()
	return err
}

func (r *Registry) Get(appID string) (InstalledGame, bool) {
	r.mu.Lock()
	g, ok := r.games[appID]
	r.mu.Unlock()
	return g, ok
}

func (r *Registry) List() []InstalledGame {
	r.mu.Lock()
	out := make([]InstalledGame, 0, len(r.games))
	for _, g := range r.games {
		out = append(out, g)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Provider exposes installed hubcapDB games as a Hikari store. They launch
// through Steam (RunnerSteam); the manifest came from hubcapDB.
type Provider struct {
	registry *Registry
}

func NewProvider(registry *Registry) *Provider { return &Provider{registry: registry} }

func (p *Provider) Store() string { return library.StoreHubcap }

func (p *Provider) Found() bool { return true }

func (p *Provider) List(ctx context.Context) ([]library.Game, error) {
	out := make([]library.Game, 0)
	for _, g := range p.registry.List() {
		out = append(out, toLibraryGame(g))
	}
	return out, nil
}

func (p *Provider) Get(ctx context.Context, id string) (library.Game, error) {
	g, ok := p.registry.Get(id)
	if !ok {
		return library.Game{}, fmt.Errorf("no hubcap game %q", id)
	}
	return toLibraryGame(g), nil
}

func toLibraryGame(g InstalledGame) library.Game {
	title := g.Name
	if title == "" {
		title = "App " + g.AppID
	}
	game := library.Game{
		Store:         library.StoreHubcap,
		ID:            g.AppID,
		Title:         title,
		Runner:        library.RunnerSteam,
		Source:        library.SourceHubcap,
		Platform:      "Windows",
		Installed:     true,
		CanRunOffline: false,
	}
	if g.HeaderImage != "" {
		game.Artwork = library.Artwork{Cover: g.HeaderImage, Square: g.HeaderImage}
	}
	if g.ManifestSize > 0 {
		game.Metadata = map[string]string{"manifest_size": fmt.Sprintf("%d", g.ManifestSize)}
	}
	return game
}

var _ library.Provider = (*Provider)(nil)
var _ library.GameGetter = (*Provider)(nil)
