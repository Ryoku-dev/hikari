// Package scan imports installed games from launchers Hikari does not manage
// itself: a standalone legendary, TwinTail, Lutris and Bottles. It only reads
// those launchers' files; it never writes them and never launches anything.
// Each source is independent, so a missing or broken file in one launcher does
// not stop the others.
package scan

import (
	"context"
	"os"
	"path/filepath"

	"hikari/internal/config"
	"hikari/internal/library"
)

// The source ids the Settings row lists and the toggles key on. Steam and
// Heroic have their own providers; scan detects them for the row and reads the
// other four itself.
const (
	SourceSteam     = "steam"
	SourceHeroic    = "heroic"
	SourceLegendary = "legendary"
	SourceTwinTail  = "twintail"
	SourceLutris    = "lutris"
	SourceBottles   = "bottles"
)

// SourceInfo is one row of the Settings "game sources" list.
type SourceInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Found   bool   `json:"found"`
	Enabled bool   `json:"enabled"`
}

type Provider struct {
	home    string
	enabled func(source string) bool
	demo    bool
}

// New reads the launchers under home. enabled reports whether a source is
// switched on; nil means every source is on.
func New(home string, enabled func(source string) bool) *Provider {
	return &Provider{home: home, enabled: enabled}
}

// NewDemo is the demo daemon's scan: sample games and sources, no real files.
func NewDemo() *Provider { return &Provider{demo: true} }

func (p *Provider) Store() string { return "scan" }

func (p *Provider) on(source string) bool {
	return p.enabled == nil || p.enabled(source)
}

func (p *Provider) List(ctx context.Context) ([]library.Game, error) {
	if p.demo {
		// The demo library is the fake stores' own games; the demo scan only
		// contributes the Settings source list, so it adds no titles here.
		return nil, nil
	}
	var games []library.Game
	if p.on(SourceLegendary) {
		games = append(games, p.legendary()...)
	}
	if p.on(SourceTwinTail) {
		games = append(games, p.twintail()...)
	}
	if p.on(SourceLutris) {
		games = append(games, p.lutris()...)
	}
	if p.on(SourceBottles) {
		games = append(games, p.bottles()...)
	}
	return games, nil
}

// DefaultSettings hands the launch pipeline the Wine prefix the owning
// launcher recorded for a scanned game, carried in its metadata.
func (p *Provider) DefaultSettings(g library.Game) (config.GameSettings, bool) {
	if prefix := g.Metadata["wine_prefix"]; prefix != "" {
		return config.GameSettings{WinePrefix: prefix}, true
	}
	return config.GameSettings{}, false
}

// Sources reports every launcher, whether it is present on this machine and
// whether it is switched on, for the Settings row.
func (p *Provider) Sources() []SourceInfo {
	if p.demo {
		return demoSources()
	}
	found := map[string]bool{
		SourceSteam:     steamPresent(p.home),
		SourceHeroic:    heroicPresent(p.home),
		SourceLegendary: fileExists(filepath.Join(p.home, ".config", "legendary", "installed.json")),
		SourceTwinTail:  twintailPresent(p.home),
		SourceLutris:    lutrisPresent(p.home),
		SourceBottles:   bottlesPresent(p.home),
	}
	names := map[string]string{
		SourceSteam:     "Steam",
		SourceHeroic:    "Heroic",
		SourceLegendary: "legendary",
		SourceTwinTail:  "TwinTail",
		SourceLutris:    "Lutris",
		SourceBottles:   "Bottles",
	}
	order := []string{SourceSteam, SourceHeroic, SourceLegendary, SourceTwinTail, SourceLutris, SourceBottles}
	out := make([]SourceInfo, 0, len(order))
	for _, id := range order {
		out = append(out, SourceInfo{ID: id, Name: names[id], Found: found[id], Enabled: p.on(id)})
	}
	return out
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func steamPresent(home string) bool {
	for _, root := range []string{
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"),
		filepath.Join(home, "snap", "steam", "common", ".local", "share", "Steam"),
	} {
		if dirExists(root) {
			return true
		}
	}
	return false
}

func heroicPresent(home string) bool {
	return dirExists(filepath.Join(home, ".config", "heroic")) ||
		dirExists(filepath.Join(home, ".var", "app", "com.heroicgameslauncher.hgl", "config", "heroic"))
}
