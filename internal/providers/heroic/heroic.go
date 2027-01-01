package heroic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hikari/internal/config"
	"hikari/internal/library"
	"hikari/internal/providers/common"
)

type fileStamp struct {
	modTime time.Time
	size    int64
}

type cachedFile struct {
	stamp fileStamp
	value any
}

type Importer struct {
	roots []string
	// Enabled, when set, reports whether the Heroic source is switched on; a
	// disabled source lists nothing. nil means always on.
	Enabled func() bool

	mu        sync.Mutex
	cache     map[string]library.Game
	fileCache map[string]cachedFile
}

// New reads one or more Heroic config roots, native first and Flatpak after.
// Games are merged by key so a title present in both roots appears once.
func New(roots ...string) *Importer {
	return &Importer{
		roots:     roots,
		cache:     map[string]library.Game{},
		fileCache: map[string]cachedFile{},
	}
}

func (i *Importer) getCached(path string, stamp fileStamp) (any, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.fileCache == nil {
		return nil, false
	}
	entry, ok := i.fileCache[path]
	if !ok || entry.stamp != stamp {
		return nil, false
	}
	return entry.value, true
}

func (i *Importer) putCached(path string, stamp fileStamp, value any) {
	i.mu.Lock()
	if i.fileCache == nil {
		i.fileCache = map[string]cachedFile{}
	}
	i.fileCache[path] = cachedFile{stamp: stamp, value: value}
	i.mu.Unlock()
}

func (i *Importer) dropCached(path string) {
	i.mu.Lock()
	delete(i.fileCache, path)
	i.mu.Unlock()
}

func (i *Importer) Store() string { return library.StoreHeroic }

