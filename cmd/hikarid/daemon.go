package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"hikari/internal/api"
	"hikari/internal/art"
	"hikari/internal/artwork"
	"hikari/internal/ask"
	"hikari/internal/config"
	"hikari/internal/dxvk"
	"hikari/internal/engine"
	"hikari/internal/hubcap"
	"hikari/internal/launch"
	"hikari/internal/library"
	"hikari/internal/logging"
	"hikari/internal/mods"
	"hikari/internal/opti"
	"hikari/internal/providers/amazon"
	"hikari/internal/providers/demo"
	"hikari/internal/providers/epic"
	"hikari/internal/providers/gog"
	"hikari/internal/providers/heroic"
	"hikari/internal/providers/local"
	"hikari/internal/providers/scan"
	"hikari/internal/providers/steam"
	"hikari/internal/runtimes"
	"hikari/internal/secrets"
	"hikari/internal/sources"
	umuresolver "hikari/internal/umu"
	"hikari/internal/watcher"
	"hikari/internal/winemgr"
)

type daemon struct {
	log      *slog.Logger
	paths    config.Paths
	settings config.Settings
	secrets  *secrets.Store
	state    *config.StateStore
	library  *library.Service
	eng      *engine.Manager
	run      *engine.Runner
	games    *launch.Manager
	umu      *umuresolver.Resolver
	art      *art.Cache
	artwork  *artwork.Searcher
	wine     *winemgr.Manager
	started  time.Time

	logPath    string
	logRing    *logging.Ring
	version    string
	commit     string
	socketPath string
	stopFn     func()

	// baseCtx lives as long as the daemon, not as long as one client
	// connection. Long running launches are started from it so a window that
	// closes (its unix socket connection drops) cannot kill a game.
	baseCtx context.Context

	fetchMu      sync.Mutex
	fetchPending map[string]bool

	// Bounded, deduplicated on-demand artwork.covers fetcher (8 workers).
	artFetchMu      sync.Mutex
	artFetchPending map[string]bool
	artCoverSem     chan struct{}

	demo     map[string]*demo.Provider
	local    *local.Provider
	opti     opti.Manager
	mods     mods.Service
	tools    *dxvk.Installer
	runtimes *runtimes.Installer

	watchInterval time.Duration

	// scanMu guards the source toggles in settings, which the Settings row can
	// change while requests are reading them.
	scanMu sync.Mutex
	scan   *scan.Provider

	jobsMu sync.Mutex
	jobs   map[string]*installJob

	srcs               *sources.Store
	hubcapRegistry     *hubcap.Registry
	hubcapBaseURL      string // override for offline tests; empty uses hubcap.DefaultBaseURL
	slsteamManifestURL string // override for offline tests; empty uses slsteam.DefaultManifestURL
	slsteamSetupRunner func(context.Context, string, string, func(string)) error

	// Steam probes and timings for hubcap content installs (tests override).
	hubcapSteam          hubcapSteamHooks
	hubcapPollInterval   time.Duration
	hubcapSteamTimeout   time.Duration
	hubcapCommandRetry   time.Duration
	hubcapContentTimeout time.Duration
	hubcapProvisionWait  time.Duration
	hubcapStallTimeout   time.Duration

	// Lazy cover lookups for external sources. The UI asks only for the tiles
	// it shows; these fields bound and dedupe the network work behind them.
	coverMu      sync.Mutex
	coverPending map[string]bool
	coverSem     chan struct{}
	coverURLs    func(context.Context, string) ([]string, error)
	coverAssets  func(context.Context, []string) ([]string, error)

	// Resolved artwork for local Add Game covers, keyed by folded title and
	// persisted beside the source cover cache.
	artCoverMu     sync.Mutex
	artCovers      map[string]artCoverEntry
	artCoversReady bool

	modsMu         sync.Mutex
	modsJob        string
	modsCancel     context.CancelFunc
	modsSettingsAt time.Time
	modsSetupTried bool

	// Ryoni / Oni Helper plan store, chat history, live window context, and concurrent sidebar turns.
	askStore   *ask.Store
	askHistory *ask.HistoryStore
	askCtxMu   sync.Mutex
	askCtx     ask.AskContext
	askServer  *api.Server
	askChatMu  sync.Mutex
	askTurns   map[string]*askTurn

	// secretsLoaded is closed once the startup keyring read finishes. A locked
	// keyring parks that read on an unlock prompt, so secrets calls check this
	// and fail with a clear error instead of queueing behind the same prompt.
	secretsLoaded chan struct{}
}

