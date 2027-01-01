package ask

// ToolSpec describes one Hikari MCP tool exposed to Ryoni / Oni Helper.
// Ryoni enforces: 1..8 tools, names matching ^hikari_[a-z0-9_]{1,40}$,
// and readOnlyHint=true on every tool (action tools create Plans rather than
// mutating state directly).
type ToolSpec struct {
	Name   string
	Title  string
	Says   string
	IsPlan bool
	Schema map[string]any
}

func obj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(says string) map[string]any {
	return map[string]any{"type": "string", "description": says}
}

func enum(says string, vals ...string) map[string]any {
	return map[string]any{"type": "string", "enum": vals, "description": says}
}

func boolean(says string) map[string]any {
	return map[string]any{"type": "boolean", "description": says}
}

func integer(says string) map[string]any {
	return map[string]any{"type": "integer", "description": says}
}

func strList(says string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": says}
}

func strMap(says string) map[string]any {
	return map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": says}
}

func gameSettingsProps() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"description":          "Per-game settings fields to change",
		"properties": map[string]any{
			"target_exe":              str("Alternate executable path inside the game folder"),
			"launcher_args":           str("Extra launch arguments string"),
			"wine_prefix":             str("Custom Wine prefix directory path"),
			"saves_path":              str("Custom folder used when syncing cloud saves"),
			"enable_esync":            boolean("Enable Wine ESYNC"),
			"enable_fsync":            boolean("Enable Wine FSYNC"),
			"enable_fsr":              boolean("Enable FSR upscaling"),
			"max_sharpness":           integer("FSR sharpness (0-5)"),
			"show_fps":                boolean("Show FPS counter"),
			"show_mangohud":           boolean("Enable MangoHud overlay"),
			"use_gamemode":            boolean("Enable Feral GameMode"),
			"auto_install_dxvk":       boolean("Auto-install DXVK into prefix"),
			"auto_install_vkd3d":      boolean("Auto-install VKD3D-Proton into prefix"),
			"auto_install_dxvk_nvapi": boolean("Auto-install DXVK-NVAPI into prefix"),
			"enable_wine_wayland":     boolean("Run Wine with native Wayland driver"),
			"enable_hdr":              boolean("Enable HDR output (requires enable_wine_wayland)"),
			"enable_wow64":            boolean("Enable Wine WoW64 mode"),
			"nvidia_prime":            boolean("Enable NVIDIA PRIME render offload"),
			"disable_umu":             boolean("Bypass umu-run launcher"),
			"prefer_system_libs":      boolean("Prefer host system libraries"),
			"offline_mode":            boolean("Launch in offline mode"),
			"eac_runtime":             boolean("Enable Easy Anti-Cheat runtime"),
			"battleye_runtime":        boolean("Enable BattlEye runtime"),
			"enable_eos_overlay":      boolean("Enable Epic Online Services overlay"),
			"language":                str("Game language override"),
			"gamescope": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"description":          "Gamescope compositor upscaling and frame-limiter settings (only use when gamescope is installed)",
				"properties": map[string]any{
					"enable_limiter":     boolean("Enable Gamescope FPS limiter"),
					"enable_upscaling":   boolean("Enable Gamescope upscaling"),
					"game_width":         str("Internal game render width (e.g. '1280')"),
					"game_height":        str("Internal game render height (e.g. '720')"),
					"upscale_width":      str("Output display width (e.g. '1920')"),
					"upscale_height":     str("Output display height (e.g. '1080')"),
					"upscale_method":     enum("Gamescope upscaling filter", "fsr", "nis", "integer", "stretch"),
					"window_type":        enum("Gamescope window mode", "fullscreen", "borderless", "windowed"),
					"fps_limiter":        str("Target FPS cap (e.g. '40', '60', '141')"),
					"additional_options": str("Extra gamescope CLI flags (e.g. '--hdr-enabled --adaptive-sync')"),
				},
			},
		},
	}
}

