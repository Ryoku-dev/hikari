package launch

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

type ExternalLog struct {
	Source     string    `json:"source"`
	Path       string    `json:"path"`
	ModifiedAt time.Time `json:"modified_at,omitempty"`
	Lines      []string  `json:"lines"`
}

type CrashFinding struct {
	Category   string `json:"category"`   // missing_dll | vulkan | dx12 | wayland | media | locale | memory | cpu | filesystem | anticheat | native_lib | nwjs | prefix | silent
	Confidence string `json:"confidence"` // high | medium
	Summary    string `json:"summary"`
	Evidence   string `json:"evidence,omitempty"`
	FixHint    string `json:"fix_hint"`
}

type CrashDiagnosis struct {
	Phase                     string         `json:"phase,omitempty"`
	DurationMs                int64          `json:"duration_ms,omitempty"`
	ExitCode                  int            `json:"exit_code"`
	Findings                  []CrashFinding `json:"findings,omitempty"`
	MissingDLLs               []string       `json:"missing_dlls,omitempty"`
	RecommendedVerbs          []string       `json:"recommended_verbs,omitempty"`
	ExternalLogs              []ExternalLog  `json:"external_logs,omitempty"`
	SuggestedDiagnosticLaunch bool           `json:"suggested_diagnostic_launch,omitempty"`
}

// DiagnosticEnv gives one-shot warn/err channels without PROTON_LOG's multi-gigabyte fixme flood.
func DiagnosticEnv(wineType string) map[string]string {
	env := map[string]string{
		"VK_LOADER_DEBUG": "error,warn",
	}
	if wineType == WineNative {
		env["SDL_LOGGING"] = "error"
		return env
	}
	env["WINEDEBUG"] = "err+all,warn+loaddll,warn+module"
	env["DXVK_LOG_LEVEL"] = "warn"
	env["VKD3D_DEBUG"] = "warn"
	return env
}