type installJob struct {
	id     string
	cancel context.CancelFunc
}

func cacheDir() string {
	if c := os.Getenv("XDG_CACHE_HOME"); c != "" {
		return c
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	return filepath.Join(home, ".cache")
}

func newDaemon(log *slog.Logger, demoMode bool) (*daemon, error) {
	paths := config.Resolve()
	if override := os.Getenv("HIKARI_HEROIC_CONFIG"); override != "" {
		paths.HeroicConfig = override
	}
	if err := paths.Ensure(); err != nil {
		return nil, fmt.Errorf("cannot create hikari directories: %w", err)
	}
	settings, err := config.LoadSettings(paths)
	if err != nil {
		return nil, err
	}
	if settings.Library.HeroicConfig != "" {
		paths.HeroicConfig = settings.Library.HeroicConfig
	}
	state, err := config.LoadState(paths)
	if err != nil {
		if !errors.Is(err, config.ErrCorruptState) {
			return nil, err
		}
		_ = os.Rename(paths.State, paths.State+".corrupt")
		log.Error("state.json was corrupt; moved aside and started fresh", "file", paths.State+".corrupt", "err", err)
		state, err = config.LoadState(paths)
		if err != nil {
			return nil, err
		}
	}

	runner := engine.NewRunner(log)
	eng := engine.NewManager(settings.Engines, runner)

	localGames := local.New(filepath.Join(paths.DataDir, "local_games.json"))

	optiMgr := opti.Manager(opti.NewLocalManager(
		filepath.Join(paths.DataDir, "optiscaler", "versions"), nil))
	if demoMode {
		optiMgr = opti.NewFake()
	}

	var modsService mods.Service = mods.NewFake()
	if !demoMode {
		modsService = mods.New(mods.Options{
			Root:      filepath.Join(paths.DataDir, "mods"),
			Python:    settings.Mods.Python,
			Filegraph: settings.Mods.Filegraph,
			Log:       log,
			Runner:    runner,
		})
	}

	store := secrets.New(filepath.Join(paths.DataDir, "secrets.json"))

	gamesMgr := launch.NewManager(log, runner)
	gamesMgr.SetCrashLogDir(filepath.Join(paths.DataDir, "crash-logs"))

	d := &daemon{
		log:      log,
		paths:    paths,
		settings: settings,
		secrets:  store,
		state:    state,
		eng:      eng,
		run:      runner,
		games:    gamesMgr,
		umu:      umuresolver.NewResolver(filepath.Join(paths.DataDir, "umu_ids.json")),
		art:      art.New(filepath.Join(cacheDir(), "hikari", "art")),
		artwork:  artwork.New(""),
		wine:     winemgr.New(paths.DataDir),
		started:  time.Now(),

		fetchPending:    map[string]bool{},
		artFetchPending: map[string]bool{},
		artCoverSem:     make(chan struct{}, 8),
		opti:            optiMgr,
		mods:            modsService,
		local:           localGames,
		tools:           dxvk.NewInstaller(filepath.Join(paths.DataDir, "tools"), log),
		runtimes:        runtimes.NewInstaller(filepath.Join(paths.DataDir, "runtimes"), log),
		jobs:            map[string]*installJob{},
		srcs:            sources.NewStore(paths.ConfigDir, paths.DataDir),
		hubcapRegistry:  hubcap.NewRegistry(filepath.Join(paths.DataDir, "hubcap.json")),
		coverPending:    map[string]bool{},
		coverSem:        make(chan struct{}, 32),
		askStore:        ask.NewStore(""),
		askHistory:      ask.NewHistoryStore(""),
		askTurns:        map[string]*askTurn{},

		secretsLoaded: make(chan struct{}),
	}
	d.coverURLs = d.artwork.CoverURLs
	d.coverAssets = d.artwork.AssetCoverURLs

	// The scan comes first so a store's own provider (heroic, epic) wins the
	// dedupe for a game both report; scanned local games have unique keys.
	var providers []library.Provider
	if err := d.srcs.Load(); err != nil {
		log.Warn("sources.json could not be loaded", "err", err)
	}
	if err := d.hubcapRegistry.Load(); err != nil {
		log.Warn("hubcap.json could not be loaded", "err", err)
	}
	if demoMode {
		d.demo = demo.New(log)
		for _, store := range []string{
			library.StoreEpic, library.StoreGOG, library.StoreAmazon, library.StoreSteam,
		} {
			providers = append(providers, d.demo[store])
		}
		d.scan = scan.NewDemo()
		providers = append(providers, d.scan)
		log.Info("demo mode: fake providers, no engines", "games", 12)
	} else {
		d.scan = scan.New(paths.Home, d.sourceEnabled)
		providers = append(providers, d.scan)

		heroicImport := heroic.New(paths.HeroicConfig, heroicFlatpakRoot(paths.Home))
		heroicImport.Enabled = func() bool { return d.sourceEnabled(scan.SourceHeroic) }
		providers = append(providers, heroicImport)

		gogProvider := gog.New(eng, runner, paths)
		gogProvider.RunInPrefix = func(ctx context.Context, settings config.GameSettings, argv []string, installDir string) error {
			return launch.RunInPrefix(ctx, runner, settings, eng, argv, installDir)
		}
		gogProvider.SettingsFor = func(id string) config.GameSettings {
			g := library.Game{
				Store:    library.StoreGOG,
				ID:       id,
				Platform: "Windows",
				Runner:   library.RunnerGogdl,
				Source:   library.SourceHikari,
			}
			if d.library != nil {
				if found, err := d.library.Get(context.Background(), library.StoreGOG, id); err == nil {
					g = found
				}
			}
			return d.settingsFor(g)
		}
		steamProvider := steam.New()
		steamProvider.Enabled = func() bool { return d.sourceEnabled(scan.SourceSteam) }
		providers = append(providers,
			epic.New(eng, runner, paths),
			gogProvider,
			amazon.New(eng, runner, paths),
			steamProvider,
		)
	}
	providers = append(providers, &sourcesProvider{srcs: d.srcs})
	providers = append(providers, hubcap.NewProvider(d.hubcapRegistry))
	providers = append(providers, localGames)
	d.library = library.NewService(providers...)
	return d, nil
}

// heroicFlatpakRoot is the Heroic Games Launcher Flatpak config root, read
// alongside the native one so games from either install are imported.
func heroicFlatpakRoot(home string) string {
	return filepath.Join(home, ".var", "app", "com.heroicgameslauncher.hgl", "config", "heroic")
}

// loadSecrets reads the keyring off the startup path. A locked Secret Service
// makes go-keyring wait for the user to answer an unlock prompt, so this runs
// in its own goroutine once the daemon is registered: requests that do not
// need the key are answered while the read is parked, and the SteamGridDB key
// reaches the searcher when the keyring answers. The file fallback still works
// when no keyring is running.
func (d *daemon) socket() string {
	if d.socketPath != "" {
		return d.socketPath
	}
	return config.SocketPath()
}

func (d *daemon) requestShutdown() {
	if d.stopFn != nil {
		d.stopFn()
		return
	}
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
}

func (d *daemon) loadSecrets() {
	d.scanMu.Lock()
	settings := d.settings
	d.scanMu.Unlock()
	plain := settings.Library.SteamGridDBKey
	migrateSecrets(d.log, d.secrets, d.paths, &settings)
	if settings.Library.SteamGridDBKey != plain {
		d.scanMu.Lock()
		if d.settings.Library.SteamGridDBKey == plain {
			d.settings.Library.SteamGridDBKey = settings.Library.SteamGridDBKey
		}
		d.scanMu.Unlock()
	}
	if key, ok := d.secrets.Get(secrets.SteamGridDB); ok {
		d.artwork.SetKey(key)
	}
	close(d.secretsLoaded)
}

func (d *daemon) register(srv *api.Server, ctx context.Context) {
	d.baseCtx = ctx
	go d.loadSecrets()
	srv.Register("daemon.status", d.handleStatus)
	srv.Register("daemon.stop", d.handleStop)
	d.registerLibrary(srv)
	d.registerAuth(srv)
	d.registerGame(srv)
	d.registerLaunch(srv)
	d.registerLogs(srv)
	d.registerUpdate(srv)
	d.registerLocal(srv)
	d.registerScan(srv)
	d.registerArtwork(srv)
	d.registerSecrets(srv)
	d.registerSources(srv)
	d.registerSlsteam(srv)
	d.registerHubcap(srv)
	d.registerOpti(srv)
	d.registerMods(srv)
	srv.Register("engine.versions", func(c context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"engines": d.eng.Status(c)}, nil
	})
	srv.Register("library.refresh", d.handleRefresh)
	d.registerWine(srv)
	d.registerAsk(srv)
	d.watchStateFiles(ctx, srv)
	if len(d.demo) > 0 {
		if err := d.demo[library.StoreEpic].SeedArtwork(d.art); err != nil {
			d.log.Warn("demo artwork seeding failed", "err", err)
		}
	}
}