// Tools returns the 8 Hikari MCP tools (3 inspect/diagnose + 5 plan tools).
func Tools() []ToolSpec {
	return []ToolSpec{
		{
			Name:  "hikari_inspect",
			Title: "Inspect Hikari",
			Says:  "Look at Hikari's status, library, a game's settings and details, PE/Wine dependencies, the user's hardware profile (CPU, GPU, VRAM, RAM, hybrid GPU, display resolution/Hz/HDR, Wayland/X11, handheld/laptop/desktop, NTSync, installed helpers), installed or downloadable Wine/Proton builds, engines, running games, scan/download sources, daemon or game launch logs, or diagnostic report. Changes nothing.",
			Schema: obj(map[string]any{
				"scope":          enum("What to inspect", "overview", "library", "game", "deps", "hardware", "engines", "wines", "wine_releases", "prefixes", "running", "sources", "logs", "report"),
				"game":           str("Game title or store/id (defaults to the game open in the window)"),
				"query":          str("Filter string for library, sources, wine releases, or log lines"),
				"store":          str("Filter library by store: epic, gog, amazon, steam, local, sources"),
				"installed_only": boolean("Only list installed games"),
			}, "scope"),
		},
		{
			Name:  "hikari_diagnose",
			Title: "Diagnose game or mods",
			Says:  "Run full diagnostics for a game that fails to launch, crashes, runs poorly, or whose mods do not load. Analyzes PE arch (x86/x64), missing Wine DLLs & recommended winetricks verbs, unregistered mod proxy DLLs, deduplicated launch log errors/assertions, crash stop notes, dry-run launch plan and WINEDLLOVERRIDES, Wine prefix health, mod health, and GPU/OptiScaler status. Changes nothing.",
			Schema: obj(map[string]any{
				"game":       str("Game title or store/id (defaults to the game open in the window)"),
				"focus":      enum("Area to focus on", "all", "launch", "mods", "prefix", "performance"),
				"tail_lines": integer("Number of deduplicated trailing log lines to include (default 30, max 120)"),
				"network":    boolean("Also check Nexus for missing mod requirements and updates"),
			}),
		},
		{
			Name:  "hikari_mods_look",
			Title: "Inspect mods",
			Says:  "Inspect the modding backend, moddable games, a profile's installed mod list, mod health findings, DLL overrides, missing requirements, available updates, or browse Nexus mods and files. Changes nothing.",
			Schema: obj(map[string]any{
				"action":  enum("What to look at", "status", "games", "installed", "health", "overrides", "missing", "updates", "browse", "files", "downloads", "account"),
				"game":    str("Mod game id or game title (defaults to the active game)"),
				"profile": str("Mod profile name (optional)"),
				"query":   str("Search query for browse"),
				"sort":    enum("Sort order for browse", "downloads", "endorsements", "created", "updated"),
				"mod_id":  integer("Nexus mod id for files or downloads"),
				"file_id": integer("Nexus file id for downloads"),
				"network": boolean("Include network checks for health"),
			}, "action"),
		},
		{
			Name:   "hikari_game_settings",
			Title:  "Plan game settings or fix",
			Says:   "Plan changes to a game's launch, Wine/Proton build, graphics, performance, environment variables, or OptiScaler settings to fix non-launching games or tune performance. Creates a reversible plan for the person to approve; changes nothing itself.",
			IsPlan: true,
			Schema: obj(map[string]any{
				"game":              str("Game title or store/id (defaults to the active game)"),
				"wine_name":         str("Name of an installed Wine or Proton build to switch this game to"),
				"changes":           gameSettingsProps(),
				"environment_set":   strMap("Environment variables to set or update on this game (e.g. WINEDLLOVERRIDES, PROTON_LOG)"),
				"environment_unset": strList("Environment variable names to remove from this game"),
				"optiscaler":        enum("Install or uninstall OptiScaler for this game", "install", "uninstall"),
				"upscaler":          str("OptiScaler upscaler backend when installing (e.g. fsr3, xess, dlss)"),
				"framegen":          boolean("Enable OptiScaler frame generation when installing"),
				"reason":            str("Short plain reason for the change"),
				"apply_now":         boolean("Apply immediately (with automatic Undo receipt) when running in Hikari sidebar agent mode"),
			}),
		},
		{
			Name:   "hikari_mods_plan",
			Title:  "Plan mod management",
			Says:   "Plan or apply mod actions for a game: configure its folder, deploy, restore, repair, enable/disable/toggle mods, install an archive/nxm link/Nexus file, update mods, remove mods, or set up the mod backend. Reversible actions can pass apply_now=true in sidebar agent mode; destructive removals always ask approval.",
			IsPlan: true,
			Schema: obj(map[string]any{
				"action":       enum("Mod action to plan", "configure", "deploy", "restore", "repair", "enable", "disable", "toggle", "install", "update", "remove", "setup"),
				"game":         str("Mod game id or game title (defaults to the active game)"),
				"profile":      str("Mod profile name (optional)"),
				"mods":         strList("Mod names for enable, disable, toggle, update, or remove"),
				"path":         str("Game install folder for configure (auto-detected from library when omitted)"),
				"staging":      str("Optional staging directory for configure"),
				"prefix":       str("Optional Wine prefix path for configure"),
				"archive":      str("Local mod archive path for install"),
				"url":          str("nxm:// URL for install"),
				"mod_id":       integer("Nexus mod id for install"),
				"file_id":      integer("Nexus file id for install"),
				"name":         str("Custom mod name for install"),
				"deploy_after": boolean("Redeploy after enable/disable/toggle if the game is already deployed (defaults to true)"),
				"apply_now":    boolean("Apply immediately (with automatic Undo receipt) for reversible actions in sidebar agent mode"),
			}, "action"),
		},
		{
			Name:   "hikari_prefix_plan",
			Title:  "Plan Wine prefix or runtime action",
			Says:   "Plan or apply Wine prefix, locale, or Wine/Proton build management: initialize, repair, safely reset (backs up the old prefix so it can be undone), stop wineserver, set/remove DLL overrides in user.reg, map Japanese/CJK font_substitutes instantaneously (prefer over winetricks fakejapanese!), install an isolated per-game locale (e.g. ja_JP.UTF-8 or ja_JP.SHIFT_JIS via LOCPATH — zero sudo, never changes desktop/system language!), set win_version (win11/win10/win7/winxp), toggle virtual_desktop (WxH or off), edit safe Wine user.reg registry keys, install DXVK/VKD3D/NVAPI on plain Wine, run winetricks verbs (bounded per-verb timeout, skips already installed), or download/remove a Wine/Proton build.",
			IsPlan: true,
			Schema: obj(map[string]any{
				"action":      enum("Prefix or Wine action", "init", "repair", "reset", "stop", "dll_overrides", "font_substitutes", "locale", "win_version", "virtual_desktop", "registry", "install_extras", "winetricks", "wine_install", "wine_remove"),
				"game":        str("Game title or store/id whose prefix to manage (defaults to the active game)"),
				"prefix":      str("Explicit Wine prefix path when not targeting a specific game"),
				"overrides":   strMap("DLL overrides map for dll_overrides, e.g. {\"version\": \"native,builtin\"} or empty string to remove"),
				"font":        str("Target host font family for font_substitutes (omit to auto-detect the best installed Japanese/CJK font on the host)"),
				"locale":      str("Isolated per-game locale for action=locale (e.g. 'ja_JP.UTF-8', 'ja_JP.SHIFT_JIS', 'zh_CN.UTF-8', 'ko_KR.UTF-8'). Never changes system/desktop language."),
				"win_version": enum("Windows version for win_version", "win11", "win10", "win81", "win7", "winxp"),
				"resolution":  str("Virtual desktop resolution for virtual_desktop, e.g. '1280x720', '1920x1080', or 'off'"),
				"reg_section": str("Safe Wine user.reg section for registry, e.g. 'Software\\\\Wine\\\\Direct3D' or 'Software\\\\Wine\\\\Drivers'"),
				"reg_values":  strMap("String key/value pairs for registry (empty string deletes the key)"),
				"tools":       strList("Prefix tools for install_extras on plain Wine: dxvk, vkd3d, nvapi"),
				"verbs":       strList("Winetricks verbs to install (e.g. vcrun2022, d3dcompiler_47, quartz, lavfilters)"),
				"tag":         str("Proton/Wine release tag for wine_install"),
				"wine_name":   str("Installed Hikari Wine/Proton build name for wine_remove"),
				"apply_now":   boolean("Apply immediately (with automatic Undo receipt) for safe actions in sidebar agent mode"),
			}, "action"),
		},
		{
			Name:   "hikari_game_action",
			Title:  "Plan game action",
			Says:   "Plan or run a game lifecycle action: launch (with optional live crash/stay-alive verification), stop, install, update, repair game files, uninstall, sync cloud saves, favorite/unfavorite, or add/remove a local game. Safe actions like launch/stop/favorite/saves_sync can pass apply_now=true in sidebar agent mode; uninstall/remove_local always ask approval.",
			IsPlan: true,
			Schema: obj(map[string]any{
				"action":            enum("Game action", "launch", "stop", "install", "update", "repair", "uninstall", "saves_sync", "favorite", "add_local", "remove_local"),
				"game":              str("Game title or store/id (defaults to the active game)"),
				"args":              strList("Extra launch arguments for launch"),
				"path":              str("Install folder for install, or executable path for add_local"),
				"title":             str("Game title for add_local"),
				"platform":          enum("Platform for install or add_local", "Windows", "Linux"),
				"direction":         enum("Sync direction for saves_sync", "download", "upload"),
				"favorite":          boolean("Favorite state for favorite (toggles when omitted)"),
				"keep_files":        boolean("Keep files on disk when uninstalling"),
				"apply_now":         boolean("Run immediately in sidebar agent mode (never bypasses approval for uninstall/remove_local)"),
				"verify_seconds":    integer("When launching with apply_now=true, wait this many seconds (2-20, default 8) to confirm the game stays alive or capture crash logs"),
				"stop_after_verify": boolean("Stop the game automatically after launch verification succeeds"),
				"diagnostic":        boolean("For launch troubleshooting ONLY: enable one-shot error/warn-only Wine, DXVK, VKD3D, and Vulkan logs for this single launch (zero impact on normal launches)"),
			}, "action"),
		},
		{
			Name:   "hikari_app_action",
			Title:  "Plan app or navigation action",
			Says:   "Plan or apply whole-app actions: refresh store libraries, toggle game scan sources (steam, heroic, lutris, bottles, legendary, twintail, hubcap), add/remove/refresh download sources, sync hubcap manifests, or open a specific page in Hikari.",
			IsPlan: true,
			Schema: obj(map[string]any{
				"action":    enum("App action", "refresh", "scan_set", "source_add", "source_remove", "source_refresh", "hubcap_sync", "navigate"),
				"store":     str("Store name for refresh (omit to refresh all)"),
				"source":    str("Scan source id (steam, heroic, lutris, bottles, legendary, twintail, hubcap) or source catalog URL"),
				"enabled":   boolean("Enable or disable a scan source"),
				"name":      str("Display name for source_add"),
				"page":      str("Hikari route for navigate (now, library, store, mods, downloads, accounts, settings, about, game/<store>/<id>, mods/<game>)"),
				"apply_now": boolean("Apply immediately for non-destructive actions in sidebar agent mode"),
			}, "action"),
		},
	}
}
