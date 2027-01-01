package launch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"hikari/internal/config"
	"hikari/internal/engine"
	"hikari/internal/library"
)

type Plan struct {
	Argv         []string                        `json:"argv"`
	Env          map[string]string               `json:"env"`
	Cwd          string                          `json:"cwd,omitempty"`
	Exe          string                          `json:"exe,omitempty"`
	Engine       string                          `json:"engine"`
	WineType     string                          `json:"wine_type"`
	Diagnostic   bool                            `json:"diagnostic,omitempty"`
	BeforeScript string                          `json:"before_script,omitempty"`
	AfterScript  string                          `json:"after_script,omitempty"`
	Prepare      func(ctx context.Context) error `json:"-"`
	Prefix       string                          `json:"-"`
	Sidecars     []Sidecar                       `json:"sidecars,omitempty"`
}

type Sidecar struct {
	Name string            `json:"name"`
	Argv []string          `json:"argv"`
	Env  map[string]string `json:"env,omitempty"`
}

func (p *Plan) EnvDiff() string {
	keys := make([]string, 0, len(p.Env))
	for k := range p.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+p.Env[k])
	}
	return strings.Join(lines, "\n")
}

type Options struct {
	Args          []string
	UmuID         string
	AppIDOverride string
	Diagnostic    bool
	// ModOverrides are Wine DLL overrides the installed mods need (proxy DLLs
	// such as version.dll or winmm.dll only load when forced to native).
	ModOverrides map[string]string
}