func (d *daemon) watchStateFiles(ctx context.Context, srv *api.Server) {
	interval := d.watchInterval
	if interval == 0 {
		interval = 3 * time.Second
	}
	paths := map[string]struct {
		store string
		auth  bool
	}{
		filepath.Join(d.paths.EngineEpic, "installed.json"):                                   {"epic", false},
		filepath.Join(d.paths.EngineEpic, "metadata"):                                         {"epic", false},
		filepath.Join(d.paths.EngineEpic, "user.json"):                                        {"epic", true},
		filepath.Join(d.paths.DataDir, "libraries", "gog.json"):                               {"gog", false},
		filepath.Join(d.paths.EngineGOG, "heroic_gogdl", "manifests"):                         {"gog", false},
		filepath.Join(d.paths.EngineGOG, "auth.json"):                                         {"gog", true},
		filepath.Join(d.paths.EngineAmazon, "library.json"):                                   {"amazon", false},
		filepath.Join(d.paths.EngineAmazon, "installed.json"):                                 {"amazon", false},
		filepath.Join(d.paths.EngineAmazon, "current_user.json"):                              {"amazon", true},
		filepath.Join(d.paths.HeroicConfig, "store_cache"):                                    {"heroic", false},
		filepath.Join(d.paths.HeroicConfig, "legendaryConfig", "legendary", "installed.json"): {"heroic", false},
		filepath.Join(d.paths.HeroicConfig, "gog_store", "installed.json"):                    {"heroic", false},
		filepath.Join(d.paths.HeroicConfig, "nile_config", "nile", "installed.json"):          {"heroic", false},
		filepath.Join(d.paths.HeroicConfig, "GamesConfig"):                                    {"heroic", false},
	}
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	w := watcher.New(interval, func(changed []string) {
		stores := map[string]bool{}
		authStores := map[string]bool{}
		for _, p := range changed {
			if meta, ok := paths[p]; ok {
				if meta.auth {
					authStores[meta.store] = true
				} else {
					stores[meta.store] = true
				}
			}
		}
		for store := range stores {
			srv.Publish("library.changed", map[string]any{"store": store})
		}
		for store := range authStores {
			srv.Publish("auth.changed", map[string]any{"store": store, "logged_in": d.storeLoggedIn(ctx, store)})
		}
	})
	w.Add(keys...)
	w.Snapshot()
	go w.Run(ctx)
}