// Found reports whether any of Heroic's config trees (native or Flatpak) is on
// this PC. The import has no login to check, so daemon.status uses this to say
// found or not found.
func (i *Importer) Found() bool {
	for _, root := range i.roots {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

type HeroicGameInfo struct {
	AppName     string `json:"app_name"`
	Runner      string `json:"runner"`
	Title       string `json:"title"`
	Developer   string `json:"developer"`
	IsInstalled bool   `json:"is_installed"`
	Install     struct {
		InstallPath string     `json:"install_path"`
		Platform    string     `json:"platform"`
		Version     string     `json:"version"`
		Executable  string     `json:"executable"`
		InstallSize heroicSize `json:"install_size"`
		IsDLC       bool       `json:"is_dlc"`
	} `json:"install"`
	ArtCover      string `json:"art_cover"`
	ArtSquare     string `json:"art_square"`
	ArtLogo       string `json:"art_logo"`
	ArtIcon       string `json:"art_icon"`
	FolderName    string `json:"folder_name"`
	CloudSave     bool   `json:"cloud_save_enabled"`
	CanRunOffline bool   `json:"canRunOffline"`
	Namespace     string `json:"namespace"`
	StoreURL      string `json:"store_url"`
	IsLinuxNative bool   `json:"is_linux_native"`
	IsMacNative   bool   `json:"is_mac_native"`
}

var runnerToStore = map[string]string{
	"legendary": library.StoreEpic,
	"gog":       library.StoreGOG,
	"nile":      library.StoreAmazon,
}

func (i *Importer) List(ctx context.Context) ([]library.Game, error) {
	if i.Enabled != nil && !i.Enabled() {
		return nil, nil
	}
	games := map[string]library.Game{}
	// convert() drops DLCs, but installed.json still lists them. Remember
	// their keys so the install merge does not resurrect them as phantom
	// standalone games titled with a raw app id.
	dlc := map[string]bool{}
	for _, root := range i.roots {
		i.listRoot(root, games, dlc)
	}

	out := make([]library.Game, 0, len(games))
	for _, g := range games {
		out = append(out, g)
	}
	i.mu.Lock()
	i.cache = games
	i.mu.Unlock()
	return out, nil
}

// listRoot reads one Heroic config root. A broken or missing file in this root
// is skipped so it cannot hide the games in another root.
func (i *Importer) listRoot(root string, games map[string]library.Game, dlc map[string]bool) {
	for cacheFile, runner := range map[string]string{
		"legendary_library.json": "legendary",
		"gog_library.json":       "gog",
		"nile_library.json":      "nile",
	} {
		path := filepath.Join(root, "store_cache", cacheFile)
		entries, err := i.readCachedGameInfos(path, cacheListKey(runner))
		if err != nil {
			slog.Warn("heroic: skipping unreadable library cache", "file", cacheFile, "err", err)
			continue
		}
		for _, e := range entries {
			if store, ok := runnerToStore[runner]; ok && e.IsDLCCheck() && e.AppName != "" {
				dlc[store+"/"+e.AppName] = true
			}
			g, ok := i.convert(e, runner, root)
			if !ok {
				continue
			}
			if prev, exists := games[g.Key()]; exists && prev.Installed && !g.Installed {
				continue
			}
			games[g.Key()] = g
		}
	}

	i.mergeLegendaryInstalled(root, games, dlc)
	i.mergeGOGInstalled(root, games, dlc)
	i.mergeNileInstalled(root, games, dlc)
	i.mergeSideload(root, games)
}

func (i *Importer) convert(e HeroicGameInfo, runner, root string) (library.Game, bool) {
	store, ok := runnerToStore[runner]
	if !ok || e.AppName == "" || e.IsDLCCheck() {
		return library.Game{}, false
	}
	g := library.Game{
		Store:         store,
		ID:            e.AppName,
		Title:         e.Title,
		Developer:     e.Developer,
		Installed:     e.IsInstalled,
		InstallPath:   e.Install.InstallPath,
		Platform:      e.Install.Platform,
		Version:       e.Install.Version,
		Executable:    e.Install.Executable,
		InstallSize:   string(e.Install.InstallSize),
		IsDLC:         e.Install.IsDLC,
		Runner:        runnerName(store),
		Source:        library.SourceHeroicImport,
		CloudSaves:    e.CloudSave,
		CanRunOffline: e.CanRunOffline,
	}
	g.Artwork = library.Artwork{
		Cover:  e.ArtCover,
		Square: e.ArtSquare,
		Logo:   e.ArtLogo,
		Icon:   e.ArtIcon,
	}
	g.Metadata = map[string]string{}
	if e.Namespace != "" {
		g.Metadata["namespace"] = e.Namespace
	}
	if e.StoreURL != "" {
		g.Metadata["store_url"] = e.StoreURL
	}
	setEngineConfigMeta(&g, root)
	if len(g.Metadata) == 0 {
		g.Metadata = nil
	}
	return g, true
}

func setEngineConfigMeta(g *library.Game, root string) {
	if root == "" {
		return
	}
	if g.Metadata == nil {
		g.Metadata = map[string]string{}
	}
	switch g.Store {
	case library.StoreEpic:
		g.Metadata["engine_config_dir"] = filepath.Join(root, "legendaryConfig", "legendary")
	case library.StoreGOG:
		g.Metadata["engine_config_dir"] = filepath.Join(root, "gog_store")
		g.Metadata["gog_auth_config"] = filepath.Join(root, "gog_store", "auth.json")
	case library.StoreAmazon:
		g.Metadata["engine_config_dir"] = filepath.Join(root, "nile_config", "nile")
	}
}

func (e HeroicGameInfo) IsDLCCheck() bool { return e.Install.IsDLC }

func runnerName(store string) string {
	switch store {
	case library.StoreEpic:
		return library.RunnerLegendary
	case library.StoreGOG:
		return library.RunnerGogdl
	case library.StoreAmazon:
		return library.RunnerNile
	}
	return library.RunnerNone
}

// cacheListKey names the CacheStore field that holds a store's library. Heroic
// writes "games" for GOG and "library" for legendary and nile.
func cacheListKey(runner string) string {
	if runner == "gog" {
		return "games"
	}
	return "library"
}

func (i *Importer) readCachedGameInfos(path, listKey string) ([]HeroicGameInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		i.dropCached(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("heroic: read %s: %w", path, err)
	}
	stamp := fileStamp{modTime: info.ModTime(), size: info.Size()}
	if cached, ok := i.getCached(path, stamp); ok {
		return cached.([]HeroicGameInfo), nil
	}
	entries, err := readHeroicGameInfos(path, listKey)
	if err != nil {
		i.dropCached(path)
		return nil, err
	}
	i.putCached(path, stamp, entries)
	return entries, nil
}

// readHeroicGameInfos decodes a Heroic store cache. Heroic wraps the entries in
// a CacheStore object ({"library":[...],"__timestamp.library":"..."} for
// legendary and nile, {"games":[...]} for gog); older caches and our fixtures
// are a bare array, so fall back to that. An empty cache is "{}", not "[]".
func readHeroicGameInfos(path, listKey string) ([]HeroicGameInfo, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("heroic: read %s: %w", path, err)
	}
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(b, &wrapper); err == nil {
		raw, ok := wrapper[listKey]
		if !ok {
			return nil, nil
		}
		var entries []HeroicGameInfo
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("heroic: %s: %w", path, err)
		}
		return entries, nil
	}
	var entries []HeroicGameInfo
	if err := json.Unmarshal(b, &entries); err != nil {
		return nil, fmt.Errorf("heroic: %s: %w", path, err)
	}
	return entries, nil
}