func Build(game library.Game, settings config.GameSettings, paths config.Paths, eng *engine.Manager, opts Options) (*Plan, error) {
	plan := &Plan{
		Engine:       game.Runner,
		Diagnostic:   opts.Diagnostic,
		BeforeScript: strings.TrimSpace(settings.BeforeScript),
		AfterScript:  strings.TrimSpace(settings.AfterScript),
	}

	native := isNative(game)
	if native {
		plan.WineType = WineNative
	} else {
		wt, err := selectWine(settings, eng)
		if err != nil {
			return nil, err
		}
		plan.WineType = wt
		plan.Prefix = settings.WinePrefix
	}

	var wineBin string
	if !native && plan.WineType == WinePlain {
		wineBin = settings.WineVersion.Bin
		if wineBin == "" {
			var err error
			wineBin, err = eng.Require(engine.Wine)
			if err != nil {
				return nil, err
			}
		}
	}

	env := WrapperEnv(game.Store, game.ID)
	if opts.UmuID != "" {
		env["GAMEID"] = opts.UmuID
	}
	SetupEnvVars(settings, game.InstallPath, env)
	var userDLLOverride string
	hasUserDLLOverride := false
	userKeys := make(map[string]bool, len(settings.Environment))
	for _, e := range settings.Environment {
		if e.Key == "" {
			continue
		}
		if strings.EqualFold(e.Key, "WINEDLLOVERRIDES") {
			userDLLOverride = strings.Trim(e.Value, `"'`)
			hasUserDLLOverride = true
			if e.Key != "WINEDLLOVERRIDES" {
				delete(env, e.Key)
			}
			continue
		}
		userKeys[e.Key] = true
	}
	if hasUserDLLOverride {
		env["WINEDLLOVERRIDES"] = userDLLOverride
	}
	if !native {
		wineEnv, err := SetupWineEnvVars(settings, plan.WineType, game.ID, userHomeDir())
		if err != nil {
			return nil, err
		}
		for k, v := range wineEnv {
			if strings.EqualFold(k, "WINEDLLOVERRIDES") {
				env[k] = v
				continue
			}
			if userKeys[k] {
				continue
			}
			env[k] = v
		}
		SetupWineLibEnv(settings, plan.WineType, wineBin, env)
		MergeDLLOverrides(env, opts.ModOverrides)
		if gamescopeActive(settings) && !gamescopeExposesWayland(settings) {
			if !userKeys["PROTON_ENABLE_WAYLAND"] {
				delete(env, "PROTON_ENABLE_WAYLAND")
			}
			if !userKeys["PROTON_ENABLE_HDR"] {
				delete(env, "PROTON_ENABLE_HDR")
			}
		}
		if settings.EacRuntime {
			env["PROTON_EAC_RUNTIME"] = filepath.Join(paths.DataDir, "runtimes", "eac_runtime")
		}
		if settings.BattlEyeRuntime {
			env["PROTON_BATTLEYE_RUNTIME"] = filepath.Join(paths.DataDir, "runtimes", "battleye_runtime")
		}
	}

	if e, ok := engineForRunner(game.Runner); ok {
		for k, v := range engine.EnvFor(e, paths) {
			env[k] = v
		}
		if dir := strings.TrimSpace(game.Metadata["engine_config_dir"]); dir != "" {
			switch game.Store {
			case library.StoreEpic:
				env["LEGENDARY_CONFIG_PATH"] = dir
			case library.StoreGOG:
				env["GOGDL_CONFIG_PATH"] = dir
			case library.StoreAmazon:
				env["NILE_CONFIG_PATH"] = dir
			}
		}
	}
	if opts.Diagnostic {
		// One-shot error/warn-only diagnostic channels — never set on normal launches.
		for k, v := range DiagnosticEnv(plan.WineType) {
			if cur := strings.TrimSpace(env[k]); cur == "" || (k == "WINEDEBUG" && cur == "-all") {
				env[k] = v
			}
		}
	}
	// Attach isolated per-game LOCPATH only to this game process when requested.
	if paths.DataDir != "" {
		ApplyGameLocaleEnv(context.Background(), env, UserLocalesDir(paths.DataDir))
	}
	plan.Env = env

	var umuBin string
	if plan.WineType == WineProtonUmu {
		resolved, err := eng.Require(engine.Umu)
		if err != nil {
			return nil, err
		}
		umuBin = resolved
	}
	wrappers := Wrappers(settings, umuBin)
	wrapper := ShellJoin(wrappers)

	extra := append([]string{}, opts.Args...)
	if settings.LauncherArgs != "" {
		extra = append(extra, splitArgs(settings.LauncherArgs)...)
	}
	overrideExe := settings.TargetExe
	plan.Exe = overrideExe

	if game.Runner == library.RunnerLocal {
		return buildLocal(game, settings, wrappers, wineBin, extra, plan), nil
	}

	e, ok := engineForRunner(game.Runner)
	if !ok {
		return nil, fmt.Errorf("no engine for runner %q", game.Runner)
	}
	bin, err := eng.Require(e)
	if err != nil {
		return nil, err
	}

	switch game.Runner {
	case library.RunnerLegendary:
		var wineFlag string
		if !native {
			switch plan.WineType {
			case WinePlain:
				wineFlag = wrapper
			case WineProtonUmu:
				wineFlag = wrapper
			case WineProtonDirect:
				wineFlag = ShellJoin(append(append([]string{}, wrappers...), settings.WineVersion.Bin, "waitforexitandrun"))
			}
		}
		launchID := game.ID
		if opts.AppIDOverride != "" {
			launchID = opts.AppIDOverride
		}
		plan.Argv = append([]string{bin},
			engine.LegendaryLaunchArgs(launchID, extra, wineFlag, wineBin, overrideExe, settings.Language, settings.OfflineMode)...)
	case library.RunnerGogdl:
		plan.Argv = []string{bin}
		authPath := filepath.Join(paths.EngineGOG, "auth.json")
		if auth := strings.TrimSpace(game.Metadata["gog_auth_config"]); auth != "" {
			authPath = auth
		}
		plan.Argv = append(plan.Argv, engine.GogdlAuthHeader(authPath)...)
		var wineFlag string
		if !native {
			switch plan.WineType {
			case WinePlain:
				wineFlag = wrapper
			case WineProtonUmu:
				wineFlag = wrapper
			case WineProtonDirect:
				wineFlag = ShellJoin(append(append([]string{}, wrappers...), settings.WineVersion.Bin, "waitforexitandrun"))
			}
		}
		plan.Argv = append(plan.Argv, engine.GogdlLaunchArgs(game.InstallPath, game.ID, platformArg(game), extra, wineFlag, wineBin, overrideExe)...)
	case library.RunnerNile:
		plan.Argv = []string{bin}
		var wineFlag, winePrefix string
		if !native {
			switch plan.WineType {
			case WinePlain:
				wineFlag = wrapper
			case WineProtonUmu:
				wineFlag = wrapper
			case WineProtonDirect:
				wineFlag = ShellJoin(append(append([]string{}, wrappers...), settings.WineVersion.Bin, "waitforexitandrun"))
			}
			winePrefix = settings.WinePrefix
		}
		plan.Argv = append(plan.Argv, engine.NileLaunchArgs(game.ID, wineFlag, wineBin, winePrefix, overrideExe, extra)...)
	default:
		return nil, fmt.Errorf("no launch runner for store %q", game.Store)
	}
	return plan, nil
}