func (d *daemon) handleStatus(c context.Context, params json.RawMessage) (any, error) {
	stores := make([]map[string]any, 0, len(d.library.Providers()))
	for _, p := range d.library.Providers() {
		entry := map[string]any{"store": p.Store(), "available": true}
		if auth, ok := p.(library.Authenticator); ok {
			entry["login"] = true
			st, err := auth.AuthStatus(c)
			if err == nil {
				entry["logged_in"] = st.LoggedIn
				if st.User != "" {
					entry["user"] = st.User
				}
			}
		}
		if _, ok := p.(library.Refresher); ok {
			entry["refresh"] = true
		}
		// Import sources with no sign-in say whether they exist on this PC,
		// so the Accounts page can show found or not found without knowing
		// each source. A source that cannot say leaves the field out.
		if f, ok := p.(interface{ Found() bool }); ok {
			entry["found"] = f.Found()
		}
		stores = append(stores, entry)
	}
	return map[string]any{
		"version":        version,
		"commit":         commit,
		"uptime_seconds": int(time.Since(d.started).Seconds()),
		"socket":         d.socket(),
		"stores":         stores,
		"engines":        d.eng.Status(c),
		"hubcap_enabled": d.sourceEnabled("hubcap"),
	}, nil
}

func (d *daemon) handleStop(c context.Context, params json.RawMessage) (any, error) {
	go func() {
		<-time.After(100 * time.Millisecond)
		d.log.Info("shutdown requested via IPC")
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGTERM)
	}()
	return map[string]any{}, nil
}