func IsNotableLine(raw string) bool {
	s := strings.TrimSpace(raw)
	if len(s) < 4 {
		return false
	}
	low := strings.ToLower(s)
	// proton logs these on every healthy launch anyway
	if strings.Contains(low, "openxr: unable to get required") ||
		strings.Contains(low, "process set as dpi aware") ||
		strings.Contains(low, "fsync: up and running") ||
		strings.Contains(low, "esync: up and running") ||
		strings.Contains(low, "using kernel write watches") {
		return false
	}
	markers := []string{
		"err:", "error:", "fatal", "assertion", "exception", "unhandled",
		"segfault", "sigsegv", "sigabrt", "sigill", "sigbus", "illegal instruction",
		"vk_error", "vkcreate", "failed to create vulkan", "no adapters found",
		"hresult", "c0000135", "c0000005", "c000007b", "status_dll_not_found",
		"import_dll", "could not load", "bad exe format", "wrong elf class",
		"badrrcrtc", "badmatch", "noexec", "permission denied", "operation not permitted",
		"out of memory", "max_map_count", "too many open files", "d3d11: failed",
		"dxgi_error", "vkd3d", "libnvidia-gpucomp", "wineserver: wrong version",
		"gstreamer", "wmvcore", "mfplat", "quartz", "shellexecuteex",
		"error while loading shared libraries", "glibc_", "glibcxx_",
		"easyanticheat", "battleye", "anti-cheat", "anticheat",
		"fatal:sandbox", "gpu process isn't usable",
		"cannot find", "failed to", "could not", "abort(", "backtrace", "crash",
	}
	for _, m := range markers {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

var (
	missingDLLRe = regexp.MustCompile(`(?i)(?:library|module|dll|load)\s+["']?([a-z0-9._-]+\.dll)["']?`)
	missingSoRe  = regexp.MustCompile(`error while loading shared libraries:\s*([^\s:]+)`)
)

func AnalyzeRunLog(rec RunLog, extLogs []ExternalLog) CrashDiagnosis {
	diag := CrashDiagnosis{
		Phase:        rec.Phase,
		DurationMs:   rec.DurationMs,
		ExitCode:     rec.ExitCode,
		ExternalLogs: extLogs,
	}
	if diag.DurationMs == 0 && !rec.StartedAt.IsZero() && !rec.EndedAt.IsZero() {
		diag.DurationMs = rec.EndedAt.Sub(rec.StartedAt).Milliseconds()
	}

	var allLines []string
	if rec.Error != "" {
		allLines = append(allLines, rec.Error)
	}
	allLines = append(allLines, rec.ErrorLines...)
	allLines = append(allLines, rec.HeadLines...)
	allLines = append(allLines, rec.Lines...)
	for _, el := range extLogs {
		allLines = append(allLines, el.Lines...)
	}

	seenCat := map[string]bool{}
	addFinding := func(f CrashFinding) {
		if seenCat[f.Category] {
			return
		}
		seenCat[f.Category] = true
		if len(f.Evidence) > 200 {
			f.Evidence = f.Evidence[:199] + "…"
		}
		diag.Findings = append(diag.Findings, f)
	}

	dllSet := map[string]bool{}
	verbSet := map[string]bool{}
	addVerbForDLL := func(dll string) {
		low := strings.ToLower(strings.TrimSpace(dll))
		if low == "" || dllSet[low] {
			return
		}
		dllSet[low] = true
		for _, rule := range dllVerbRules {
			for _, pfx := range rule.prefixes {
				if strings.HasPrefix(low, pfx) {
					verbSet[rule.verb] = true
					break
				}
			}
		}
	}

	// sdfhjkl; 13 substring heuristics in a trench coat
	for _, raw := range allLines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		low := strings.ToLower(line)

		if strings.Contains(low, "import_dll") || strings.Contains(low, "c0000135") ||
			strings.Contains(low, "status_dll_not_found") ||
			(strings.Contains(low, ".dll") && (strings.Contains(low, "not found") || strings.Contains(low, "could not load") || strings.Contains(low, "failed to load"))) {
			if m := missingDLLRe.FindStringSubmatch(line); len(m) == 2 {
				addVerbForDLL(m[1])
			}
			addFinding(CrashFinding{
				Category:   "missing_dll",
				Confidence: "high",
				Summary:    "Missing Windows DLL or broken 32-bit Wine subsystem (c0000135 / import_dll)",
				Evidence:   line,
				FixHint:    "Install the matching winetricks runtime verb(s) or repair the prefix; if a game-folder proxy DLL failed, register <dll>=native,builtin.",
			})
		}

		if strings.Contains(low, "error while loading shared libraries") ||
			strings.Contains(low, "version `glibc_") || strings.Contains(low, "version `glibcxx_") {
			libNote := "Missing Linux shared library or glibc/libstdc++ mismatch"
			if m := missingSoRe.FindStringSubmatch(line); len(m) == 2 {
				libNote = fmt.Sprintf("Missing native Linux shared library %s", m[1])
			}
			addFinding(CrashFinding{
				Category:   "native_lib",
				Confidence: "high",
				Summary:    libNote,
				Evidence:   line,
				FixHint:    "Toggle prefer_system_libs, verify Steam Linux Runtime, or install the missing host library package.",
			})
		}

		if strings.Contains(low, "wineserver: wrong version") || strings.Contains(low, "bad exe format") ||
			strings.Contains(low, "prefix setup failed") {
			addFinding(CrashFinding{
				Category:   "prefix",
				Confidence: "high",
				Summary:    "Wine/Proton prefix mismatch or stuck wineserver",
				Evidence:   line,
				FixHint:    "Stop the prefix (hikari_prefix_plan action='stop') and repair it, or switch to a matching Wine/Proton build (never share a prefix between plain Wine and Proton).",
			})
		}

		if strings.Contains(low, "failed to create vulkan") || strings.Contains(low, "vk_error_incompatible_driver") ||
			strings.Contains(low, "vk_error_initialization_failed") || strings.Contains(low, "no adapters found") ||
			strings.Contains(low, "d3d11: failed to create factory") || strings.Contains(low, "failed to initialize vulkan") {
			addFinding(CrashFinding{
				Category:   "vulkan",
				Confidence: "high",
				Summary:    "Vulkan / DXVK graphics adapter initialization failed",
				Evidence:   line,
				FixHint:    "Check hybrid GPU offload (nvidia_prime / DRI_PRIME=1 / DXVK_FILTER_DEVICE_NAME), verify 32-bit+64-bit Vulkan ICD packages, force AMD_VULKAN_ICD=RADV on AMD, or test PROTON_USE_WINED3D=1 on older iGPUs.",
			})
		}

		if strings.Contains(low, "vkcreatecomputepipelines") || strings.Contains(low, "libnvidia-gpucomp") ||
			strings.Contains(low, "dxgi_error_device_removed") || strings.Contains(low, "dxgi_error_device_hung") ||
			(strings.Contains(low, "vkd3d") && (strings.Contains(low, "err:") || strings.Contains(low, "error") || strings.Contains(low, "failed"))) {
			addFinding(CrashFinding{
				Category:   "dx12",
				Confidence: "high",
				Summary:    "DirectX 12 / VKD3D-Proton or shader compilation crash",
				Evidence:   line,
				FixHint:    "Test launching with -dx11 if supported, clear the game's shader cache, disable Ray Tracing in config, remove PROTON_ENABLE_NGX_UPDATER, or test RADV_PERFTEST=nogttspill on AMD.",
			})
		}

		if strings.Contains(low, "badrrcrtc") || strings.Contains(low, "badmatch") ||
			strings.Contains(low, "could not initialize display") || strings.Contains(low, "failed to create window") ||
			(strings.Contains(low, "wayland") && (strings.Contains(low, "err:") || strings.Contains(low, "error") || strings.Contains(low, "failed"))) {
			addFinding(CrashFinding{
				Category:   "wayland",
				Confidence: "high",
				Summary:    "Compositor / Wayland / display initialization failure",
				Evidence:   line,
				FixHint:    "Disable enable_wine_wayland first; if fullscreen/multi-monitor still crashes, set hikari_prefix_plan(action='virtual_desktop', resolution='1280x720'), wrap in Gamescope, or test SDL_VIDEODRIVER=x11.",
			})
		}

		if strings.Contains(low, "wmvcore") || strings.Contains(low, "mfplat") || strings.Contains(low, "quartz") ||
			strings.Contains(low, "shellexecuteex") || strings.Contains(low, "protonaudioconverterbin") ||
			(strings.Contains(low, "gstreamer") && (strings.Contains(low, "error") || strings.Contains(low, "missing"))) {
			addFinding(CrashFinding{
				Category:   "media",
				Confidence: "high",
				Summary:    "Windows Media Foundation / DirectShow video or audio codec failure",
				Evidence:   line,
				FixHint:    "Switch to GE-Proton (bundled codecs), install quartz/lavfilters on Wine (never wmp11 on 64-bit/Proton), or set GST_PLUGIN_FEATURE_RANK=protonaudioconverterbin:NONE for missing voices.",
			})
		}

		if strings.Contains(low, "shift_jis") || strings.Contains(low, "ms gothic") ||
			strings.Contains(low, "failed to load font") || strings.Contains(low, "createfont") {
			addFinding(CrashFinding{
				Category:   "locale",
				Confidence: "medium",
				Summary:    "Japanese font or Shift-JIS locale rendering error",
				Evidence:   line,
				FixHint:    "Run hikari_prefix_plan(action='locale', locale='ja_JP.UTF-8', apply_now=true) (isolated per-game LOCPATH, no sudo, desktop unchanged) and hikari_prefix_plan(action='font_substitutes', apply_now=true) (instant 2ms font mapping).",
			})
		}

		if strings.Contains(low, "max_map_count") || strings.Contains(low, "too many open files") ||
			strings.Contains(low, "esync: failed") || strings.Contains(low, "out of memory") || strings.Contains(low, "enomem") {
			addFinding(CrashFinding{
				Category:   "memory",
				Confidence: "high",
				Summary:    "Memory map limit (vm.max_map_count), open-file limit (Esync), or OOM crash",
				Evidence:   line,
				FixHint:    "Check vm.max_map_count (raise to 2147483642 for UE5/Unity/AAA), or disable Esync / raise ulimit -n if EMFILE occurred.",
			})
		}

		if strings.Contains(low, "sigill") || strings.Contains(low, "illegal instruction") {
			addFinding(CrashFinding{
				Category:   "cpu",
				Confidence: "high",
				Summary:    "Illegal CPU instruction (SIGILL) — possible AVX/AVX2 requirement or legacy DRM",
				Evidence:   line,
				FixHint:    "Check CPU instruction support (AVX/AVX2); for older games crashing on high-core CPUs, test WINE_CPU_TOPOLOGY=4:0,1,2,3.",
			})
		}

		if strings.Contains(low, "permission denied") || strings.Contains(low, "operation not permitted") ||
			strings.Contains(low, "noexec") || strings.Contains(low, "read-only file system") {
			addFinding(CrashFinding{
				Category:   "filesystem",
				Confidence: "high",
				Summary:    "Filesystem permission, symlink, or noexec failure",
				Evidence:   line,
				FixHint:    "Ensure the Wine prefix is on a native Linux filesystem (ext4/btrfs/xfs, never NTFS/exFAT) and the executable has execute permission.",
			})
		}

		if (strings.Contains(low, "easyanticheat") || strings.Contains(low, "battleye") || strings.Contains(low, "anticheat") || strings.Contains(low, "anti-cheat")) &&
			(strings.Contains(low, "fail") || strings.Contains(low, "error") || strings.Contains(low, "kick") || strings.Contains(low, "denied") || strings.Contains(low, "blocked")) {
			addFinding(CrashFinding{
				Category:   "anticheat",
				Confidence: "high",
				Summary:    "Anti-cheat blocked or failed to initialize",
				Evidence:   line,
				FixHint:    "Enable eac_runtime / battleye_runtime if supported, test SDL_VIDEODRIVER=wayland,x11 on Wayland, or confirm Linux support on AreWeAntiCheatYet.",
			})
		}

		if strings.Contains(low, "fatal:sandbox") || strings.Contains(low, "gpu process isn't usable") ||
			strings.Contains(low, "setuid_sandbox") {
			addFinding(CrashFinding{
				Category:   "nwjs",
				Confidence: "high",
				Summary:    "NW.js / Chromium sandbox or GPU acceleration crash (RPG Maker MV/MZ / Electron launcher)",
				Evidence:   line,
				FixHint:    "Add --no-sandbox --disable-gpu (or --in-process-gpu) to launcher_args.",
			})
		}
	}

	for d := range dllSet {
		diag.MissingDLLs = append(diag.MissingDLLs, d)
	}
	for v := range verbSet {
		diag.RecommendedVerbs = append(diag.RecommendedVerbs, v)
	}
	sort.Strings(diag.MissingDLLs)
	sort.Strings(diag.RecommendedVerbs)

	if !rec.Running && !rec.Canceled && len(diag.Findings) == 0 && !rec.Diagnostic {
		if rec.State == StateCrashed || rec.ExitCode != 0 || (diag.DurationMs > 0 && diag.DurationMs < 5000) {
			diag.SuggestedDiagnosticLaunch = true
			addFinding(CrashFinding{
				Category:   "silent",
				Confidence: "medium",
				Summary:    fmt.Sprintf("Game exited early (%dms, exit_code=%d) with no explicit error lines in default output", diag.DurationMs, rec.ExitCode),
				FixHint:    "Run a one-shot diagnostic launch with hikari_game_action(action='launch', diagnostic=true, apply_now=true, verify_seconds=8) to capture error/warn-only Wine/DXVK/VKD3D/Vulkan logs without affecting normal play performance.",
			})
		}
	}
	return diag
}

func FormatCrashDiagnosis(diag CrashDiagnosis) []string {
	var out []string
	if len(diag.Findings) > 0 {
		out = append(out, "Smart crash analysis:")
		for _, f := range diag.Findings {
			line := fmt.Sprintf("  - [%s/%s] %s", f.Category, f.Confidence, f.Summary)
			if f.Evidence != "" {
				line += fmt.Sprintf(" | evidence: %q", f.Evidence)
			}
			line += " -> " + f.FixHint
			out = append(out, line)
		}
	}
	if len(diag.MissingDLLs) > 0 {
		out = append(out, "Missing DLLs seen in crash logs: "+strings.Join(diag.MissingDLLs, ", "))
	}
	if len(diag.RecommendedVerbs) > 0 {
		out = append(out, "Winetricks verbs matched from crash logs: "+strings.Join(diag.RecommendedVerbs, ", "))
	}
	for _, el := range diag.ExternalLogs {
		if len(el.Lines) == 0 {
			continue
		}
		out = append(out, fmt.Sprintf("External %s log (%s, %d notable/tail line(s)):\n  %s",
			el.Source, filepath.Base(el.Path), len(el.Lines), strings.Join(el.Lines, "\n  ")))
	}
	return out
}

func CollectExternalLogs(gameDir, prefix, wineType string, since time.Time) []ExternalLog {
	type candidate struct {
		source string
		path   string
		mod    time.Time
	}
	var cands []candidate
	seen := map[string]bool{}
	addCand := func(source, path string) {
		clean := filepath.Clean(path)
		if seen[clean] {
			return
		}
		info, err := os.Stat(clean)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return
		}
		// Skip ancient logs when we know the run start time (allow 2m slack).
		if !since.IsZero() && info.ModTime().Before(since.Add(-2*time.Minute)) {
			return
		}
		seen[clean] = true
		cands = append(cands, candidate{source: source, path: clean, mod: info.ModTime()})
	}

	// 1. Game-folder loader, DXVK, and crash logs (shallow: root + known subdirs).
	if gameDir != "" {
		for _, rel := range []string{
			filepath.Join("BepInEx", "LogOutput.log"),
			"UE4SS.log",
			filepath.Join("ue4ss", "UE4SS.log"),
			"dinput8.log",
			"OptiScaler.log",
		} {
			addCand("loader", filepath.Join(gameDir, rel))
		}
		if matches, err := filepath.Glob(filepath.Join(gameDir, "red4ext", "logs", "*.log")); err == nil {
			for _, m := range matches {
				addCand("red4ext", m)
			}
		}
		if entries, err := os.ReadDir(gameDir); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				low := strings.ToLower(e.Name())
				switch {
				case strings.HasSuffix(low, "_d3d11.log") || strings.HasSuffix(low, "_dxgi.log") || strings.HasSuffix(low, "_d3d9.log"):
					addCand("dxvk", filepath.Join(gameDir, e.Name()))
				case strings.HasSuffix(low, ".log") || strings.Contains(low, "crash") && strings.HasSuffix(low, ".txt"):
					addCand("game", filepath.Join(gameDir, e.Name()))
				}
			}
		}
	}

	// 2. Wine prefix Unity Player.log & Unreal Saved/Logs (bounded shallow globs).
	if prefix != "" {
		root := PrefixRoot(prefix, wineType)
		usersDir := filepath.Join(root, "drive_c", "users")
		if users, err := os.ReadDir(usersDir); err == nil {
			for _, u := range users {
				if !u.IsDir() || strings.EqualFold(u.Name(), "Public") {
					continue
				}
				base := filepath.Join(usersDir, u.Name(), "AppData")
				// Unity: AppData/LocalLow/<Company>/<Game>/Player.log
				if matches, err := filepath.Glob(filepath.Join(base, "LocalLow", "*", "*", "Player.log")); err == nil {
					for _, m := range matches {
						addCand("unity", m)
					}
				}
				// Unreal Engine: AppData/Local/<Game>/Saved/Logs/*.log
				if matches, err := filepath.Glob(filepath.Join(base, "Local", "*", "Saved", "Logs", "*.log")); err == nil {
					for _, m := range matches {
						addCand("unreal", m)
					}
				}
			}
		}
	}

	// Sort newest first and cap at 4 logs.
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.After(cands[j].mod) })
	if len(cands) > 4 {
		cands = cands[:4]
	}

	var out []ExternalLog
	for _, c := range cands {
		lines := readLogTailNotable(c.path, 24*1024, 20)
		if len(lines) > 0 {
			out = append(out, ExternalLog{
				Source:     c.source,
				Path:       c.path,
				ModifiedAt: c.mod,
				Lines:      lines,
			})
		}
	}
	return out
}

func readLogTailNotable(path string, maxBytes int64, maxLines int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	seeked := false
	if info.Size() > maxBytes {
		if _, err := f.Seek(-maxBytes, io.SeekEnd); err != nil {
			return nil
		}
		seeked = true
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return nil
	}
	text := string(raw)
	if seeked {
		// mid-file seek probably sliced a line/rune in half, toss it
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			text = text[nl+1:]
		}
	}
	var notable, tail []string
	seen := map[string]bool{}
	for _, ln := range strings.Split(text, "\n") {
		s := strings.TrimSpace(ln)
		if s == "" {
			continue
		}
		if len(s) > 220 {
			s = s[:219] + "…"
		}
		if IsNotableLine(s) && !seen[s] {
			seen[s] = true
			notable = append(notable, s)
		}
		tail = append(tail, s)
	}
	if len(notable) > maxLines {
		notable = notable[len(notable)-maxLines:]
	}
	if len(notable) > 0 {
		return notable
	}
	if len(tail) > 10 {
		tail = tail[len(tail)-10:]
	}
	if slices.Equal(tail, []string{}) {
		return nil
	}
	return tail
}
