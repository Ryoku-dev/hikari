package steam

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"hikari/internal/library"
)

type Provider struct {
	roots []string
	home  string
	// Enabled, when set, reports whether the Steam source is switched on; a
	// disabled source lists nothing. nil means always on.
	Enabled func() bool
}

func New() *Provider { return &Provider{} }

func NewWithRoots(roots ...string) *Provider { return &Provider{roots: roots} }

func (p *Provider) Store() string { return library.StoreSteam }

// Found reports whether any Steam root is on this PC. The import has no
// login to check, so daemon.status uses this to say found or not found.
func (p *Provider) Found() bool {
	for _, root := range p.steamRoots() {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (p *Provider) steamRoots() []string {
	if p.roots != nil {
		return p.roots
	}
	home := p.home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return nil
	}
	return []string{
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"),
		filepath.Join(home, "snap", "steam", "common", ".local", "share", "Steam"),
	}
}

func libraryFolders(root string) []string {
	vdfPath := filepath.Join(root, "steamapps", "libraryfolders.vdf")
	b, err := os.ReadFile(vdfPath)
	if err != nil {
		return fallbackSteamapps(root)
	}
	doc, err := parseVDF(string(b))
	if err != nil {
		return fallbackSteamapps(root)
	}
	var out []string
	for _, folder := range vdfMaps(doc, "libraryfolders") {
		path := vdfString(folder, "path")
		if path == "" {
			continue
		}
		if st, err := os.Stat(filepath.Join(path, "steamapps")); err == nil && st.IsDir() {
			out = append(out, path)
		}
	}
	if len(out) == 0 {
		return fallbackSteamapps(root)
	}
	return out
}

// fallbackSteamapps covers a fresh or partially written Steam root: the
// manifests are already there but libraryfolders.vdf is missing or unreadable.
func fallbackSteamapps(root string) []string {
	if st, err := os.Stat(filepath.Join(root, "steamapps")); err == nil && st.IsDir() {
		return []string{root}
	}
	return nil
}

func (p *Provider) List(ctx context.Context) ([]library.Game, error) {
	if p.Enabled != nil && !p.Enabled() {
		return nil, nil
	}
	var games []library.Game
	seen := map[string]bool{}
	for _, root := range p.steamRoots() {
		for _, lib := range libraryFolders(root) {
			for _, g := range gamesInLibrary(lib) {
				// The native roots are often symlinks onto one another and two
				// libraryfolders.vdf can name the same drive, so one app can be
				// read twice. The copies are the same manifest; keep the first.
				if seen[g.ID] {
					continue
				}
				seen[g.ID] = true
				games = append(games, g)
			}
		}
	}
	sort.Slice(games, func(i, j int) bool { return games[i].ID < games[j].ID })
	return games, nil
}

// steamToolAppIDs are the redistributables Steam installs alongside games:
// Steamworks Common Redistributables, the Steam Linux Runtimes, SteamVR and
// the Proton anti-cheat runtimes. They are not games and must not be listed.
var steamToolAppIDs = map[string]bool{
	"228980":  true, // Steamworks Common Redistributables
	"1070560": true, // Steam Linux Runtime 1.0
	"1391110": true, // Steam Linux Runtime 2.0 (soldier)
	"1628350": true, // Steam Linux Runtime 3.0 (sniper)
	"250820":  true, // SteamVR
	"1161040": true, // Proton BattlEye Runtime
	"1826330": true, // Proton EasyAntiCheat Runtime
}

// isSteamTool reports whether a manifest is a Proton build, a Steam runtime or
// a redistributable rather than a game. Proton versions each get a fresh appid,
// so the Proton pattern catches the ones the appid set does not know yet
// without hiding real games whose titles begin with "Proton".
func isSteamTool(appID, name string) bool {
	if steamToolAppIDs[appID] {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	if isProtonTool(lower) {
		return true
	}
	for _, prefix := range []string{"steam linux runtime", "steamworks common redistributables", "steamvr"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func isProtonTool(lower string) bool {
	if lower == "proton" {
		return true
	}
	if strings.HasPrefix(lower, "proton-") {
		return true
	}
	if !strings.HasPrefix(lower, "proton ") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(lower, "proton "))
	if rest == "" {
		return false
	}
	if rest[0] >= '0' && rest[0] <= '9' {
		return true
	}
	for _, kw := range []string{"experimental", "hotfix", "next", "battleye", "easyanticheat", "ge", "cachyos", "bleeding"} {
		if strings.HasPrefix(rest, kw) {
			return true
		}
	}
	return false
}

func gamesInLibrary(lib string) []library.Game {
	entries, err := os.ReadDir(filepath.Join(lib, "steamapps"))
	if err != nil {
		return nil
	}
	var games []library.Game
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "appmanifest_") || !strings.HasSuffix(name, ".acf") {
			continue
		}
		g, ok := parseManifest(filepath.Join(lib, "steamapps", name), lib)
		if ok {
			games = append(games, g)
		}
	}
	return games
}

func parseManifest(path, lib string) (library.Game, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return library.Game{}, false
	}
	doc, err := parseVDF(string(b))
	if err != nil {
		return library.Game{}, false
	}
	appState, ok := doc["AppState"].(map[string]any)
	if !ok {
		return library.Game{}, false
	}
	id := vdfString(appState, "appid")
	name := vdfString(appState, "name")
	if id == "" || name == "" {
		return library.Game{}, false
	}
	if isSteamTool(id, name) {
		return library.Game{}, false
	}
	installdir := vdfString(appState, "installdir")
	if installdir == "" {
		installdir = name
	}
	g := library.Game{
		Store:    library.StoreSteam,
		ID:       id,
		Title:    name,
		Runner:   library.RunnerSteam,
		Source:   library.SourceHikari,
		Platform: "Linux",
		Version:  vdfString(appState, "buildid"),
	}
	installPath := filepath.Join(lib, "steamapps", "common", installdir)
	g.InstallPath = installPath
	g.Installed = stateFlagsInstalled(vdfString(appState, "StateFlags"))
	if st, err := os.Stat(installPath); g.Installed && (err != nil || !st.IsDir()) {
		g.Installed = false
	}
	g.Artwork = steamArt(lib, id)
	return g, true
}