func (d *daemon) handleRefresh(c context.Context, params json.RawMessage) (any, error) {
	var p struct {
		Store string `json:"store"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store?}")
		}
	}
	refreshed := map[string]int{}
	failed := map[string]string{}
	for _, prov := range d.library.Providers() {
		if p.Store != "" && prov.Store() != p.Store {
			continue
		}
		// A wildcard refresh (the Store/Library Refresh button) must not
		// re-fetch every external source and rebuild its huge catalogue; the
		// Sources page refreshes those explicitly, and store="sources" still
		// works the same way.
		if p.Store == "" && prov.Store() == library.StoreSources {
			continue
		}
		r, ok := prov.(library.Refresher)
		if !ok {
			continue
		}
		n, err := r.Refresh(c)
		if err != nil {

			failed[prov.Store()] = err.Error()
			continue
		}
		refreshed[prov.Store()] = n
	}
	if p.Store != "" {
		if msg, ok := failed[p.Store]; ok {
			return nil, api.Errorf(api.CodeNotAvailable, "%s refresh failed: %s", p.Store, msg)
		}
	}
	res := map[string]any{"refreshed": refreshed}
	if len(failed) > 0 {
		res["errors"] = failed
	}
	return res, nil
}

func (d *daemon) markInstalled(store, id string, removed bool) {
	_ = d.state.UpdateEntry(store, id, func(e *config.GameEntry) {
		e.Imported = false
	})
}

func (d *daemon) beginJob(key string) bool {
	d.jobsMu.Lock()
	defer d.jobsMu.Unlock()
	if _, busy := d.jobs[key]; busy {
		return false
	}
	d.jobs[key] = &installJob{id: fmt.Sprintf("%d", time.Now().UnixNano())}
	return true
}

func (d *daemon) ownJob(key string, job *installJob) bool {
	d.jobsMu.Lock()
	defer d.jobsMu.Unlock()
	if cur, busy := d.jobs[key]; busy && cur.cancel == nil {
		d.jobs[key] = job
		return true
	}
	return false
}

func (d *daemon) endJob(key string) {
	d.jobsMu.Lock()
	defer d.jobsMu.Unlock()
	delete(d.jobs, key)
}

func (d *daemon) settingsFor(g library.Game) config.GameSettings {
	var imported *config.GameSettings
	if g.Source == library.SourceHeroicImport {
		if hp, ok := d.library.Provider(library.StoreHeroic).(library.SettingsSource); ok {
			if s, found := hp.DefaultSettings(g); found {
				imported = &s
			}
		}
	}
	if g.Source == library.SourceScanImport {
		if sp, ok := d.library.Provider("scan").(library.SettingsSource); ok {
			if s, found := sp.DefaultSettings(g); found {
				imported = &s
			}
		}
	}
	return launch.EffectiveSettings(g, d.settings.Defaults, d.state.Entry(g.Store, g.ID), imported)
}