// heroicSize is the install size Heroic records. legendary writes an integer
// number of bytes; older Heroic releases wrote a readable string ("5 GiB").
// Both are accepted so one odd value cannot fail a whole file.
type heroicSize string

func (s *heroicSize) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	switch {
	case raw == "", raw == "null":
		return nil
	case raw[0] == '"':
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			*s = ""
			return nil
		}
		*s = heroicSize(v)
	default:
		if f, err := strconv.ParseFloat(raw, 64); err == nil {
			*s = heroicSize(common.HumanSize(f))
		}
	}
	return nil
}

type legendaryInstalledEntry struct {
	InstallPath string     `json:"install_path"`
	Executable  string     `json:"executable"`
	Version     string     `json:"version"`
	Platform    string     `json:"platform"`
	InstallSize heroicSize `json:"install_size"`
}

func (i *Importer) mergeLegendaryInstalled(root string, games map[string]library.Game, dlc map[string]bool) {
	path := filepath.Join(root, "legendaryConfig", "legendary", "installed.json")
	info, err := os.Stat(path)
	if err != nil {
		i.dropCached(path)
		return
	}
	stamp := fileStamp{modTime: info.ModTime(), size: info.Size()}
	var installed map[string]legendaryInstalledEntry
	if cached, ok := i.getCached(path, stamp); ok {
		installed = cached.(map[string]legendaryInstalledEntry)
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			i.dropCached(path)
			return
		}
		if json.Unmarshal(b, &installed) != nil {
			i.dropCached(path)
			return
		}
		i.putCached(path, stamp, installed)
	}
	for app, meta := range installed {
		key := library.StoreEpic + "/" + app
		if dlc[key] {
			continue
		}
		if g, ok := games[key]; ok {
			g.Installed = true
			if g.InstallPath == "" {
				g.InstallPath = meta.InstallPath
			}
			if g.Executable == "" {
				g.Executable = meta.Executable
			}
			if g.Platform == "" {
				g.Platform = meta.Platform
			}
			if g.Version == "" {
				g.Version = meta.Version
			}
			if g.InstallSize == "" {
				g.InstallSize = string(meta.InstallSize)
			}
			setEngineConfigMeta(&g, root)
			games[key] = g
			continue
		}
		g := library.Game{
			Store: library.StoreEpic, ID: app, Title: app,
			Installed: true, InstallPath: meta.InstallPath,
			Platform: meta.Platform, Version: meta.Version,
			Executable: meta.Executable, InstallSize: string(meta.InstallSize),
			Runner: library.RunnerLegendary, Source: library.SourceHeroicImport,
		}
		setEngineConfigMeta(&g, root)
		games[key] = g
	}
}

type gogInstalledEntry struct {
	AppName     string `json:"appName"`
	InstallPath string `json:"install_path"`
	Platform    string `json:"platform"`
	Version     string `json:"version"`
	Executable  string `json:"executable"`
}

func (i *Importer) mergeGOGInstalled(root string, games map[string]library.Game, dlc map[string]bool) {
	path := filepath.Join(root, "gog_store", "installed.json")
	info, err := os.Stat(path)
	if err != nil {
		i.dropCached(path)
		return
	}
	stamp := fileStamp{modTime: info.ModTime(), size: info.Size()}
	var records []gogInstalledEntry
	if cached, ok := i.getCached(path, stamp); ok {
		records = cached.([]gogInstalledEntry)
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			i.dropCached(path)
			return
		}
		var wrapper struct {
			Installed []gogInstalledEntry `json:"installed"`
		}
		if json.Unmarshal(b, &wrapper) != nil {
			i.dropCached(path)
			return
		}
		records = wrapper.Installed
		i.putCached(path, stamp, records)
	}
	for _, meta := range records {
		if meta.AppName == "" {
			continue
		}
		key := library.StoreGOG + "/" + meta.AppName
		if dlc[key] {
			continue
		}
		if g, ok := games[key]; ok {
			g.Installed = true
			if g.InstallPath == "" {
				g.InstallPath = meta.InstallPath
			}
			if g.Executable == "" {
				g.Executable = meta.Executable
			}
			if g.Platform == "" {
				g.Platform = meta.Platform
			}
			if g.Version == "" {
				g.Version = meta.Version
			}
			setEngineConfigMeta(&g, root)
			games[key] = g
			continue
		}
		g := library.Game{
			Store: library.StoreGOG, ID: meta.AppName, Title: meta.AppName,
			Installed: true, InstallPath: meta.InstallPath,
			Platform: meta.Platform, Version: meta.Version,
			Executable: meta.Executable,
			Runner:     library.RunnerGogdl, Source: library.SourceHeroicImport,
		}
		setEngineConfigMeta(&g, root)
		games[key] = g
	}
}