func buildLocal(game library.Game, settings config.GameSettings, wrappers []string, wineBin string, extra []string, plan *Plan) *Plan {
	exe := settings.TargetExe
	if exe == "" {
		exe = game.Executable
	}
	// A relative target ("bin/x64/Game.exe") is relative to the install folder,
	// and the game must start there: Wine and crash reporters drop their files
	// in the working directory.
	if exe != "" && !filepath.IsAbs(exe) && game.InstallPath != "" {
		exe = filepath.Join(game.InstallPath, exe)
	}
	if exe != "" {
		plan.Cwd = filepath.Dir(exe)
		plan.Exe = exe
	}
	var argv []string
	argv = append(argv, wrappers...)
	switch plan.WineType {
	case WineNative, WineProtonUmu:
		argv = append(argv, exe)
	case WinePlain:
		argv = append(argv, wineBin, exe)
	case WineProtonDirect:
		argv = append(argv, settings.WineVersion.Bin, "waitforexitandrun", exe)
	}
	if e, ok := localArgs(game); ok {
		argv = append(argv, e...)
	}
	argv = append(argv, extra...)
	plan.Argv = argv
	plan.Engine = "local"
	return plan
}

func localArgs(game library.Game) ([]string, bool) {
	raw := strings.TrimSpace(game.Metadata["args"])
	if raw == "" {
		return nil, false
	}
	// Current registries store the list as JSON; older ones joined it with
	// spaces, which cannot represent an argument that contains one.
	var args []string
	if json.Unmarshal([]byte(raw), &args) == nil && len(args) > 0 {
		return args, true
	}
	return splitArgs(raw), true
}

func selectWine(settings config.GameSettings, eng *engine.Manager) (string, error) {
	wt := settings.WineVersion.Type
	switch wt {
	case "proton":
		if !settings.DisableUMU {
			if _, err := eng.Require(engine.Umu); err == nil {
				return WineProtonUmu, nil
			}
		}
		if settings.WineVersion.Bin == "" {
			return "", fmt.Errorf("proton selected but no proton binary set; set wine_version.bin or install umu-launcher")
		}
		return WineProtonDirect, nil
	case "crossover", "toolkit":
		return "", fmt.Errorf("wine type %q is not supported on Linux yet", wt)
	default:
		if settings.WineVersion.Bin == "" {
			if _, err := eng.Require(engine.Wine); err != nil {
				return "", fmt.Errorf("no wine configured: %s", err)
			}
		}
		return WinePlain, nil
	}
}

func isNative(game library.Game) bool {
	return strings.EqualFold(game.Platform, "Linux")
}

func engineForRunner(runner string) (engine.Engine, bool) {
	switch runner {
	case library.RunnerLegendary:
		return engine.Legendary, true
	case library.RunnerGogdl:
		return engine.Gogdl, true
	case library.RunnerNile:
		return engine.Nile, true
	}
	return "", false
}

func platformArg(game library.Game) string {
	if game.Platform == "" {
		return "windows"
	}
	return strings.ToLower(game.Platform)
}

func userHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "/root"
	}
	return home
}