// Steam caches art flat or under a content hash; fall back to the CDN filenames.
func steamArt(lib, appID string) library.Artwork {
	dir := filepath.Join(lib, "appcache", "librarycache", appID)
	square := cacheImage(dir,
		"library_600x900.jpg", "library_capsule.jpg", "capsule_616x353.jpg", "header.jpg")
	cover := cacheImage(dir,
		"library_header.jpg", "header.jpg", "library_hero.jpg")
	if square == "" {
		square = fmt.Sprintf(steamArtURL, appID, "library_600x900.jpg")
	}
	if cover == "" {
		cover = fmt.Sprintf(steamArtURL, appID, "library_header.jpg")
	}
	return library.Artwork{Cover: cover, Square: square}
}

const steamArtURL = "https://cdn.akamai.steamstatic.com/steam/apps/%s/%s"

func cacheImage(dir string, names ...string) string {
	for _, name := range names {
		if p := filepath.Join(dir, name); fileExists(p) {
			return p
		}
	}
	for _, name := range names {
		matches, _ := filepath.Glob(filepath.Join(dir, "*", name))
		for _, p := range matches {
			if fileExists(p) {
				return p
			}
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// StateFlags is a bitmask: 4 means fully installed, while 2 (update
// required), 256/512/1024 (update activity) and others can be set at the same
// time. Requiring the value to be exactly 4 hides installed games that need an
// update.
func stateFlagsInstalled(value string) bool {
	flags, err := strconv.Atoi(strings.TrimSpace(value))
	return err == nil && flags&4 != 0
}

func LaunchOptions(hookDLL string) string {
	if strings.HasSuffix(strings.ToLower(strings.TrimSpace(hookDLL)), ".asi") {
		return ""
	}
	base := strings.TrimSuffix(hookDLL, ".dll")
	if base == "" {
		base = "dxgi"
	}
	return "WINEDLLOVERRIDES=" + base + "=n,b %command%"
}