type nileInstalledEntry struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	Path    string `json:"path"`
}

func (i *Importer) mergeNileInstalled(root string, games map[string]library.Game, dlc map[string]bool) {
	path := filepath.Join(root, "nile_config", "nile", "installed.json")
	info, err := os.Stat(path)
	if err != nil {
		i.dropCached(path)
		return
	}
	stamp := fileStamp{modTime: info.ModTime(), size: info.Size()}
	var installed []nileInstalledEntry
	if cached, ok := i.getCached(path, stamp); ok {
		installed = cached.([]nileInstalledEntry)
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			i.dropCached(path)
			return
		}
		if json.Unmarshal(b, &installed) != nil {
			i.dropCached(path)
			return
		}
		i.putCached(path, stamp, installed)
	}
	for _, meta := range installed {
		if meta.ID == "" {
			continue
		}
		key := library.StoreAmazon + "/" + meta.ID
		if dlc[key] {
			continue
		}
		if g, ok := games[key]; ok {
			g.Installed = true
			if g.InstallPath == "" {
				g.InstallPath = meta.Path
			}
			if g.Platform == "" {
				g.Platform = "Windows"
			}
			if g.Version == "" {
				g.Version = meta.Version
			}
			setEngineConfigMeta(&g, root)
			games[key] = g
			continue
		}
		g := library.Game{
			Store: library.StoreAmazon, ID: meta.ID, Title: meta.ID,
			Installed: true, InstallPath: meta.Path,
			Platform: "Windows", Version: meta.Version,
			Runner: library.RunnerNile, Source: library.SourceHeroicImport,
		}
		setEngineConfigMeta(&g, root)
		games[key] = g
	}
}

func (i *Importer) DefaultSettings(g library.Game) (config.GameSettings, bool) {
	switch g.Store {
	case library.StoreEpic, library.StoreGOG, library.StoreAmazon, library.StoreLocal:
	default:
		return config.GameSettings{}, false
	}
	for _, root := range i.roots {
		if s, found := defaultSettingsInRoot(root, g); found {
			return s, true
		}
	}
	return config.GameSettings{}, false
}

func defaultSettingsInRoot(root string, g library.Game) (config.GameSettings, bool) {
	path := filepath.Join(root, "GamesConfig", g.ID+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return config.GameSettings{}, false
	}
	var wrapper map[string]json.RawMessage
	if json.Unmarshal(b, &wrapper) != nil {
		return config.GameSettings{}, false
	}
	raw, ok := wrapper[g.ID]
	if !ok {
		return config.GameSettings{}, false
	}
	var hs heroicGameSettings
	if json.Unmarshal(raw, &hs) != nil {
		return config.GameSettings{}, false
	}
	return hs.toGameSettings(), true
}

type heroicGameSettings struct {
	WinePrefix  string `json:"winePrefix"`
	WineVersion *struct {
		Bin  string `json:"bin"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"wineVersion"`
	TargetExe         string `json:"targetExe"`
	LauncherArgs      string `json:"launcherArgs"`
	EnviromentOptions []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"enviromentOptions"`
	WrapperOptions []struct {
		Exe  string `json:"exe"`
		Args string `json:"args"`
	} `json:"wrapperOptions"`
	UseGameMode            bool   `json:"useGameMode"`
	ShowMangohud           bool   `json:"showMangohud"`
	EnableEsync            bool   `json:"enableEsync"`
	EnableFsync            bool   `json:"enableFsync"`
	EnableFSR              bool   `json:"enableFSR"`
	MaxSharpness           *int   `json:"maxSharpness"`
	AutoInstallDxvk        bool   `json:"autoInstallDxvk"`
	AutoInstallVkd3d       bool   `json:"autoInstallVkd3d"`
	AutoInstallDxvkNvapi   bool   `json:"autoInstallDxvkNvapi"`
	EacRuntime             bool   `json:"eacRuntime"`
	BattlEyeRuntime        bool   `json:"battlEyeRuntime"`
	NvidiaPrime            bool   `json:"nvidiaPrime"`
	OfflineMode            bool   `json:"offlineMode"`
	DisableUMU             bool   `json:"disableUMU"`
	Language               string `json:"language"`
	BeforeLaunchScriptPath string `json:"beforeLaunchScriptPath"`
	AfterLaunchScriptPath  string `json:"afterLaunchScriptPath"`
}

func (h heroicGameSettings) toGameSettings() config.GameSettings {
	s := config.GameSettings{
		WinePrefix:           h.WinePrefix,
		TargetExe:            h.TargetExe,
		LauncherArgs:         h.LauncherArgs,
		UseGameMode:          h.UseGameMode,
		ShowMangoHud:         h.ShowMangohud,
		EnableEsync:          h.EnableEsync,
		EnableFsync:          h.EnableFsync,
		EnableFSR:            h.EnableFSR,
		AutoInstallDxvk:      h.AutoInstallDxvk,
		AutoInstallVkd3d:     h.AutoInstallVkd3d,
		AutoInstallDxvkNvapi: h.AutoInstallDxvkNvapi,
		EacRuntime:           h.EacRuntime,
		BattlEyeRuntime:      h.BattlEyeRuntime,
		NvidiaPrime:          h.NvidiaPrime,
		OfflineMode:          h.OfflineMode,
		DisableUMU:           h.DisableUMU,
		Language:             h.Language,
		BeforeScript:         h.BeforeLaunchScriptPath,
		AfterScript:          h.AfterLaunchScriptPath,
	}
	if h.MaxSharpness != nil {
		s.MaxSharpness = *h.MaxSharpness
	}
	if h.WineVersion != nil {
		s.WineVersion = config.WineVersion{
			Bin: h.WineVersion.Bin, Name: h.WineVersion.Name, Type: h.WineVersion.Type,
		}
	}
	for _, e := range h.EnviromentOptions {
		s.Environment = append(s.Environment, config.EnvVar{Key: e.Key, Value: e.Value})
	}
	for _, w := range h.WrapperOptions {
		s.Wrappers = append(s.Wrappers, config.Wrapper{Exe: w.Exe, Args: w.Args})
	}
	return s
}

func (i *Importer) Root() string {
	if len(i.roots) > 0 {
		return i.roots[0]
	}
	return ""
}

// mergeSideload imports Heroic's manually added games. They have no store, so
// they become local games launched with the exe and Wine prefix Heroic records
// for them in GamesConfig.
func (i *Importer) mergeSideload(root string, games map[string]library.Game) {
	path := filepath.Join(root, "sideload_apps", "library.json")
	info, err := os.Stat(path)
	if err != nil {
		i.dropCached(path)
		return
	}
	stamp := fileStamp{modTime: info.ModTime(), size: info.Size()}
	var entries []HeroicGameInfo
	if cached, ok := i.getCached(path, stamp); ok {
		entries = cached.([]HeroicGameInfo)
	} else {
		b, err := os.ReadFile(path)
		if err != nil {
			i.dropCached(path)
			return
		}
		var wrapper struct {
			Games []HeroicGameInfo `json:"games"`
		}
		if json.Unmarshal(b, &wrapper) != nil {
			i.dropCached(path)
			return
		}
		entries = wrapper.Games
		i.putCached(path, stamp, entries)
	}
	for _, e := range entries {
		if e.AppName == "" || e.IsDLCCheck() {
			continue
		}
		title := e.Title
		if title == "" {
			title = e.AppName
		}
		installPath := e.Install.InstallPath
		if installPath == "" {
			installPath = e.FolderName
		}
		platform := e.Install.Platform
		if platform == "" {
			platform = "Windows"
		}
		g := library.Game{
			Store:         library.StoreLocal,
			ID:            e.AppName,
			Title:         title,
			Installed:     e.IsInstalled,
			InstallPath:   installPath,
			Platform:      platform,
			Executable:    e.Install.Executable,
			Runner:        library.RunnerLocal,
			Source:        library.SourceHeroicImport,
			CanRunOffline: e.CanRunOffline,
		}
		g.Artwork = library.Artwork{Cover: e.ArtCover, Square: e.ArtSquare}
		if prev, exists := games[g.Key()]; exists && prev.Installed && !g.Installed {
			continue
		}
		games[g.Key()] = g
	}
}
