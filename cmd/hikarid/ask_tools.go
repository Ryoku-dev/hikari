package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"hikari/internal/ask"
	"hikari/internal/config"
	"hikari/internal/dxvk"
	"hikari/internal/launch"
	"hikari/internal/library"
	"hikari/internal/mods"
	"hikari/internal/winemgr"
)

func (d *daemon) runAskTool(ctx context.Context, askCtx ask.AskContext, name string, raw json.RawMessage) (ask.ToolAnswer, error) {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	for _, spec := range ask.Tools() {
		if spec.Name == name {
			validated, err := ask.CoerceAndValidateArgs(spec, raw)
			if err != nil {
				return ask.ToolAnswer{}, err
			}
			raw = validated
			break
		}
	}
	switch name {
	case "hikari_inspect":
		return d.toolInspect(ctx, askCtx, raw)
	case "hikari_diagnose":
		return d.toolDiagnose(ctx, askCtx, raw)
	case "hikari_mods_look":
		return d.toolModsLook(ctx, askCtx, raw)
	case "hikari_game_settings":
		return d.toolGameSettings(ctx, askCtx, raw)
	case "hikari_mods_plan":
		return d.toolModsPlan(ctx, askCtx, raw)
	case "hikari_prefix_plan":
		return d.toolPrefixPlan(ctx, askCtx, raw)
	case "hikari_game_action":
		return d.toolGameAction(ctx, askCtx, raw)
	case "hikari_app_action":
		return d.toolAppAction(ctx, askCtx, raw)
	default:
		return ask.ToolAnswer{}, fmt.Errorf("there is no tool %q", name)
	}
}

func shouldApplyNow(askCtx ask.AskContext, explicit *bool) bool {
	if !askCtx.Data.Agent {
		return false
	}
	if explicit != nil {
		return *explicit
	}
	return true
}

func (d *daemon) commitPlan(askCtx ask.AskContext, plan *ask.Plan) (ask.ToolAnswer, error) {
	return d.commitPlanWithApply(context.Background(), askCtx, plan, false)
}

func (d *daemon) commitPlanWithApply(ctx context.Context, askCtx ask.AskContext, plan *ask.Plan, applyNow bool) (ask.ToolAnswer, error) {
	if len(plan.Changes) == 0 {
		return ask.ToolAnswer{}, ask.PlainWhy("Nothing needs to change.")
	}
	plan.Window = askCtx.Data.Window
	plan.Drawn = askCtx.Data.Draws
	if err := d.askStore.Create(plan); err != nil {
		return ask.ToolAnswer{}, err
	}
	// In Hikari sidebar agent mode, reversible non-warning plans with apply_now=true
	// execute immediately while still preserving a full Plan + Undo receipt.
	if applyNow && askCtx.Data.Agent && !plan.Warn {
		res := d.applyAskPlan(ctx, plan.ID)
		updated, err := d.askStore.Load(plan.ID)
		if err != nil {
			updated = plan
		}
		view := ask.FormatPlanView(updated)
		view.Said = ask.Fit(res.Said, 500)
		view.Undo = res.Undo
		if !res.OK {
			view.State = "failed"
			return ask.ToolAnswer{
				Text: fmt.Sprintf("Failed to apply %s: %s", plan.Says, ask.Fit(res.Said, 240)),
				Plan: &view,
			}, nil
		}
		view.State = ask.StateDone
		return ask.ToolAnswer{
			Text: fmt.Sprintf("Applied: %s. %s", plan.Says, view.Said),
			Plan: &view,
		}, nil
	}
	d.publishAskJob(plan.ID, ask.StatePlanned, plan.Window)
	view := ask.FormatPlanView(plan)
	return ask.ToolAnswer{
		Text: ask.FormatPlanText(plan),
		Plan: &view,
	}, nil
}

func (d *daemon) launchAndVerifyGame(ctx context.Context, g library.Game, launchedAt time.Time, verifySec int, stopAfter bool) string {
	if verifySec <= 0 {
		verifySec = 8
	}
	if verifySec < 2 {
		verifySec = 2
	}
	if verifySec > 20 {
		verifySec = 20
	}
	started := time.Now()
	prepDeadline := started.Add(time.Duration(max(20, verifySec+10)) * time.Second)
	var playingSince time.Time
	var rec launch.RunLog
	hasRec := false

	readFresh := func() (launch.RunLog, bool) {
		r, ok := d.games.LastRun(g.Store, g.ID)
		if !ok {
			return launch.RunLog{}, false
		}
		if !launchedAt.IsZero() && !r.StartedAt.IsZero() && r.StartedAt.Before(launchedAt) {
			return launch.RunLog{}, false
		}
		return r, true
	}

	for {
		if r, ok := readFresh(); ok {
			rec = r
			hasRec = true
			if !r.Running && time.Since(started) > 800*time.Millisecond {
				break
			}
			if r.Running && r.State == launch.StatePlaying {
				if playingSince.IsZero() {
					playingSince = time.Now()
				}
				if time.Since(playingSince) >= time.Duration(verifySec)*time.Second {
					break
				}
			}
		}
		if playingSince.IsZero() && time.Now().After(prepDeadline) {
			break
		}
		if !playingSince.IsZero() && time.Since(playingSince) >= time.Duration(verifySec)*time.Second {
			break
		}
		select {
		case <-ctx.Done():
			return "Launch verification canceled."
		case <-time.After(350 * time.Millisecond):
		}
	}
	if r, ok := readFresh(); ok {
		rec = r
		hasRec = true
	}
	if !hasRec {
		return fmt.Sprintf("Launched %s (no run log recorded yet).", g.Title)
	}
	elapsed := time.Since(started).Round(100 * time.Millisecond)
	var lines []string
	if rec.Running {
		lines = append(lines, fmt.Sprintf("LAUNCH_VERIFIED: %s stayed running cleanly for %s (state=%s).", g.Title, elapsed, rec.State))
		if stopAfter {
			stopRaw, _ := json.Marshal(map[string]any{"store": g.Store, "id": g.ID})
			if _, err := d.callLocalRPC(ctx, "game.stop", stopRaw); err != nil {
				_ = d.games.Stop(g.Key())
			}
			lines = append(lines, "Stopped game after verification as requested.")
		}
	} else if g.Runner == library.RunnerSteam && rec.ExitCode == 0 && rec.Error == "" && rec.State == "stopped" {
		lines = append(lines, fmt.Sprintf("LAUNCH_VERIFIED: Handed off %s to Steam cleanly (%s).", g.Title, elapsed))
	} else {
		lines = append(lines, fmt.Sprintf("LAUNCH_FAILED: %s exited after %s with exit_code=%d (state=%s).", g.Title, elapsed, rec.ExitCode, rec.State))
		if rec.Error != "" {
			lines = append(lines, "Error: "+rec.Error)
		}
		if note := d.stopNote(ctx, g.Store, g.ID, rec); note != nil && note.Message != "" {
			lines = append(lines, fmt.Sprintf("Loader stop note (%s): %s", note.Loader, note.Message))
			if note.Fix != "" {
				lines = append(lines, "Suggested fix: "+note.Fix)
			}
		}
	}
	if len(rec.Lines) > 0 || len(rec.ErrorLines) > 0 || len(rec.HeadLines) > 0 || !rec.Running {
		s := d.settingsFor(g)
		wt := launch.WinePlain
		if strings.EqualFold(g.Platform, "Linux") {
			wt = launch.WineNative
		} else if s.WineVersion.Type == "proton" {
			wt = launch.WineProtonUmu
		}
		extLogs := launch.CollectExternalLogs(g.InstallPath, s.WinePrefix, wt, rec.StartedAt)
		analysis := launch.AnalyzeRunLog(rec, extLogs)
		lines = append(lines, launch.FormatCrashDiagnosis(analysis)...)
		if rec.Phase != "" || rec.TotalLines > 0 {
			meta := fmt.Sprintf("Run metadata: phase=%s duration=%dms lines=%d", rec.Phase, rec.DurationMs, rec.TotalLines)
			if rec.DroppedLines > 0 {
				meta += fmt.Sprintf(" (dropped=%d middle lines, startup+errors preserved)", rec.DroppedLines)
			}
			if rec.Diagnostic {
				meta += " [diagnostic-mode]"
			}
			lines = append(lines, meta)
		}
		if len(rec.ErrorLines) > 0 {
			lines = append(lines, "Preserved error lines:\n  "+strings.Join(lastLines(rec.ErrorLines, 20), "\n  "))
		} else if notable := findNotableLogLines(rec.Lines, 18); len(notable) > 0 {
			lines = append(lines, "Notable launch log lines:\n  "+strings.Join(notable, "\n  "))
		}
		if !rec.Running && len(rec.Lines) > 0 {
			deduped := dedupeConsecutiveLines(rec.Lines)
			tail := lastLines(deduped, 20)
			lines = append(lines, "Launch log tail:\n  "+strings.Join(tail, "\n  "))
		}
	}
	return strings.Join(lines, "\n")
}

func formatDependencyReport(rep launch.DependencyReport) []string {
	var out []string
	if rep.Arch != "" {
		out = append(out, fmt.Sprintf("PE binary arch: %s (scanned %d PE file(s))", rep.Arch, rep.ScannedFiles))
	}
	if len(rep.GraphicsAPIs) > 0 {
		out = append(out, "Graphics APIs imported: "+strings.Join(rep.GraphicsAPIs, ", "))
	}
	if len(rep.EngineHints) > 0 {
		out = append(out, "Detected engine/loaders: "+strings.Join(rep.EngineHints, ", "))
	}
	if len(rep.AntiCheat) > 0 {
		out = append(out, "Anti-cheat detected: "+strings.Join(rep.AntiCheat, ", "))
	}
	if len(rep.LocaleHints) > 0 {
		out = append(out, "Locale/codec hints: "+strings.Join(rep.LocaleHints, "; "))
	}
	if len(rep.MissingDLLs) > 0 {
		out = append(out, "Missing runtime DLLs: "+strings.Join(rep.MissingDLLs, ", "))
	}
	if len(rep.RecommendedVerbs) > 0 {
		out = append(out, "Recommended winetricks verbs: "+strings.Join(rep.RecommendedVerbs, ", "))
	}
	if len(rep.ProxyDLLsFound) > 0 {
		out = append(out, "Proxy/injector DLLs in game folder: "+strings.Join(rep.ProxyDLLsFound, ", "))
	}
	if len(rep.UnregisteredProxyDLL) > 0 {
		out = append(out, "UNREGISTERED proxy DLLs (need native,builtin override): "+strings.Join(rep.UnregisteredProxyDLL, ", "))
	}
	return out
}

// ── 1. hikari_inspect ──

func (d *daemon) toolInspect(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Scope         string `json:"scope"`
		Game          string `json:"game"`
		Query         string `json:"query"`
		Store         string `json:"store"`
		InstalledOnly bool   `json:"installed_only"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}
	switch p.Scope {
	case "overview":
		games, _ := d.library.List(ctx, "", false)
		installed := 0
		for _, g := range games {
			if g.Installed {
				installed++
			}
		}
		running := d.games.Running()
		engines := d.eng.Status(ctx)
		var availEng, missEng []string
		for name, st := range engines {
			if st.Available {
				availEng = append(availEng, name)
			} else {
				missEng = append(missEng, name)
			}
		}
		sort.Strings(availEng)
		sort.Strings(missEng)
		wines, _ := d.wine.List(ctx)
		modsStatus := d.mods.Status(ctx)
		var lines []string
		lines = append(lines, fmt.Sprintf("Hikari %s (uptime %s)", version, timeSince(d.started)))
		lines = append(lines, fmt.Sprintf("Library: %d games (%d installed), %d running", len(games), installed, len(running)))
		lines = append(lines, fmt.Sprintf("Engines available: %s", joinOrNone(availEng)))
		if len(missEng) > 0 {
			lines = append(lines, fmt.Sprintf("Engines missing: %s", strings.Join(missEng, ", ")))
		}
		lines = append(lines, fmt.Sprintf("Wine/Proton builds: %d", len(wines)))
		if modsStatus.Available {
			lines = append(lines, "Mods backend: ready")
		} else {
			lines = append(lines, "Mods backend: unavailable ("+modsStatus.Reason+")")
		}
		if gpus, err := d.opti.DetectGPUs(ctx); err == nil && len(gpus) > 0 {
			var gnames []string
			for _, g := range gpus {
				gnames = append(gnames, fmt.Sprintf("%s (%s)", g.Name, g.Vendor))
			}
			lines = append(lines, "GPUs: "+strings.Join(gnames, ", "))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "library":
		games, err := d.library.List(ctx, p.Store, p.InstalledOnly)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		d.decorateState(games)
		q := strings.ToLower(strings.TrimSpace(p.Query))
		var filtered []library.Game
		for _, g := range games {
			if q != "" && !strings.Contains(strings.ToLower(g.Title), q) && !strings.Contains(strings.ToLower(g.ID), q) {
				continue
			}
			filtered = append(filtered, g)
		}
		if len(filtered) == 0 {
			return ask.ToolAnswer{Text: "No games matched."}, nil
		}
		var lines []string
		items := make([]ask.ShowItem, 0, min(len(filtered), ask.MaxShowItems))
		lines = append(lines, fmt.Sprintf("%d game(s):", len(filtered)))
		for i, g := range filtered {
			state := "not installed"
			if g.Installed {
				state = "installed"
			}
			detail := fmt.Sprintf("%s · %s · %s", g.Store, g.Platform, state)
			if i < 40 {
				pathNote := ""
				if g.InstallPath != "" {
					pathNote = " at " + ask.PlaceName(g.InstallPath)
				}
				lines = append(lines, fmt.Sprintf("- %s [%s/%s] (%s)%s", g.Title, g.Store, g.ID, detail, pathNote))
			}
			if len(items) < ask.MaxShowItems {
				items = append(items, ask.ShowItem{
					Label:  g.Title,
					Detail: detail,
					Target: fmt.Sprintf("game/%s/%s", g.Store, g.ID),
				})
			}
		}
		if len(filtered) > 40 {
			lines = append(lines, fmt.Sprintf("and %d more", len(filtered)-40))
		}
		return ask.ToolAnswer{
			Text: strings.Join(lines, "\n"),
			Show: &ask.Show{Title: "Library", Items: items},
		}, nil

	case "game":
		g, err := d.resolveAskGame(ctx, askCtx, p.Game)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		s := d.settingsFor(g)
		var lines []string
		lines = append(lines, fmt.Sprintf("Game: %s (%s/%s)", g.Title, g.Store, g.ID))
		lines = append(lines, fmt.Sprintf("Platform: %s | Runner: %s | Installed: %v", g.Platform, g.Runner, g.Installed))
		if g.InstallPath != "" {
			lines = append(lines, "Install path: "+ask.PlaceName(g.InstallPath))
		}
		if g.Executable != "" {
			lines = append(lines, "Executable: "+ask.PlaceName(g.Executable))
		}
		if s.TargetExe != "" {
			lines = append(lines, "Target exe override: "+ask.PlaceName(s.TargetExe))
		}
		if !strings.EqualFold(g.Platform, "Linux") {
			lines = append(lines, fmt.Sprintf("Wine/Proton: %s (%s, bin=%s)", s.WineVersion.Name, s.WineVersion.Type, ask.PlaceName(s.WineVersion.Bin)))
			lines = append(lines, "Wine prefix: "+ask.PlaceName(s.WinePrefix))
			lines = append(lines, fmt.Sprintf("Flags: esync=%v fsync=%v dxvk=%v vkd3d=%v nvapi=%v fsr=%v(sharp=%d) wayland=%v hdr=%v wow64=%v gamemode=%v mangohud=%v fps=%v disable_umu=%v",
				s.EnableEsync, s.EnableFsync, s.AutoInstallDxvk, s.AutoInstallVkd3d, s.AutoInstallDxvkNvapi,
				s.EnableFSR, s.MaxSharpness, s.EnableWineWayland, s.EnableHDR, s.EnableWoW64,
				s.UseGameMode, s.ShowMangoHud, s.ShowFPS, s.DisableUMU))
		}
		if s.LauncherArgs != "" {
			lines = append(lines, "Launcher args: "+s.LauncherArgs)
		}
		if len(s.Environment) > 0 {
			var envs []string
			for _, ev := range s.Environment {
				envs = append(envs, ev.Key+"="+maskEnvValue(ev.Key, ev.Value))
			}
			lines = append(lines, "Environment: "+strings.Join(envs, ", "))
		}
		if modKey := d.modsKeyFor(ctx, g); modKey != "" {
			lines = append(lines, "Mods handler: "+modKey)
		}
		return ask.ToolAnswer{
			Text: strings.Join(lines, "\n"),
			Show: &ask.Show{
				Title: g.Title,
				Items: []ask.ShowItem{{Label: g.Title, Detail: g.Store, Target: fmt.Sprintf("game/%s/%s", g.Store, g.ID)}},
			},
		}, nil

	case "hardware":
		hw := d.detectHardwareProfile(ctx)
		return ask.ToolAnswer{Text: launch.FormatHardwareProfile(hw)}, nil

	case "deps":
		g, err := d.resolveAskGame(ctx, askCtx, p.Game)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if strings.EqualFold(g.Platform, "Linux") {
			return ask.ToolAnswer{Text: fmt.Sprintf("%s is a native Linux game (no Windows PE dependencies).", g.Title)}, nil
		}
		s := d.settingsFor(g)
		wt := launch.WinePlain
		if s.WineVersion.Type == "proton" {
			wt = launch.WineProtonUmu
		}
		ov := map[string]string{}
		for _, e := range s.Environment {
			if strings.EqualFold(e.Key, "WINEDLLOVERRIDES") {
				for _, part := range strings.Split(e.Value, ";") {
					if k, v, ok := strings.Cut(part, "="); ok {
						ov[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
					}
				}
			}
		}
		rep := launch.AnalyzeDependencies(d.gameExePath(g), g.InstallPath, s.WinePrefix, wt, ov)
		lines := append([]string{fmt.Sprintf("Dependency analysis for %s (%s/%s):", g.Title, g.Store, g.ID)}, formatDependencyReport(rep)...)
		if len(lines) == 1 {
			lines = append(lines, "No missing DLLs, unregistered proxy DLLs, or extra winetricks verbs detected.")
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "engines":
		engines := d.eng.Status(ctx)
		names := make([]string, 0, len(engines))
		for k := range engines {
			names = append(names, k)
		}
		sort.Strings(names)
		var lines []string
		for _, k := range names {
			st := engines[k]
			if !st.Available {
				lines = append(lines, fmt.Sprintf("- %s: missing", k))
			} else {
				lines = append(lines, fmt.Sprintf("- %s: %s (%s)", k, st.Version, ask.PlaceName(st.Path)))
			}
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "wines":
		versions, err := d.wine.List(ctx)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(versions) == 0 {
			return ask.ToolAnswer{Text: "No Wine or Proton builds found."}, nil
		}
		var lines []string
		for _, v := range versions {
			lines = append(lines, fmt.Sprintf("- %s (type=%s, source=%s, bin=%s)", v.Name, v.Type, v.Source, ask.PlaceName(v.Bin)))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "wine_releases":
		releases, err := d.wine.Releases(ctx)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		q := strings.ToLower(strings.TrimSpace(p.Query))
		var lines []string
		for _, r := range releases {
			if q != "" && !strings.Contains(strings.ToLower(r.Tag), q) && !strings.Contains(strings.ToLower(r.Name), q) {
				continue
			}
			lines = append(lines, fmt.Sprintf("- %s (%s, %.0f MB)", r.Tag, r.Name, float64(r.Size)/(1024*1024)))
			if len(lines) >= 20 {
				break
			}
		}
		if len(lines) == 0 {
			return ask.ToolAnswer{Text: "No downloadable Wine/Proton releases matched."}, nil
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "prefixes":
		games, _ := d.library.List(ctx, "", true)
		seen := map[string][]string{}
		for _, g := range games {
			if strings.EqualFold(g.Platform, "Linux") {
				continue
			}
			s := d.settingsFor(g)
			if s.WinePrefix != "" {
				clean := filepath.Clean(s.WinePrefix)
				seen[clean] = append(seen[clean], g.Title)
			}
		}
		if entries, err := os.ReadDir(launch.DefaultPrefixDir()); err == nil {
			for _, e := range entries {
				if e.IsDir() && !strings.Contains(e.Name(), ".bak-") {
					clean := filepath.Clean(filepath.Join(launch.DefaultPrefixDir(), e.Name()))
					if _, ok := seen[clean]; !ok {
						seen[clean] = nil
					}
				}
			}
		}
		if len(seen) == 0 {
			return ask.ToolAnswer{Text: "No Wine prefixes found."}, nil
		}
		paths := make([]string, 0, len(seen))
		for k := range seen {
			paths = append(paths, k)
		}
		sort.Strings(paths)
		var lines []string
		for _, path := range paths {
			info := launch.InspectPrefix(path, "", launch.WinePlain)
			status := "missing"
			if info.Exists {
				status = fmt.Sprintf("ok (%d MB, sysreg=%v, syswow64=%v)", info.SizeBytes/(1024*1024), info.HasSystemReg, info.HasSysWOW64)
				if len(info.Issues) > 0 {
					status = "issues: " + strings.Join(info.Issues, "; ")
				}
			}
			who := ""
			if len(seen[path]) > 0 {
				who = " [" + strings.Join(seen[path], ", ") + "]"
			}
			lines = append(lines, fmt.Sprintf("- %s%s: %s", ask.PlaceName(path), who, status))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "running":
		running := d.games.Running()
		if len(running) == 0 {
			return ask.ToolAnswer{Text: "No games are currently running."}, nil
		}
		var lines []string
		for _, rg := range running {
			lines = append(lines, fmt.Sprintf("- %s/%s (pid=%d, started=%s)", rg.Store, rg.ID, rg.Pid, rg.StartedAt.Format(time.RFC3339)))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "sources":
		var lines []string
		lines = append(lines, "Scan sources:")
		for _, src := range d.scan.Sources() {
			lines = append(lines, fmt.Sprintf("- %s (%s): enabled=%v detected=%v", src.ID, src.Name, d.sourceEnabled(src.ID), src.Found))
		}
		lines = append(lines, fmt.Sprintf("- hubcap: enabled=%v", d.sourceEnabled("hubcap")))
		dlSources := d.srcs.List()
		if len(dlSources) > 0 {
			lines = append(lines, "Download catalogs:")
			for _, s := range dlSources {
				lines = append(lines, fmt.Sprintf("- %s (%s, %d games)", s.Name, s.URL, s.GameCount))
			}
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "logs":
		q := strings.ToLower(strings.TrimSpace(p.Query))
		var lines []string
		header := "Daemon logs:"
		if strings.TrimSpace(p.Game) != "" {
			g, err := d.resolveAskGame(ctx, askCtx, p.Game)
			if err != nil {
				return ask.ToolAnswer{}, err
			}
			if rec, ok := d.games.LastRun(g.Store, g.ID); ok {
				header = fmt.Sprintf("Launch logs for %s (exit=%d):", g.Title, rec.ExitCode)
				lines = rec.Lines
			} else {
				return ask.ToolAnswer{Text: fmt.Sprintf("No launch logs recorded for %s in this daemon session.", g.Title)}, nil
			}
		} else if askCtx.Data.Game != "" && p.Query != "" {
			if g, err := d.resolveAskGame(ctx, askCtx, ""); err == nil {
				if rec, ok := d.games.LastRun(g.Store, g.ID); ok {
					header = fmt.Sprintf("Launch logs for %s (exit=%d):", g.Title, rec.ExitCode)
					lines = rec.Lines
				} else {
					return ask.ToolAnswer{Text: fmt.Sprintf("No launch logs recorded for %s in this daemon session.", g.Title)}, nil
				}
			}
		}
		if len(lines) == 0 && strings.TrimSpace(p.Game) == "" {
			if d.logRing == nil {
				return ask.ToolAnswer{Text: "No daemon log entries yet."}, nil
			}
			lines = d.logRing.Lines(120)
		}
		if q != "" {
			var filtered []string
			for _, ln := range lines {
				if strings.Contains(strings.ToLower(ln), q) {
					filtered = append(filtered, ln)
				}
			}
			lines = filtered
			if len(lines) == 0 {
				return ask.ToolAnswer{Text: fmt.Sprintf("No log lines matched %q.", p.Query)}, nil
			}
		}
		lines = dedupeConsecutiveLines(lines)
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		return ask.ToolAnswer{Text: header + "\n" + strings.Join(lines, "\n")}, nil

	case "report":
		return ask.ToolAnswer{Text: d.report(ctx)}, nil

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown scope %q", p.Scope)
	}
}

// ── 2. hikari_diagnose ──

func (d *daemon) toolDiagnose(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Game      string `json:"game"`
		Focus     string `json:"focus"`
		TailLines int    `json:"tail_lines"`
		Network   bool   `json:"network"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}
	if p.Focus == "" {
		p.Focus = "all"
	}
	if p.TailLines <= 0 {
		p.TailLines = 30
	} else if p.TailLines > 120 {
		p.TailLines = 120
	}
	g, err := d.resolveAskGame(ctx, askCtx, p.Game)
	if err != nil {
		return ask.ToolAnswer{}, err
	}
	settings := d.settingsFor(g)

	var out []string
	var problems []string
	hw := d.detectHardwareProfile(ctx)
	out = append(out, fmt.Sprintf("Diagnosis for %s (%s/%s, %s, runner=%s, installed=%v)",
		g.Title, g.Store, g.ID, g.Platform, g.Runner, g.Installed))

	if !g.Installed {
		problems = append(problems, "Game is not installed.")
	}

	// 0. Filesystem, kernel limit & display-server startup traps
	if g.InstallPath != "" {
		if mi := launch.InspectMount(g.InstallPath); mi.FSType != "" {
			if mi.IsNonPOSIX {
				problems = append(problems, fmt.Sprintf("Game install folder is on a non-POSIX filesystem (%s); NTFS/exFAT/FAT32 frequently breaks Wine/Proton permissions, symlinks, and case sensitivity.", mi.FSType))
			}
			if mi.NoExec {
				problems = append(problems, fmt.Sprintf("Game install folder is mounted with noexec (%s); binaries cannot execute from it.", mi.MountPoint))
			}
		}
	}
	if !strings.EqualFold(g.Platform, "Linux") && settings.WinePrefix != "" {
		if mi := launch.InspectMount(settings.WinePrefix); mi.IsNonPOSIX {
			problems = append(problems, fmt.Sprintf("Wine prefix is on a non-POSIX filesystem (%s); Wine/Proton prefixes MUST live on a native Linux filesystem (ext4/btrfs/xfs).", mi.FSType))
		}
	}
	if hw.MaxMapCount > 0 && hw.MaxMapCount < 262144 {
		problems = append(problems, fmt.Sprintf("Kernel vm.max_map_count=%d is low; modern UE5/Unity/AAA games often crash on startup until raised (e.g. 2147483642).", hw.MaxMapCount))
	}
	if !strings.EqualFold(g.Platform, "Linux") && !hw.HasNTSync && settings.EnableEsync && hw.NoFileLimit > 0 && hw.NoFileLimit < 524288 {
		problems = append(problems, fmt.Sprintf("Open-file limit (ulimit -n=%d) is low for Esync without NTSync; disable Esync or raise nofile.", hw.NoFileLimit))
	}
	if settings.EnableWineWayland && hw.DisplayServer == "x11" {
		problems = append(problems, "Wine Wayland (enable_wine_wayland) is enabled on an X11 session; disable it.")
	}
	if settings.EnableHDR && hw.DisplayServer != "wayland" && hw.DisplayServer != "" {
		problems = append(problems, fmt.Sprintf("HDR is enabled on %s; HDR requires a Wayland session with Wine Wayland.", hw.DisplayServer))
	}

	// 1. Last launch log + smart crash diagnosis + external engine/loader logs
	if p.Focus == "all" || p.Focus == "launch" || p.Focus == "mods" {
		wt := launch.WinePlain
		if strings.EqualFold(g.Platform, "Linux") {
			wt = launch.WineNative
		} else if settings.WineVersion.Type == "proton" {
			wt = launch.WineProtonUmu
		}
		if rec, ok := d.games.LastRun(g.Store, g.ID); ok {
			origin := ""
			if rec.Persisted {
				origin = " [persisted crash from previous session]"
			}
			diagTag := ""
			if rec.Diagnostic {
				diagTag = " [diagnostic-mode]"
			}
			out = append(out, fmt.Sprintf("Last run%s%s: running=%v state=%s phase=%s duration=%dms exit_code=%d started=%s lines=%d dropped=%d",
				origin, diagTag, rec.Running, rec.State, rec.Phase, rec.DurationMs, rec.ExitCode, rec.StartedAt.Format(time.RFC3339), rec.TotalLines, rec.DroppedLines))
			if rec.Error != "" {
				problems = append(problems, "Last launch error: "+rec.Error)
				out = append(out, "Last run error: "+rec.Error)
			}
			if note := d.stopNote(ctx, g.Store, g.ID, rec); note != nil && note.Message != "" {
				problems = append(problems, fmt.Sprintf("Mod loader stop note (%s): %s", note.Loader, note.Message))
				out = append(out, fmt.Sprintf("Loader stop note: %s (%s)", note.Message, ask.PlaceName(note.Log)))
				if note.Fix != "" {
					out = append(out, "Suggested fix: "+note.Fix)
				}
			}
			extLogs := launch.CollectExternalLogs(g.InstallPath, settings.WinePrefix, wt, rec.StartedAt)
			analysis := launch.AnalyzeRunLog(rec, extLogs)
			for _, f := range analysis.Findings {
				problems = append(problems, fmt.Sprintf("[%s] %s", f.Category, f.Summary))
			}
			out = append(out, launch.FormatCrashDiagnosis(analysis)...)
			if len(rec.HeadLines) > 0 && rec.DroppedLines > 0 {
				head := rec.HeadLines
				if len(head) > 15 {
					head = head[:15]
				}
				out = append(out, "Startup head lines:\n  "+strings.Join(head, "\n  "))
			}
			if len(rec.ErrorLines) > 0 {
				out = append(out, "Preserved error lines:\n  "+strings.Join(lastLines(rec.ErrorLines, 25), "\n  "))
			} else if len(rec.Lines) > 0 {
				if notable := findNotableLogLines(rec.Lines, 25); len(notable) > 0 {
					out = append(out, "Notable log lines (errors/warnings/assertions):\n  "+strings.Join(notable, "\n  "))
				}
			}
			if len(rec.Lines) > 0 {
				deduped := dedupeConsecutiveLines(rec.Lines)
				tail := lastLines(deduped, p.TailLines)
				out = append(out, "Last launch log tail:\n  "+strings.Join(tail, "\n  "))
			}
		} else {
			out = append(out, "Last run: no launch or crash snapshot recorded.")
			if extLogs := launch.CollectExternalLogs(g.InstallPath, settings.WinePrefix, wt, time.Time{}); len(extLogs) > 0 {
				analysis := launch.AnalyzeRunLog(launch.RunLog{}, extLogs)
				out = append(out, launch.FormatCrashDiagnosis(analysis)...)
			}
		}
	}

	// 2. Dry-run launch plan + exe check + WINEDLLOVERRIDES verification
	var modOverrides map[string]string
	modKey := d.modsKeyFor(ctx, g)
	if modKey != "" {
		modOverrides = d.modOverrides(ctx, g)
	}
	if p.Focus == "all" || p.Focus == "launch" || p.Focus == "prefix" || p.Focus == "mods" {
		if err := checkTargetExe(g, settings.TargetExe); err != nil {
			problems = append(problems, "Target executable check failed: "+err.Error())
		}
		if g.Installed && g.Runner != library.RunnerSteam && g.Source != library.SourceDemo {
			umuID := ""
			if !settings.DisableUMU {
				if id, uErr := d.umu.Resolve(ctx, g.Store, g.ID); uErr == nil {
					umuID = id
				}
			}
			plan, buildErr := launch.Build(g, settings, d.paths, d.eng, launch.Options{
				UmuID:        umuID,
				ModOverrides: modOverrides,
			})
			if buildErr != nil {
				problems = append(problems, "Launch plan failed: "+buildErr.Error())
				out = append(out, "Launch plan ERROR: "+buildErr.Error())
			} else {
				out = append(out, fmt.Sprintf("Launch plan: wine_type=%s exe=%s", plan.WineType, ask.PlaceName(plan.Exe)))
				if plan.Exe != "" {
					if _, stErr := os.Stat(plan.Exe); stErr != nil {
						problems = append(problems, "Executable missing on disk: "+ask.PlaceName(plan.Exe))
					}
				}
				if ov := plan.Env["WINEDLLOVERRIDES"]; ov != "" {
					out = append(out, "WINEDLLOVERRIDES: "+ov)
				}
				if len(modOverrides) > 0 {
					ov := strings.ToLower(plan.Env["WINEDLLOVERRIDES"])
					for dll := range modOverrides {
						if !strings.Contains(ov, strings.ToLower(dll)+"=") {
							problems = append(problems, fmt.Sprintf("Required mod DLL override %q is missing from WINEDLLOVERRIDES", dll))
						}
					}
				}
			}
		}
	}

	// 3. Wine prefix health
	if !strings.EqualFold(g.Platform, "Linux") && (p.Focus == "all" || p.Focus == "launch" || p.Focus == "prefix") {
		wt := launch.WinePlain
		if settings.WineVersion.Type == "proton" {
			wt = launch.WineProtonUmu
		}
		pInfo := launch.InspectPrefix(settings.WinePrefix, settings.WineVersion.Bin, wt)
		out = append(out, fmt.Sprintf("Wine prefix (%s): exists=%v proton=%v system.reg=%v user.reg=%v syswow64=%v dxvk=%q vkd3d=%q nvapi=%q",
			ask.PlaceName(pInfo.Path), pInfo.Exists, pInfo.Proton, pInfo.HasSystemReg, pInfo.HasUserReg, pInfo.HasSysWOW64,
			pInfo.DXVK, pInfo.VKD3D, pInfo.NVAPI))
		if pInfo.WinVersion != "" || pInfo.VirtualDesktop != "" || len(pInfo.FontReplacements) > 0 {
			var regBits []string
			if pInfo.WinVersion != "" {
				regBits = append(regBits, "win_version="+pInfo.WinVersion)
			}
			if pInfo.VirtualDesktop != "" {
				regBits = append(regBits, "virtual_desktop="+pInfo.VirtualDesktop)
			}
			if len(pInfo.FontReplacements) > 0 {
				regBits = append(regBits, fmt.Sprintf("font_substitutes=%d", len(pInfo.FontReplacements)))
			}
			out = append(out, "Prefix config: "+strings.Join(regBits, ", "))
		}
		if len(pInfo.InstalledVerbs) > 0 {
			out = append(out, "Installed winetricks verbs: "+strings.Join(pInfo.InstalledVerbs, ", "))
		}
		if len(pInfo.Overrides) > 0 {
			var ovs []string
			for k, v := range pInfo.Overrides {
				ovs = append(ovs, k+"="+v)
			}
			sort.Strings(ovs)
			out = append(out, "Prefix registry DLL overrides: "+strings.Join(ovs, "; "))
		}
		if len(pInfo.Backups) > 0 {
			out = append(out, fmt.Sprintf("Prefix backups available: %d", len(pInfo.Backups)))
		}
		for _, issue := range pInfo.Issues {
			problems = append(problems, "Prefix: "+issue)
		}
		if settings.EnableHDR && !settings.EnableWineWayland {
			problems = append(problems, "HDR is enabled but Wine Wayland (enable_wine_wayland) is off; HDR requires Wine Wayland.")
		}
		if settings.WineVersion.Bin == "" && g.Runner != library.RunnerSteam && g.Source != library.SourceDemo {
			problems = append(problems, "No Wine/Proton build is assigned to this game.")
		}

		// 3b. PE architecture, missing Wine DLLs & unregistered proxy DLLs
		ovMap := map[string]string{}
		for k, v := range modOverrides {
			ovMap[strings.ToLower(k)] = v
		}
		for _, ev := range settings.Environment {
			if strings.EqualFold(ev.Key, "WINEDLLOVERRIDES") {
				for _, part := range strings.Split(ev.Value, ";") {
					if k, v, ok := strings.Cut(part, "="); ok {
						ovMap[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
					}
				}
			}
		}
		depRep := launch.AnalyzeDependencies(d.gameExePath(g), g.InstallPath, settings.WinePrefix, wt, ovMap)
		out = append(out, formatDependencyReport(depRep)...)
		if depRep.Arch == "x86" && pInfo.Exists && !pInfo.HasSysWOW64 && wt == launch.WinePlain {
			problems = append(problems, "32-bit Windows executable on a prefix without syswow64.")
		}
		if len(depRep.MissingDLLs) > 0 {
			problems = append(problems, fmt.Sprintf("Missing runtime DLLs (%s); recommended winetricks: %s",
				strings.Join(depRep.MissingDLLs, ", "), strings.Join(depRep.RecommendedVerbs, ", ")))
		}
		if len(depRep.UnregisteredProxyDLL) > 0 {
			problems = append(problems, fmt.Sprintf("Proxy DLLs in game folder lack native,builtin override: %s",
				strings.Join(depRep.UnregisteredProxyDLL, ", ")))
		}
		if len(depRep.LocaleHints) > 0 {
			if cjkFont := launch.DetectSystemCJKFont(ctx); cjkFont != "" {
				out = append(out, "Host Japanese/CJK font available for instant font_substitutes: "+cjkFont)
			}
			userLocDir := launch.UserLocalesDir(d.paths.DataDir)
			hostJP, userJP, activeJP := launch.LocaleStatus(ctx, "ja_JP.UTF-8", userLocDir)
			switch {
			case hostJP:
				out = append(out, fmt.Sprintf("Japanese locale status: active on host (%s).", activeJP))
			case userJP:
				out = append(out, fmt.Sprintf("Japanese locale status: active in Hikari isolated per-game LOCPATH (%s, %s) — desktop stays unchanged.", activeJP, ask.PlaceName(userLocDir)))
			default:
				problems = append(problems, "Japanese locale (ja_JP.UTF-8) is not active on host or in Hikari's per-game LOCPATH; run hikari_prefix_plan(action=\"locale\", locale=\"ja_JP.UTF-8\", apply_now=true) to compile it strictly for this game without sudo or changing desktop language.")
			}
		}
		// Distinguish "locale requested for the game" from "locale actually active".
		userLocDir := launch.UserLocalesDir(d.paths.DataDir)
		checkedLocales := map[string]bool{}
		if len(depRep.LocaleHints) > 0 {
			checkedLocales["ja_jp.utf-8"] = true
			checkedLocales["ja_jp.utf8"] = true
		}
		for _, ev := range settings.Environment {
			if ev.Key == "LANG" || ev.Key == "LC_ALL" || ev.Key == "HOST_LC_ALL" {
				val := strings.TrimSpace(ev.Value)
				lowVal := strings.ToLower(val)
				if val == "" || lowVal == "c" || lowVal == "posix" || checkedLocales[lowVal] {
					continue
				}
				checkedLocales[lowVal] = true
				hOK, uOK, _ := launch.LocaleStatus(ctx, val, userLocDir)
				if !hOK && !uOK {
					problems = append(problems, fmt.Sprintf("Game requests %s=%s, but that locale is NOT active on host or in Hikari's per-game LOCPATH; run hikari_prefix_plan(action=\"locale\", locale=%q, apply_now=true).", ev.Key, val, val))
				}
			}
		}
		for _, ac := range depRep.AntiCheat {
			switch ac {
			case "Easy Anti-Cheat":
				if !settings.EacRuntime {
					problems = append(problems, "Easy Anti-Cheat detected, but eac_runtime is off.")
				}
			case "BattlEye":
				if !settings.BattlEyeRuntime {
					problems = append(problems, "BattlEye detected, but battleye_runtime is off.")
				}
			default:
				problems = append(problems, fmt.Sprintf("%s detected — this kernel anti-cheat blocks Linux/Wine natively.", ac))
			}
		}
	}

	// 4. Mod health
	if modKey != "" && (p.Focus == "all" || p.Focus == "mods" || p.Focus == "launch") {
		findings, hErr := d.mods.Health(ctx, modKey, "", p.Network)
		if hErr != nil {
			out = append(out, "Mods health error: "+hErr.Error())
		} else {
			out = append(out, fmt.Sprintf("Mods handler %q: %d finding(s), broken=%d, fixable_by_repair=%v",
				modKey, len(findings), mods.Broken(findings), mods.Fixable(findings)))
			for _, f := range findings {
				line := fmt.Sprintf("  [%s/%s fixable=%v] %s", f.Severity, f.ID, f.Fixable, f.Detail)
				if f.Mod != "" {
					line += " (mod: " + f.Mod + ")"
				}
				out = append(out, line)
				if f.Severity == "error" || f.Severity == "warning" {
					problems = append(problems, fmt.Sprintf("Mod finding %s (%s): %s", f.ID, f.Severity, f.Detail))
				}
			}
		}
	}

	// 5. Performance / Hardware / OptiScaler / GPU
	if p.Focus == "all" || p.Focus == "performance" {
		out = append(out, launch.FormatHardwareProfile(hw))
		if st, sErr := d.opti.Status(ctx, g.ID, d.gameExePath(g), g.InstallPath); sErr == nil && len(st) > 0 {
			out = append(out, fmt.Sprintf("OptiScaler: installed=%v version=%s injection=%s",
				st[0].Installed, st[0].Version, st[0].InjectionDLL))
		}
	}

	if len(problems) > 0 {
		out = append([]string{"Detected issues:\n- " + strings.Join(problems, "\n- "), ""}, out...)
	} else {
		out = append([]string{"No obvious launch, prefix, or mod errors detected.", ""}, out...)
	}

	return ask.ToolAnswer{
		Text: strings.Join(out, "\n"),
		Show: &ask.Show{
			Title: g.Title,
			Items: []ask.ShowItem{{Label: g.Title, Detail: "Open game page", Target: fmt.Sprintf("game/%s/%s", g.Store, g.ID)}},
		},
	}, nil
}

// ── 3. hikari_mods_look ──

func (d *daemon) toolModsLook(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Action  string `json:"action"`
		Game    string `json:"game"`
		Profile string `json:"profile"`
		Query   string `json:"query"`
		Sort    string `json:"sort"`
		ModID   int    `json:"mod_id"`
		FileID  int    `json:"file_id"`
		Network bool   `json:"network"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}
	d.refreshModsSettings()

	switch p.Action {
	case "status":
		st := d.mods.Status(ctx)
		if st.Available {
			return ask.ToolAnswer{Text: fmt.Sprintf("Mods backend: ready (source=%s)", ask.PlaceName(st.Source))}, nil
		}
		return ask.ToolAnswer{Text: "Mods backend: unavailable — " + st.Reason}, nil

	case "account":
		acc, err := d.mods.Account(ctx)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if !acc.Stored {
			return ask.ToolAnswer{Text: "Nexus Mods: not signed in."}, nil
		}
		return ask.ToolAnswer{Text: fmt.Sprintf("Nexus Mods: signed in as %s (premium=%v, mode=%s)", acc.User, acc.Premium, acc.Mode)}, nil

	case "games":
		games, err := d.mods.Games(ctx)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		var lines []string
		items := make([]ask.ShowItem, 0, min(len(games), ask.MaxShowItems))
		for _, g := range games {
			state := "not configured"
			if g.Configured {
				prof := g.DeployedProfile
				if prof == "" && len(g.Profiles) > 0 {
					prof = g.Profiles[0]
				}
				state = fmt.Sprintf("configured, profile=%s, deployed=%v", prof, g.DeployActive)
			}
			lines = append(lines, fmt.Sprintf("- %s (%s): %s", g.Name, g.ID, state))
			if len(items) < ask.MaxShowItems && g.Configured {
				items = append(items, ask.ShowItem{Label: g.Name, Detail: state, Target: "mods/" + g.ID})
			}
		}
		return ask.ToolAnswer{
			Text: strings.Join(lines, "\n"),
			Show: &ask.Show{Title: "Moddable games", Items: items},
		}, nil
	}

	modGame, err := d.resolveModsGame(ctx, askCtx, p.Game)
	if err != nil {
		return ask.ToolAnswer{}, err
	}

	switch p.Action {
	case "installed":
		list, err := d.mods.Installed(ctx, modGame, p.Profile)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(list.Mods) == 0 {
			return ask.ToolAnswer{Text: fmt.Sprintf("%s (profile %s): no mods installed.", modGame, list.Profile)}, nil
		}
		var lines []string
		lines = append(lines, fmt.Sprintf("%s (profile %s): %d mod(s):", modGame, list.Profile, len(list.Mods)))
		for i, m := range list.Mods {
			if i >= 60 {
				lines = append(lines, fmt.Sprintf("and %d more", len(list.Mods)-i))
				break
			}
			mark := "disabled"
			if m.Enabled {
				mark = "enabled"
			}
			lines = append(lines, fmt.Sprintf("- [%s] %s", mark, m.Name))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "health":
		findings, err := d.mods.Health(ctx, modGame, p.Profile, p.Network)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		var lines []string
		lines = append(lines, fmt.Sprintf("Health for %s: %d finding(s), broken=%d, fixable=%v",
			modGame, len(findings), mods.Broken(findings), mods.Fixable(findings)))
		for _, f := range findings {
			line := fmt.Sprintf("- [%s/%s fixable=%v] %s", f.Severity, f.ID, f.Fixable, f.Detail)
			if f.Mod != "" {
				line += " (mod: " + f.Mod + ")"
			}
			lines = append(lines, line)
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "overrides":
		ov, err := d.mods.Overrides(ctx, modGame)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(ov) == 0 {
			return ask.ToolAnswer{Text: fmt.Sprintf("%s requires no Wine DLL overrides.", modGame)}, nil
		}
		var parts []string
		for k, v := range ov {
			parts = append(parts, k+"="+v)
		}
		sort.Strings(parts)
		return ask.ToolAnswer{Text: fmt.Sprintf("%s DLL overrides: %s", modGame, strings.Join(parts, "; "))}, nil

	case "missing":
		miss, err := d.mods.Missing(ctx, modGame, p.Profile)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(miss) == 0 {
			return ask.ToolAnswer{Text: fmt.Sprintf("%s has no missing mod requirements.", modGame)}, nil
		}
		var lines []string
		for _, m := range miss {
			var reqNames []string
			for _, req := range m.Needs {
				reqNames = append(reqNames, fmt.Sprintf("%s (id=%d)", req.Name, req.ModID))
			}
			lines = append(lines, fmt.Sprintf("- %s needs: %s", m.Mod, strings.Join(reqNames, ", ")))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "updates":
		ups, err := d.mods.Updates(ctx, modGame, p.Profile)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(ups) == 0 {
			return ask.ToolAnswer{Text: fmt.Sprintf("All enabled mods for %s are up to date.", modGame)}, nil
		}
		var lines []string
		for _, u := range ups {
			lines = append(lines, fmt.Sprintf("- %s: %s -> %s (file_id=%d %s)", u.Mod, u.InstalledVersion, u.LatestVersion, u.FileID, u.FileName))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "browse":
		page, err := d.mods.Browse(ctx, modGame, p.Query, p.Sort, 0)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if len(page.Results) == 0 {
			return ask.ToolAnswer{Text: "No Nexus mods matched that search."}, nil
		}
		var lines []string
		for i, m := range page.Results {
			if i >= 15 {
				break
			}
			lines = append(lines, fmt.Sprintf("- %s (mod_id=%d, v%s, %d downloads): %s", m.Name, m.ModID, m.Version, m.Downloads, m.Summary))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "files":
		if p.ModID <= 0 {
			return ask.ToolAnswer{}, fmt.Errorf("files requires mod_id")
		}
		modInfo, files, err := d.mods.Files(ctx, modGame, p.ModID)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		var lines []string
		lines = append(lines, fmt.Sprintf("Files for %s (mod_id=%d):", modInfo.Name, modInfo.ModID))
		for i, f := range files {
			if i >= 20 {
				break
			}
			lines = append(lines, fmt.Sprintf("- file_id=%d %s (v%s, %s)", f.FileID, f.Name, f.Version, f.Category))
		}
		return ask.ToolAnswer{Text: strings.Join(lines, "\n")}, nil

	case "downloads":
		if p.ModID <= 0 {
			return ask.ToolAnswer{}, fmt.Errorf("downloads requires mod_id")
		}
		found, err := d.mods.Downloads(ctx, modGame, p.ModID, p.FileID)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if found == "" {
			return ask.ToolAnswer{Text: fmt.Sprintf("No downloaded archive found yet for mod_id=%d.", p.ModID)}, nil
		}
		return ask.ToolAnswer{Text: fmt.Sprintf("Downloaded archive ready at %s", ask.PlaceName(found))}, nil

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown mods action %q", p.Action)
	}
}

func (d *daemon) resolveModsGame(ctx context.Context, askCtx ask.AskContext, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		if askCtx.Data.ModsGame != "" {
			ref = askCtx.Data.ModsGame
		} else if askCtx.Data.Game != "" {
			if g, err := d.resolveAskGame(ctx, askCtx, askCtx.Data.Game); err == nil {
				if key := d.modsKeyFor(ctx, g); key != "" {
					return key, nil
				}
				ref = g.Title
			}
		}
	}
	if ref == "" {
		return "", ask.PlainWhy("Name a moddable game, or open its page first.")
	}
	games, err := d.mods.Games(ctx)
	if err != nil {
		return "", err
	}
	for _, g := range games {
		if strings.EqualFold(g.ID, ref) || strings.EqualFold(g.Name, ref) {
			return g.ID, nil
		}
	}
	// Try resolving via library game -> mod handler.
	if lg, err := d.resolveAskGame(ctx, askCtx, ref); err == nil {
		if key := d.modsKeyFor(ctx, lg); key != "" {
			return key, nil
		}
		return "", ask.PlainWhy(fmt.Sprintf("Hikari has no mod handler for %s.", lg.Title))
	}
	low := strings.ToLower(ref)
	var hits []mods.Game
	for _, g := range games {
		if strings.Contains(strings.ToLower(g.ID), low) || strings.Contains(strings.ToLower(g.Name), low) {
			hits = append(hits, g)
		}
	}
	if len(hits) == 1 {
		return hits[0].ID, nil
	}
	return "", ask.PlainWhy(fmt.Sprintf("No moddable game matching %q was found.", ref))
}

// ── 4. hikari_game_settings ──

func (d *daemon) toolGameSettings(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Game             string            `json:"game"`
		WineName         string            `json:"wine_name"`
		Changes          map[string]any    `json:"changes"`
		EnvironmentSet   map[string]string `json:"environment_set"`
		EnvironmentUnset []string          `json:"environment_unset"`
		OptiScaler       string            `json:"optiscaler"`
		Upscaler         string            `json:"upscaler"`
		FrameGen         bool              `json:"framegen"`
		Reason           string            `json:"reason"`
		ApplyNow         *bool             `json:"apply_now"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}
	g, err := d.resolveAskGame(ctx, askCtx, p.Game)
	if err != nil {
		return ask.ToolAnswer{}, err
	}
	before := d.settingsFor(g)
	after := before

	var changes []ask.Change
	var notes []string
	warn := false

	if p.Reason != "" {
		notes = append(notes, p.Reason)
	}

	// Resolve wine_name if given.
	if p.WineName != "" {
		versions, vErr := d.wine.List(ctx)
		if vErr != nil {
			return ask.ToolAnswer{}, vErr
		}
		var picked *winemgr.Version
		for i := range versions {
			if strings.EqualFold(versions[i].Name, p.WineName) {
				picked = &versions[i]
				break
			}
		}
		if picked == nil {
			low := strings.ToLower(p.WineName)
			var matches []winemgr.Version
			for _, v := range versions {
				if strings.Contains(strings.ToLower(v.Name), low) {
					matches = append(matches, v)
				}
			}
			if len(matches) == 1 {
				picked = &matches[0]
			}
		}
		if picked == nil {
			var avail []string
			for _, v := range versions {
				avail = append(avail, v.Name)
			}
			if len(avail) > 0 {
				return ask.ToolAnswer{}, fmt.Errorf("no installed Wine/Proton build named %q. Installed: %s", p.WineName, strings.Join(avail, ", "))
			}
			return ask.ToolAnswer{}, fmt.Errorf("no installed Wine/Proton build named %q; inspect wines first", p.WineName)
		}
		after.WineVersion = config.WineVersion{Bin: picked.Bin, Name: picked.Name, Type: picked.Type}
	}

	// Apply requested field overrides into a fresh GameSettings copy so
	// pointer fields like before.Gamescope are never mutated in place.
	if len(p.Changes) > 0 {
		baseMap := map[string]any{}
		b, _ := json.Marshal(after)
		_ = json.Unmarshal(b, &baseMap)
		for k, v := range p.Changes {
			if _, known := baseMap[k]; !known {
				return ask.ToolAnswer{}, fmt.Errorf("unknown game setting %q", k)
			}
			if k == "wine_prefix" {
				if s, ok := v.(string); ok {
					v = expandHome(s)
				}
			}
			if k == "gamescope" {
				if sub, ok := v.(map[string]any); ok {
					existing, _ := baseMap["gamescope"].(map[string]any)
					if existing == nil {
						existing = map[string]any{}
					}
					for sk, sv := range sub {
						existing[sk] = sv
					}
					baseMap["gamescope"] = existing
					continue
				}
			}
			baseMap[k] = v
		}
		merged, err := json.Marshal(baseMap)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		var next config.GameSettings
		if err := json.Unmarshal(merged, &next); err != nil {
			return ask.ToolAnswer{}, fmt.Errorf("invalid setting value: %w", err)
		}
		after = next
	}

	// Apply environment_set / environment_unset.
	if len(p.EnvironmentSet) > 0 || len(p.EnvironmentUnset) > 0 {
		envMap := map[string]string{}
		for _, e := range after.Environment {
			envMap[e.Key] = e.Value
		}
		for k, v := range p.EnvironmentSet {
			if strings.TrimSpace(k) != "" {
				envMap[strings.TrimSpace(k)] = v
			}
		}
		for _, k := range p.EnvironmentUnset {
			delete(envMap, strings.TrimSpace(k))
		}
		keys := make([]string, 0, len(envMap))
		for k := range envMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		after.Environment = make([]config.EnvVar, 0, len(keys))
		for _, k := range keys {
			after.Environment = append(after.Environment, config.EnvVar{Key: k, Value: envMap[k]})
		}
	}

	if err := checkTargetExe(g, after.TargetExe); err != nil {
		return ask.ToolAnswer{}, ask.PlainWhy(err.Error())
	}
	if after.TargetExe != before.TargetExe {
		if after.TargetExe != "" {
			if err := checkTargetExeInGameDir(g, after.TargetExe); err != nil {
				return ask.ToolAnswer{}, ask.PlainWhy(err.Error())
			}
		}
		warn = true
		notes = append(notes, "Changing target_exe alters which executable launches for this game")
	}
	if gamescopeAdditionalOptionsChanged(before.Gamescope, after.Gamescope) {
		warn = true
		notes = append(notes, "Gamescope additional_options injects extra command-line arguments")
	}
	if dangerousEnvChanged(before.Environment, after.Environment) {
		warn = true
		notes = append(notes, "This changes execution-sensitive environment variables and requires your confirmation")
	}
	if after.EnableHDR && !after.EnableWineWayland {
		notes = append(notes, "HDR requires Wine Wayland; enable_wine_wayland is still off")
	}
	if after.WinePrefix != before.WinePrefix {
		warn = true
		notes = append(notes, "Changing the Wine prefix switches the game's save files and prefix registry")
	}

	diffs := diffGameSettings(before, after)
	if len(diffs) > 0 {
		payload, _ := json.Marshal(settingsChangePayload{Store: g.Store, ID: g.ID, Settings: after})
		undoPayload, _ := json.Marshal(settingsChangePayload{Store: g.Store, ID: g.ID, Settings: before})
		// First row holds the atomic settings write; additional diffs display cleanly as labels.
		for i, diff := range diffs {
			ch := ask.Change{
				Kind:  "game.settings",
				Label: diff.label,
				From:  diff.from,
				To:    diff.to,
			}
			if i == 0 {
				ch.Params = payload
				ch.Undo = undoPayload
			} else {
				ch.Kind = "display.only"
			}
			changes = append(changes, ch)
		}
	}

	if p.OptiScaler == "install" {
		if !g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not installed.", g.Title))
		}
		payload, _ := json.Marshal(optiChangePayload{
			Store: g.Store, ID: g.ID, Action: "install", Upscaler: p.Upscaler, FrameGen: p.FrameGen,
		})
		undoPayload, _ := json.Marshal(optiChangePayload{Store: g.Store, ID: g.ID, Action: "uninstall"})
		detail := "install"
		if p.Upscaler != "" {
			detail = "install (" + p.Upscaler + ")"
		}
		changes = append(changes, ask.Change{
			Kind:   "opti.change",
			Label:  "OptiScaler for " + g.Title,
			To:     detail,
			Params: payload,
			Undo:   undoPayload,
		})
	} else if p.OptiScaler == "uninstall" {
		warn = true
		notes = append(notes, "Uninstalling OptiScaler removes its injected files and cannot be undone automatically")
		payload, _ := json.Marshal(optiChangePayload{Store: g.Store, ID: g.ID, Action: "uninstall"})
		changes = append(changes, ask.Change{
			Kind:   "opti.change",
			Label:  "OptiScaler for " + g.Title,
			From:   "installed",
			To:     "uninstall",
			Params: payload,
		})
	}

	if len(changes) == 0 {
		return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("Those settings for %s already match.", g.Title))
	}

	plan := &ask.Plan{
		Tool:    "hikari_game_settings",
		Says:    fmt.Sprintf("Update settings for %s", g.Title),
		Yes:     "Apply settings",
		Notes:   notes,
		Warn:    warn,
		Changes: changes,
	}
	return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
}

type settingsDiff struct{ label, from, to string }

func diffGameSettings(a, b config.GameSettings) []settingsDiff {
	var out []settingsDiff
	add := func(label, from, to string) {
		if from != to {
			out = append(out, settingsDiff{label: label, from: from, to: to})
		}
	}
	addBool := func(label string, from, to bool) {
		if from != to {
			out = append(out, settingsDiff{label: label, from: boolWord(from), to: boolWord(to)})
		}
	}
	add("Wine/Proton build", a.WineVersion.Name+" ("+a.WineVersion.Type+")", b.WineVersion.Name+" ("+b.WineVersion.Type+")")
	add("Wine prefix", ask.PlaceName(a.WinePrefix), ask.PlaceName(b.WinePrefix))
	add("Target executable", ask.PlaceName(a.TargetExe), ask.PlaceName(b.TargetExe))
	add("Launcher arguments", a.LauncherArgs, b.LauncherArgs)
	add("Language", a.Language, b.Language)
	add("Saves path", ask.PlaceName(a.SavesPath), ask.PlaceName(b.SavesPath))
	addBool("Esync", a.EnableEsync, b.EnableEsync)
	addBool("Fsync", a.EnableFsync, b.EnableFsync)
	addBool("FSR", a.EnableFSR, b.EnableFSR)
	if a.MaxSharpness != b.MaxSharpness {
		add("FSR sharpness", fmt.Sprintf("%d", a.MaxSharpness), fmt.Sprintf("%d", b.MaxSharpness))
	}
	addBool("DXVK", a.AutoInstallDxvk, b.AutoInstallDxvk)
	addBool("VKD3D", a.AutoInstallVkd3d, b.AutoInstallVkd3d)
	addBool("DXVK NVAPI", a.AutoInstallDxvkNvapi, b.AutoInstallDxvkNvapi)
	addBool("GameMode", a.UseGameMode, b.UseGameMode)
	addBool("MangoHud", a.ShowMangoHud, b.ShowMangoHud)
	addBool("FPS counter", a.ShowFPS, b.ShowFPS)
	addBool("Wine Wayland", a.EnableWineWayland, b.EnableWineWayland)
	addBool("HDR", a.EnableHDR, b.EnableHDR)
	addBool("WoW64", a.EnableWoW64, b.EnableWoW64)
	addBool("NVIDIA Prime", a.NvidiaPrime, b.NvidiaPrime)
	addBool("Disable UMU", a.DisableUMU, b.DisableUMU)
	addBool("Prefer system libs", a.PreferSystemLibs, b.PreferSystemLibs)
	addBool("Offline mode", a.OfflineMode, b.OfflineMode)
	addBool("EAC runtime", a.EacRuntime, b.EacRuntime)
	addBool("BattlEye runtime", a.BattlEyeRuntime, b.BattlEyeRuntime)
	addBool("EOS overlay", a.EnableEOSOverlay, b.EnableEOSOverlay)
	if rawEnvString(a.Environment) != rawEnvString(b.Environment) {
		add("Environment", envString(a.Environment), envString(b.Environment))
	}
	if !gamescopeEqual(a.Gamescope, b.Gamescope) {
		fromGS := formatGamescopeSummary(a.Gamescope)
		toGS := formatGamescopeSummary(b.Gamescope)
		if fromGS == toGS {
			fromGS = formatGamescopeDetail(a.Gamescope)
			toGS = formatGamescopeDetail(b.Gamescope)
		}
		out = append(out, settingsDiff{label: "Gamescope", from: fromGS, to: toGS})
	}
	return out
}

func gamescopeEqual(a, b *config.GamescopeSettings) bool {
	var av, bv config.GamescopeSettings
	if a != nil {
		av = *a
	}
	if b != nil {
		bv = *b
	}
	return av == bv
}

func gamescopeAdditionalOptionsChanged(a, b *config.GamescopeSettings) bool {
	var ao, bo string
	if a != nil {
		ao = strings.TrimSpace(a.AdditionalOptions)
	}
	if b != nil {
		bo = strings.TrimSpace(b.AdditionalOptions)
	}
	return ao != bo
}

func formatGamescopeDetail(g *config.GamescopeSettings) string {
	if g == nil {
		return "off"
	}
	return fmt.Sprintf("upscale=%s limiter=%s (%s)", boolWord(g.EnableUpscaling), boolWord(g.EnableLimiter), formatGamescopeSummary(g))
}

func checkTargetExeInGameDir(g library.Game, target string) error {
	if g.InstallPath == "" {
		return fmt.Errorf("cannot change target_exe without a known game install folder")
	}
	path := strings.TrimSpace(target)
	if !filepath.IsAbs(path) {
		path = filepath.Join(g.InstallPath, path)
	}
	rootResolved, err := filepath.EvalSymlinks(g.InstallPath)
	if err != nil {
		return fmt.Errorf("cannot resolve game install folder %s", ask.PlaceName(g.InstallPath))
	}
	exeResolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("cannot resolve target executable %s", ask.PlaceName(path))
	}
	rootClean := filepath.Clean(rootResolved)
	exeClean := filepath.Clean(exeResolved)
	if exeClean != rootClean && !strings.HasPrefix(exeClean, rootClean+string(filepath.Separator)) {
		return fmt.Errorf("target executable must stay inside the game's install folder")
	}
	return nil
}

var dangerousEnvKeys = map[string]bool{
	"LD_PRELOAD":      true,
	"LD_LIBRARY_PATH": true,
	"LD_AUDIT":        true,
	"LD_DEBUG_OUTPUT": true,
	"LOCPATH":         true,
	"PATH":            true,
	"WINE":            true,
	"PROTONPATH":      true,
	"WINELOADER":      true,
	"WINESERVER":      true,
}

func dangerousEnvChanged(before, after []config.EnvVar) bool {
	bMap := map[string]string{}
	for _, e := range before {
		bMap[strings.ToUpper(strings.TrimSpace(e.Key))] = e.Value
	}
	aMap := map[string]string{}
	for _, e := range after {
		aMap[strings.ToUpper(strings.TrimSpace(e.Key))] = e.Value
	}
	for k := range dangerousEnvKeys {
		if bMap[k] != aMap[k] {
			return true
		}
	}
	return false
}

func maskEnvValue(key, val string) string {
	up := strings.ToUpper(key)
	for _, tok := range []string{"KEY", "TOKEN", "SECRET", "PASSWORD", "PASSWD", "AUTH"} {
		if strings.Contains(up, tok) {
			if val == "" {
				return ""
			}
			return "***"
		}
	}
	return val
}

func rawEnvString(vars []config.EnvVar) string {
	if len(vars) == 0 {
		return ""
	}
	parts := make([]string, 0, len(vars))
	for _, e := range vars {
		parts = append(parts, e.Key+"="+e.Value)
	}
	return strings.Join(parts, "; ")
}

func formatGamescopeSummary(g *config.GamescopeSettings) string {
	if g == nil || (!g.EnableUpscaling && !g.EnableLimiter && g.GameWidth == "" && g.UpscaleWidth == "" && g.FpsLimiter == "" && g.AdditionalOptions == "") {
		return "off"
	}
	var parts []string
	if g.GameWidth != "" && g.GameHeight != "" {
		res := g.GameWidth + "x" + g.GameHeight
		if g.UpscaleWidth != "" && g.UpscaleHeight != "" {
			res += " → " + g.UpscaleWidth + "x" + g.UpscaleHeight
		}
		if g.UpscaleMethod != "" {
			res += " (" + g.UpscaleMethod + ")"
		}
		parts = append(parts, res)
	} else if g.EnableUpscaling && g.UpscaleMethod != "" {
		parts = append(parts, "upscale="+g.UpscaleMethod)
	}
	if g.EnableLimiter && g.FpsLimiter != "" {
		parts = append(parts, g.FpsLimiter+"fps")
	}
	if g.WindowType != "" {
		parts = append(parts, g.WindowType)
	}
	if g.AdditionalOptions != "" {
		parts = append(parts, g.AdditionalOptions)
	}
	if len(parts) == 0 {
		return "on"
	}
	return strings.Join(parts, ", ")
}

func boolWord(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func envString(vars []config.EnvVar) string {
	if len(vars) == 0 {
		return "(none)"
	}
	parts := make([]string, 0, len(vars))
	for _, e := range vars {
		parts = append(parts, e.Key+"="+maskEnvValue(e.Key, e.Value))
	}
	return strings.Join(parts, "; ")
}

// ── 5. hikari_mods_plan ──

func (d *daemon) toolModsPlan(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Action      string   `json:"action"`
		Game        string   `json:"game"`
		Profile     string   `json:"profile"`
		Mods        []string `json:"mods"`
		Path        string   `json:"path"`
		Staging     string   `json:"staging"`
		Prefix      string   `json:"prefix"`
		Archive     string   `json:"archive"`
		URL         string   `json:"url"`
		ModID       int      `json:"mod_id"`
		FileID      int      `json:"file_id"`
		Name        string   `json:"name"`
		DeployAfter *bool    `json:"deploy_after"`
		ApplyNow    *bool    `json:"apply_now"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}
	d.refreshModsSettings()

	if p.Action == "setup" {
		payload, _ := json.Marshal(modsChangePayload{Action: "setup"})
		plan := &ask.Plan{
			Tool: "hikari_mods_plan",
			Says: "Install Python packages for Hikari mods backend",
			Yes:  "Set up mods",
			Changes: []ask.Change{{
				Kind:   "mods.action",
				Label:  "Mods backend setup",
				To:     "install Python packages",
				Params: payload,
			}},
		}
		return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
	}

	modGame, err := d.resolveModsGame(ctx, askCtx, p.Game)
	if err != nil {
		return ask.ToolAnswer{}, err
	}

	var changes []ask.Change
	var notes []string
	warn := false
	says := ""
	yes := "Apply mods"

	switch p.Action {
	case "configure":
		gamePath := expandHome(strings.TrimSpace(p.Path))
		prefix := expandHome(strings.TrimSpace(p.Prefix))
		if gamePath == "" {
			if lg, lErr := d.resolveAskGame(ctx, askCtx, p.Game); lErr == nil && lg.InstallPath != "" {
				gamePath = lg.InstallPath
				if prefix == "" {
					prefix = d.settingsFor(lg).WinePrefix
				}
			}
		}
		if gamePath == "" {
			return ask.ToolAnswer{}, fmt.Errorf("configure requires path (the game install folder)")
		}
		payload, _ := json.Marshal(modsChangePayload{
			Action: "configure", Game: modGame, Path: gamePath, Staging: expandHome(p.Staging), Prefix: prefix,
		})
		says = fmt.Sprintf("Configure mods for %s", modGame)
		yes = "Configure"
		changes = append(changes, ask.Change{
			Kind:   "mods.action",
			Label:  "Configure " + modGame,
			To:     ask.PlaceName(gamePath),
			Params: payload,
		})

	case "deploy":
		payload, _ := json.Marshal(modsChangePayload{Action: "deploy", Game: modGame, Profile: p.Profile})
		undoPayload, _ := json.Marshal(modsChangePayload{Action: "restore", Game: modGame})
		says = fmt.Sprintf("Deploy mods for %s", modGame)
		yes = "Deploy mods"
		changes = append(changes, ask.Change{
			Kind:   "mods.action",
			Label:  "Deploy " + modGame,
			To:     "write enabled mods to game folder",
			Params: payload,
			Undo:   undoPayload,
		})

	case "restore":
		payload, _ := json.Marshal(modsChangePayload{Action: "restore", Game: modGame})
		undoPayload, _ := json.Marshal(modsChangePayload{Action: "deploy", Game: modGame, Profile: p.Profile})
		says = fmt.Sprintf("Restore %s game folder", modGame)
		yes = "Restore"
		notes = append(notes, "Removes deployed files from the game folder without deleting staged mods")
		changes = append(changes, ask.Change{
			Kind:   "mods.action",
			Label:  "Restore " + modGame,
			To:     "remove deployed files",
			Params: payload,
			Undo:   undoPayload,
		})

	case "repair":
		findings, hErr := d.mods.Health(ctx, modGame, p.Profile, false)
		if hErr != nil {
			return ask.ToolAnswer{}, hErr
		}
		if !mods.Fixable(findings) {
			return ask.ToolAnswer{}, ask.PlainWhy("Nothing in mod health is fixable by a redeploy.")
		}
		payload, _ := json.Marshal(modsChangePayload{Action: "repair", Game: modGame, Profile: p.Profile})
		says = fmt.Sprintf("Repair deployed mods for %s", modGame)
		yes = "Repair mods"
		for _, f := range findings {
			if f.Fixable {
				notes = append(notes, f.Detail)
			}
		}
		changes = append(changes, ask.Change{
			Kind:   "mods.action",
			Label:  "Redeploy and verify " + modGame,
			To:     "repair missing loader files",
			Params: payload,
		})

	case "enable", "disable", "toggle":
		if len(p.Mods) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("%s requires mods (list of mod names)", p.Action)
		}
		installed, iErr := d.mods.Installed(ctx, modGame, p.Profile)
		if iErr != nil {
			return ask.ToolAnswer{}, iErr
		}
		byName := map[string]mods.InstalledMod{}
		for _, m := range installed.Mods {
			byName[strings.ToLower(m.Name)] = m
		}
		seenMods := map[string]bool{}
		var toggleNames []string
		type toggleRow struct {
			name, from, to string
		}
		var rows []toggleRow
		for _, want := range p.Mods {
			low := strings.ToLower(strings.TrimSpace(want))
			if low == "" || seenMods[low] {
				continue
			}
			seenMods[low] = true
			m, ok := byName[low]
			if !ok {
				return ask.ToolAnswer{}, fmt.Errorf("mod %q is not installed in %s", want, modGame)
			}
			if p.Action == "enable" && m.Enabled {
				continue
			}
			if p.Action == "disable" && !m.Enabled {
				continue
			}
			targetEnabled := !m.Enabled
			toggleNames = append(toggleNames, m.Name)
			rows = append(rows, toggleRow{name: m.Name, from: boolEnabled(m.Enabled), to: boolEnabled(targetEnabled)})
		}
		if len(toggleNames) == 0 {
			return ask.ToolAnswer{}, ask.PlainWhy("Those mods are already in that state.")
		}
		deployAfter := true
		if p.DeployAfter != nil {
			deployAfter = *p.DeployAfter
		}
		doDeploy := deployAfter && d.isModsGameDeployed(ctx, modGame)
		// Execute all toggles + optional redeploy as a single atomic step so
		// Undo toggles every mod back FIRST and redeploys AFTER.
		batchPayload, _ := json.Marshal(modsChangePayload{
			Action: "toggle_batch", Game: modGame, Profile: p.Profile,
			Names: toggleNames, DeployAfter: doDeploy,
		})
		for i, r := range rows {
			ch := ask.Change{
				Kind:  "display.only",
				Label: r.name,
				From:  r.from,
				To:    r.to,
			}
			if i == 0 {
				ch.Kind = "mods.action"
				ch.Params = batchPayload
				ch.Undo = batchPayload
			}
			changes = append(changes, ch)
		}
		if doDeploy {
			changes = append(changes, ask.Change{
				Kind:  "display.only",
				Label: "Redeploy " + modGame,
				To:    "apply mod toggle changes",
			})
		}
		says = fmt.Sprintf("Update %d mod(s) for %s", len(toggleNames), modGame)
		yes = "Apply mods"

	case "install":
		if p.Archive == "" && p.URL == "" && (p.ModID <= 0 || p.FileID <= 0) {
			return ask.ToolAnswer{}, fmt.Errorf("install requires archive, url (nxm://), or mod_id + file_id")
		}
		srcLabel := ask.PlaceName(p.Archive)
		if srcLabel == "" {
			srcLabel = p.URL
		}
		if srcLabel == "" {
			srcLabel = fmt.Sprintf("Nexus mod %d file %d", p.ModID, p.FileID)
		}
		payload, _ := json.Marshal(modsChangePayload{
			Action: "install", Game: modGame, Profile: p.Profile,
			Archive: expandHome(p.Archive), URL: p.URL, ModID: p.ModID, FileID: p.FileID, Name: p.Name,
		})
		says = fmt.Sprintf("Install mod for %s", modGame)
		yes = "Install mod"
		changes = append(changes, ask.Change{
			Kind:   "mods.action",
			Label:  srcLabel,
			To:     "install into " + modGame,
			Params: payload,
		})

	case "update":
		if len(p.Mods) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("update requires mods (list of mod names)")
		}
		for _, m := range p.Mods {
			payload, _ := json.Marshal(modsChangePayload{Action: "update", Game: modGame, Profile: p.Profile, Name: m})
			changes = append(changes, ask.Change{
				Kind:   "mods.action",
				Label:  m,
				To:     "update to latest Nexus file",
				Params: payload,
			})
		}
		says = fmt.Sprintf("Update %d mod(s) for %s", len(p.Mods), modGame)
		yes = "Update mods"

	case "remove":
		if len(p.Mods) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("remove requires mods (list of mod names)")
		}
		warn = true
		notes = append(notes, "Removing a mod deletes its staging folder and cannot be undone automatically")
		for _, m := range p.Mods {
			payload, _ := json.Marshal(modsChangePayload{Action: "remove", Game: modGame, Profile: p.Profile, Name: m})
			changes = append(changes, ask.Change{
				Kind:   "mods.action",
				Label:  m,
				From:   "installed",
				To:     "remove",
				Params: payload,
			})
		}
		says = fmt.Sprintf("Remove %d mod(s) from %s", len(p.Mods), modGame)
		yes = "Remove mods"

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown mods plan action %q", p.Action)
	}

	plan := &ask.Plan{
		Tool:    "hikari_mods_plan",
		Says:    says,
		Yes:     yes,
		Notes:   notes,
		Warn:    warn,
		Changes: changes,
	}
	return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
}

func boolEnabled(v bool) string {
	if v {
		return "enabled"
	}
	return "disabled"
}

func (d *daemon) isModsGameDeployed(ctx context.Context, modGame string) bool {
	games, err := d.mods.Games(ctx)
	if err != nil {
		return false
	}
	for _, g := range games {
		if g.ID == modGame || g.Name == modGame {
			return g.DeployActive
		}
	}
	return false
}

// ── 6. hikari_prefix_plan ──

func (d *daemon) toolPrefixPlan(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Action     string            `json:"action"`
		Game       string            `json:"game"`
		Prefix     string            `json:"prefix"`
		Overrides  map[string]string `json:"overrides"`
		Font       string            `json:"font"`
		Locale     string            `json:"locale"`
		WinVersion string            `json:"win_version"`
		Resolution string            `json:"resolution"`
		RegSection string            `json:"reg_section"`
		RegValues  map[string]string `json:"reg_values"`
		Tools      []string          `json:"tools"`
		Verbs      []string          `json:"verbs"`
		Tag        string            `json:"tag"`
		WineName   string            `json:"wine_name"`
		ApplyNow   *bool             `json:"apply_now"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}

	// Wine build install / remove don't need a prefix target.
	if p.Action == "wine_install" {
		if p.Tag == "" {
			return ask.ToolAnswer{}, fmt.Errorf("wine_install requires tag")
		}
		payload, _ := json.Marshal(wineBuildPayload{Action: "install", Tag: p.Tag})
		plan := &ask.Plan{
			Tool:  "hikari_prefix_plan",
			Says:  fmt.Sprintf("Download Wine/Proton %s", p.Tag),
			Yes:   "Download",
			Warn:  true,
			Notes: []string{"Downloads a Wine/Proton archive from GitHub Releases"},
			Changes: []ask.Change{{
				Kind:   "wine.build",
				Label:  p.Tag,
				To:     "download and install",
				Params: payload,
			}},
		}
		return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
	}
	if p.Action == "wine_remove" {
		if p.WineName == "" {
			return ask.ToolAnswer{}, fmt.Errorf("wine_remove requires wine_name")
		}
		payload, _ := json.Marshal(wineBuildPayload{Action: "remove", Name: p.WineName})
		plan := &ask.Plan{
			Tool:  "hikari_prefix_plan",
			Says:  fmt.Sprintf("Remove Wine/Proton %s", p.WineName),
			Yes:   "Remove",
			Warn:  true,
			Notes: []string{"Deletes the Hikari-installed Wine/Proton build from disk"},
			Changes: []ask.Change{{
				Kind:   "wine.build",
				Label:  p.WineName,
				From:   "installed",
				To:     "remove",
				Params: payload,
			}},
		}
		return d.commitPlan(askCtx, plan)
	}

	// Per-game isolated locale (compiled in user space under $XDG_DATA_HOME/hikari/locales
	// via localedef + LOCPATH — never needs sudo, never changes system or desktop language).
	if p.Action == "locale" {
		want := strings.TrimSpace(p.Locale)
		if want == "" {
			want = "ja_JP.UTF-8"
		}
		_, _, canonical, err := launch.ValidateGameLocale(want)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		g, gErr := d.resolveAskGame(ctx, askCtx, p.Game)
		if gErr != nil {
			return ask.ToolAnswer{}, gErr
		}
		payload, _ := json.Marshal(prefixChangePayload{
			Action: "locale",
			Target: prefixTargetParams{Store: g.Store, ID: g.ID},
			Locale: canonical,
		})
		plan := &ask.Plan{
			Tool:  "hikari_prefix_plan",
			Says:  fmt.Sprintf("Enable isolated %s locale for %s", canonical, g.Title),
			Yes:   "Set game locale",
			Notes: []string{"Compiles and applies the locale ONLY for this game via LOCPATH; your system and desktop language never change."},
			Changes: []ask.Change{{
				Kind:   "prefix.action",
				Label:  "Game-only locale",
				To:     canonical + " (isolated LOCPATH)",
				Params: payload,
			}},
		}
		return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
	}

	// Resolve prefix target (either explicit prefix or game's prefix).
	var target prefixTargetParams
	targetName := ""
	if p.Prefix != "" {
		target.Prefix = expandHome(p.Prefix)
		targetName = ask.PlaceName(target.Prefix)
	} else {
		g, err := d.resolveAskGame(ctx, askCtx, p.Game)
		if err != nil {
			return ask.ToolAnswer{}, err
		}
		if strings.EqualFold(g.Platform, "Linux") {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is a native Linux game and has no Wine prefix.", g.Title))
		}
		target.Store = g.Store
		target.ID = g.ID
		targetName = g.Title
	}
	prefixPath, _, wineType, _, err := d.resolvePrefixTarget(ctx, target)
	if err != nil {
		return ask.ToolAnswer{}, err
	}

	var changes []ask.Change
	var notes []string
	warn := false
	says := ""
	yes := "Apply"

	switch p.Action {
	case "init":
		payload, _ := json.Marshal(prefixChangePayload{Action: "init", Target: target})
		says = fmt.Sprintf("Initialize Wine prefix for %s", targetName)
		yes = "Init prefix"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			To:     "initialize prefix",
			Params: payload,
		})

	case "repair":
		payload, _ := json.Marshal(prefixChangePayload{Action: "repair", Target: target})
		says = fmt.Sprintf("Repair Wine prefix for %s", targetName)
		yes = "Repair prefix"
		notes = append(notes, "Re-runs prefix initialization, applies enabled DXVK/VKD3D/NVAPI tools, and syncs mod DLL overrides")
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			To:     "repair prefix and extras",
			Params: payload,
		})

	case "reset":
		payload, _ := json.Marshal(prefixChangePayload{Action: "reset", Target: target})
		says = fmt.Sprintf("Reset Wine prefix for %s", targetName)
		yes = "Reset prefix"
		warn = true
		notes = append(notes, "Moves the existing prefix to a backup folder and creates a fresh one; Undo restores the backup")
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			From:   "existing prefix (backed up)",
			To:     "fresh prefix",
			Params: payload,
		})

	case "stop":
		payload, _ := json.Marshal(prefixChangePayload{Action: "stop", Target: target})
		says = fmt.Sprintf("Stop Wine processes for %s", targetName)
		yes = "Stop prefix"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			To:     "stop wineserver",
			Params: payload,
		})

	case "dll_overrides":
		if len(p.Overrides) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("dll_overrides requires overrides map")
		}
		root := launch.PrefixRoot(prefixPath, wineType)
		existing, _ := launch.ReadPrefixDLLOverrides(root)
		keys := make([]string, 0, len(p.Overrides))
		for k := range p.Overrides {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		payload, _ := json.Marshal(prefixChangePayload{Action: "dll_overrides", Target: target, Overrides: p.Overrides})
		for i, k := range keys {
			low := strings.ToLower(strings.TrimSuffix(k, ".dll"))
			from := existing[low]
			if from == "" {
				from = "(unset)"
			}
			to := p.Overrides[k]
			if to == "" {
				to = "(remove)"
			}
			ch := ask.Change{
				Kind:  "prefix.action",
				Label: low + ".dll override",
				From:  from,
				To:    to,
			}
			if i == 0 {
				ch.Params = payload
			} else {
				ch.Kind = "display.only"
			}
			changes = append(changes, ch)
		}
		says = fmt.Sprintf("Update DLL overrides for %s", targetName)
		yes = "Update overrides"

	case "font_substitutes":
		fontFam := strings.TrimSpace(p.Font)
		if fontFam == "" {
			fontFam = launch.DetectSystemCJKFont(ctx)
		}
		if fontFam == "" {
			return ask.ToolAnswer{}, ask.PlainWhy("No Japanese/CJK font was found on this system; pass an explicit font family or install noto-fonts-cjk / ipa-gothic.")
		}
		payload, _ := json.Marshal(prefixChangePayload{Action: "font_substitutes", Target: target, Font: fontFam})
		says = fmt.Sprintf("Map Japanese fonts to %s for %s", fontFam, targetName)
		yes = "Map fonts"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  "Japanese font substitutes",
			To:     fontFam + " (MS Gothic, MS Mincho, Meiryo, Yu Gothic)",
			Params: payload,
		})

	case "win_version":
		ver := strings.ToLower(strings.TrimSpace(p.WinVersion))
		if ver == "" {
			return ask.ToolAnswer{}, fmt.Errorf("win_version requires win_version (win11, win10, win81, win7, winxp)")
		}
		root := launch.PrefixRoot(prefixPath, wineType)
		curSec, _ := launch.ReadPrefixRegSection(root, `Software\\Wine`)
		fromVer := curSec["version"]
		if fromVer == "" {
			fromVer = "(default)"
		}
		if strings.EqualFold(fromVer, ver) {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is already set to %s.", targetName, ver))
		}
		payload, _ := json.Marshal(prefixChangePayload{Action: "win_version", Target: target, WinVersion: ver})
		says = fmt.Sprintf("Set Windows version to %s for %s", ver, targetName)
		yes = "Set version"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  "Windows version",
			From:   fromVer,
			To:     ver,
			Params: payload,
		})

	case "virtual_desktop":
		res := strings.TrimSpace(p.Resolution)
		if res == "" {
			return ask.ToolAnswer{}, fmt.Errorf("virtual_desktop requires resolution (e.g. '1280x720' or 'off')")
		}
		root := launch.PrefixRoot(prefixPath, wineType)
		curInfo := launch.InspectPrefix(prefixPath, "", wineType)
		fromDesk := curInfo.VirtualDesktop
		if fromDesk == "" {
			fromDesk = "off"
		}
		_ = root
		payload, _ := json.Marshal(prefixChangePayload{Action: "virtual_desktop", Target: target, Resolution: res})
		says = fmt.Sprintf("Set Wine virtual desktop (%s) for %s", res, targetName)
		yes = "Update desktop"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  "Virtual desktop",
			From:   fromDesk,
			To:     res,
			Params: payload,
		})

	case "registry":
		if strings.TrimSpace(p.RegSection) == "" || len(p.RegValues) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("registry requires reg_section and reg_values")
		}
		payload, _ := json.Marshal(prefixChangePayload{
			Action: "registry", Target: target, RegSection: p.RegSection, RegValues: p.RegValues,
		})
		keys := make([]string, 0, len(p.RegValues))
		for k := range p.RegValues {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for i, k := range keys {
			to := p.RegValues[k]
			if to == "" {
				to = "(remove)"
			}
			ch := ask.Change{
				Kind:  "display.only",
				Label: k,
				To:    to,
			}
			if i == 0 {
				ch.Kind = "prefix.action"
				ch.Params = payload
			}
			changes = append(changes, ch)
		}
		says = fmt.Sprintf("Update Wine registry (%s) for %s", p.RegSection, targetName)
		yes = "Update registry"

	case "install_extras":
		if len(p.Tools) == 0 {
			return ask.ToolAnswer{}, fmt.Errorf("install_extras requires tools (dxvk, vkd3d, nvapi)")
		}
		for _, t := range p.Tools {
			switch strings.ToLower(t) {
			case string(dxvk.DXVK), string(dxvk.VKD3D), string(dxvk.NVAPI), "nvapi":
			default:
				return ask.ToolAnswer{}, fmt.Errorf("unknown prefix tool %q (use dxvk, vkd3d, or nvapi)", t)
			}
		}
		payload, _ := json.Marshal(prefixChangePayload{Action: "install_extras", Target: target, Tools: p.Tools})
		says = fmt.Sprintf("Install %s into %s", strings.Join(p.Tools, ", "), targetName)
		yes = "Install tools"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			To:     "install " + strings.Join(p.Tools, ", "),
			Params: payload,
		})

	case "winetricks":
		if err := launch.ValidateWinetricksVerbs(p.Verbs); err != nil {
			return ask.ToolAnswer{}, err
		}
		payload, _ := json.Marshal(prefixChangePayload{Action: "winetricks", Target: target, Verbs: p.Verbs})
		says = fmt.Sprintf("Run winetricks for %s", targetName)
		yes = "Run winetricks"
		changes = append(changes, ask.Change{
			Kind:   "prefix.action",
			Label:  ask.PlaceName(prefixPath),
			To:     "winetricks " + strings.Join(p.Verbs, " "),
			Params: payload,
		})

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown prefix action %q", p.Action)
	}

	plan := &ask.Plan{
		Tool:    "hikari_prefix_plan",
		Says:    says,
		Yes:     yes,
		Notes:   notes,
		Warn:    warn,
		Changes: changes,
	}
	return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
}

// ── 7. hikari_game_action ──

func (d *daemon) toolGameAction(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Action          string   `json:"action"`
		Game            string   `json:"game"`
		Args            []string `json:"args"`
		Path            string   `json:"path"`
		Title           string   `json:"title"`
		Platform        string   `json:"platform"`
		Direction       string   `json:"direction"`
		Favorite        *bool    `json:"favorite"`
		KeepFiles       bool     `json:"keep_files"`
		ApplyNow        *bool    `json:"apply_now"`
		VerifySeconds   int      `json:"verify_seconds"`
		StopAfterVerify bool     `json:"stop_after_verify"`
		Diagnostic      bool     `json:"diagnostic"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}

	if p.Action == "add_local" {
		exe := expandHome(strings.TrimSpace(p.Path))
		if p.Title == "" || exe == "" {
			return ask.ToolAnswer{}, fmt.Errorf("add_local requires title and path (executable)")
		}
		plat := p.Platform
		if plat == "" {
			plat = "Windows"
		}
		payload, _ := json.Marshal(gameActionPayload{Action: "add_local", Title: p.Title, Path: exe, Platform: plat})
		plan := &ask.Plan{
			Tool: "hikari_game_action",
			Says: fmt.Sprintf("Add local game %s", p.Title),
			Yes:  "Add game",
			Changes: []ask.Change{{
				Kind:   "game.action",
				Label:  p.Title,
				To:     ask.PlaceName(exe) + " (" + plat + ")",
				Params: payload,
			}},
		}
		return d.commitPlan(askCtx, plan)
	}

	g, err := d.resolveAskGame(ctx, askCtx, p.Game)
	if err != nil {
		return ask.ToolAnswer{}, err
	}

	var changes []ask.Change
	var notes []string
	warn := false
	says := ""
	yes := "Apply"

	switch p.Action {
	case "launch":
		if !g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not installed.", g.Title))
		}
		payload, _ := json.Marshal(gameActionPayload{Action: "launch", Store: g.Store, ID: g.ID, Args: p.Args, Diagnostic: p.Diagnostic})
		undoPayload, _ := json.Marshal(gameActionPayload{Action: "stop", Store: g.Store, ID: g.ID})
		says = fmt.Sprintf("Launch %s", g.Title)
		toLabel := "launch"
		if p.Diagnostic {
			says = fmt.Sprintf("Diagnostic launch for %s", g.Title)
			toLabel = "launch (one-shot error/warn logs)"
		}
		yes = "Launch"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     toLabel,
			Params: payload,
			Undo:   undoPayload,
		})

	case "stop":
		payload, _ := json.Marshal(gameActionPayload{Action: "stop", Store: g.Store, ID: g.ID})
		says = fmt.Sprintf("Stop %s", g.Title)
		yes = "Stop game"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     "stop process and prefix",
			Params: payload,
		})

	case "favorite":
		cur := false
		if e := d.state.Entry(g.Store, g.ID); e != nil {
			cur = e.Favorite
		}
		want := !cur
		if p.Favorite != nil {
			want = *p.Favorite
		}
		if cur == want {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is already in that favorite state.", g.Title))
		}
		payload, _ := json.Marshal(gameActionPayload{Action: "favorite", Store: g.Store, ID: g.ID, Favorite: &want})
		undoPayload, _ := json.Marshal(gameActionPayload{Action: "favorite", Store: g.Store, ID: g.ID, Favorite: &cur})
		says = fmt.Sprintf("Favorite %s", g.Title)
		yes = "Favorite"
		if !want {
			says = fmt.Sprintf("Unfavorite %s", g.Title)
			yes = "Unfavorite"
		}
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			From:   boolWord(cur),
			To:     boolWord(want),
			Params: payload,
			Undo:   undoPayload,
		})

	case "install":
		if g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is already installed.", g.Title))
		}
		warn = true
		notes = append(notes, "Downloads and installs the game to disk")
		dest := expandHome(strings.TrimSpace(p.Path))
		if dest == "" {
			dest = filepath.Join(d.paths.Home, "Games", "Hikari", launch.PrefixSlug(g))
		}
		payload, _ := json.Marshal(gameActionPayload{Action: "install", Store: g.Store, ID: g.ID, Path: dest, Platform: p.Platform})
		says = fmt.Sprintf("Install %s", g.Title)
		yes = "Install"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     ask.PlaceName(dest),
			Params: payload,
		})

	case "update":
		if !g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not installed.", g.Title))
		}
		warn = true
		notes = append(notes, "Updating a game can take a while and may require updating mods")
		payload, _ := json.Marshal(gameActionPayload{Action: "update", Store: g.Store, ID: g.ID})
		says = fmt.Sprintf("Update %s", g.Title)
		yes = "Update game"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     "download and apply store update",
			Params: payload,
		})

	case "repair":
		if !g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not installed.", g.Title))
		}
		warn = true
		notes = append(notes, "Verifies and overwrites modified game files via the store engine")
		payload, _ := json.Marshal(gameActionPayload{Action: "repair", Store: g.Store, ID: g.ID})
		says = fmt.Sprintf("Verify and repair %s", g.Title)
		yes = "Repair game"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     "verify files via store engine",
			Params: payload,
		})

	case "saves_sync":
		dir := p.Direction
		if dir == "" {
			dir = "download"
		}
		warn = true
		notes = append(notes, "Syncing cloud saves can overwrite local or remote save data")
		payload, _ := json.Marshal(gameActionPayload{Action: "saves_sync", Store: g.Store, ID: g.ID, Direction: dir})
		says = fmt.Sprintf("Sync saves (%s) for %s", dir, g.Title)
		yes = "Sync saves"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			To:     "sync saves (" + dir + ")",
			Params: payload,
		})

	case "uninstall":
		if !g.Installed {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not installed.", g.Title))
		}
		warn = true
		notes = append(notes, "Uninstalls the game from disk and cannot be undone automatically")
		payload, _ := json.Marshal(gameActionPayload{Action: "uninstall", Store: g.Store, ID: g.ID, KeepFiles: p.KeepFiles})
		says = fmt.Sprintf("Uninstall %s", g.Title)
		yes = "Uninstall"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			From:   "installed",
			To:     "uninstall",
			Params: payload,
		})

	case "remove_local":
		if g.Store != library.StoreLocal {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("%s is not a local game.", g.Title))
		}
		warn = true
		payload, _ := json.Marshal(gameActionPayload{Action: "remove_local", Store: g.Store, ID: g.ID})
		says = fmt.Sprintf("Remove local game %s", g.Title)
		yes = "Remove"
		changes = append(changes, ask.Change{
			Kind:   "game.action",
			Label:  g.Title,
			From:   "in library",
			To:     "remove from library",
			Params: payload,
		})

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown game action %q", p.Action)
	}

	plan := &ask.Plan{
		Tool:    "hikari_game_action",
		Says:    says,
		Yes:     yes,
		Notes:   notes,
		Warn:    warn,
		Changes: changes,
	}
	applyNow := shouldApplyNow(askCtx, p.ApplyNow)
	launchedAt := time.Now()
	ans, err := d.commitPlanWithApply(ctx, askCtx, plan, applyNow)
	if err != nil {
		return ans, err
	}
	if p.Action == "launch" && applyNow && askCtx.Data.Agent && ans.Plan != nil && ans.Plan.State == ask.StateDone {
		verify := d.launchAndVerifyGame(ctx, g, launchedAt, p.VerifySeconds, p.StopAfterVerify)
		ans.Text = ans.Text + "\n" + verify
	}
	return ans, nil
}

// ── 8. hikari_app_action ──

func (d *daemon) toolAppAction(ctx context.Context, askCtx ask.AskContext, raw json.RawMessage) (ask.ToolAnswer, error) {
	var p struct {
		Action   string `json:"action"`
		Store    string `json:"store"`
		Source   string `json:"source"`
		Enabled  *bool  `json:"enabled"`
		Name     string `json:"name"`
		Page     string `json:"page"`
		ApplyNow *bool  `json:"apply_now"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return ask.ToolAnswer{}, fmt.Errorf("invalid arguments: %w", err)
	}

	if p.Action == "navigate" {
		target := strings.TrimSpace(p.Page)
		if target == "" {
			return ask.ToolAnswer{}, fmt.Errorf("navigate requires page")
		}
		head, rest, _ := strings.Cut(target, "/")
		validPages := []string{"now", "library", "store", "mods", "downloads", "accounts", "settings", "about", "hubcap", "game", "add-game"}
		if !slices.Contains(validPages, head) {
			return ask.ToolAnswer{}, fmt.Errorf("unknown Hikari page %q (valid: %s)", head, strings.Join(validPages, ", "))
		}
		if head == "game" && !strings.Contains(rest, "/") {
			if g, err := d.resolveAskGame(ctx, askCtx, rest); err == nil {
				target = fmt.Sprintf("game/%s/%s", g.Store, g.ID)
			} else {
				return ask.ToolAnswer{}, fmt.Errorf("game route requires game/<store>/<id> or a known game title")
			}
		}
		return ask.ToolAnswer{
			Text: fmt.Sprintf("Open %s in Hikari.", target),
			Show: &ask.Show{
				Title: "Open page",
				Items: []ask.ShowItem{{Label: target, Detail: "Hikari page", Target: target}},
			},
		}, nil
	}

	var changes []ask.Change
	var notes []string
	warn := false
	says := ""
	yes := "Apply"

	switch p.Action {
	case "refresh":
		payload, _ := json.Marshal(appActionPayload{Action: "refresh", Store: p.Store})
		label := "all stores"
		if p.Store != "" {
			label = p.Store
		}
		says = fmt.Sprintf("Refresh %s library", label)
		yes = "Refresh"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  "Library refresh",
			To:     label,
			Params: payload,
		})

	case "scan_set":
		validSources := []string{"steam", "heroic", "legendary", "twintail", "lutris", "bottles", "hubcap"}
		if !slices.Contains(validSources, p.Source) {
			return ask.ToolAnswer{}, fmt.Errorf("unknown scan source %q (valid: %s)", p.Source, strings.Join(validSources, ", "))
		}
		if p.Enabled == nil {
			return ask.ToolAnswer{}, fmt.Errorf("scan_set requires enabled (true or false)")
		}
		cur := d.sourceEnabled(p.Source)
		if cur == *p.Enabled {
			return ask.ToolAnswer{}, ask.PlainWhy(fmt.Sprintf("Game source %s is already %s.", p.Source, boolWord(cur)))
		}
		payload, _ := json.Marshal(appActionPayload{Action: "scan_set", Source: p.Source, Enabled: *p.Enabled})
		undoPayload, _ := json.Marshal(appActionPayload{Action: "scan_set", Source: p.Source, Enabled: cur})
		says = fmt.Sprintf("Turn %s %s", p.Source, boolWord(*p.Enabled))
		yes = "Update source"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  "Game source " + p.Source,
			From:   boolWord(cur),
			To:     boolWord(*p.Enabled),
			Params: payload,
			Undo:   undoPayload,
		})

	case "source_add":
		if strings.TrimSpace(p.Source) == "" {
			return ask.ToolAnswer{}, fmt.Errorf("source_add requires source (catalog URL)")
		}
		warn = true
		notes = append(notes, "Adds a third-party download catalog URL")
		payload, _ := json.Marshal(appActionPayload{Action: "source_add", Source: p.Source, Name: p.Name})
		undoPayload, _ := json.Marshal(appActionPayload{Action: "source_remove", Source: p.Source})
		says = "Add download source"
		yes = "Add source"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  p.Source,
			To:     "add source",
			Params: payload,
			Undo:   undoPayload,
		})

	case "source_remove":
		if strings.TrimSpace(p.Source) == "" {
			return ask.ToolAnswer{}, fmt.Errorf("source_remove requires source (catalog URL)")
		}
		warn = true
		var oldName string
		if existing, ok := d.srcs.Get(p.Source); ok {
			oldName = existing.Name
		}
		payload, _ := json.Marshal(appActionPayload{Action: "source_remove", Source: p.Source})
		undoPayload, _ := json.Marshal(appActionPayload{Action: "source_add", Source: p.Source, Name: oldName})
		says = "Remove download source"
		yes = "Remove source"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  p.Source,
			From:   "added",
			To:     "remove",
			Params: payload,
			Undo:   undoPayload,
		})

	case "source_refresh":
		payload, _ := json.Marshal(appActionPayload{Action: "source_refresh", Source: p.Source})
		says = "Refresh download sources"
		yes = "Refresh"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  "Download sources",
			To:     "refresh catalogs",
			Params: payload,
		})

	case "hubcap_sync":
		payload, _ := json.Marshal(appActionPayload{Action: "hubcap_sync"})
		says = "Sync hubcapDB manifests"
		yes = "Sync hubcap"
		changes = append(changes, ask.Change{
			Kind:   "app.action",
			Label:  "hubcapDB",
			To:     "sync manifests",
			Params: payload,
		})

	default:
		return ask.ToolAnswer{}, fmt.Errorf("unknown app action %q", p.Action)
	}

	plan := &ask.Plan{
		Tool:    "hikari_app_action",
		Says:    says,
		Yes:     yes,
		Notes:   notes,
		Warn:    warn,
		Changes: changes,
	}
	return d.commitPlanWithApply(ctx, askCtx, plan, shouldApplyNow(askCtx, p.ApplyNow))
}

func joinOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

func dedupeConsecutiveLines(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	var out []string
	last := ""
	repeats := 0
	flush := func() {
		if repeats > 0 && len(out) > 0 {
			out[len(out)-1] = fmt.Sprintf("%s (x%d)", last, repeats+1)
			repeats = 0
		}
	}
	for _, raw := range lines {
		ln := strings.TrimSpace(raw)
		if ln == "" {
			continue
		}
		if ln == last && len(out) > 0 {
			repeats++
			continue
		}
		flush()
		out = append(out, ln)
		last = ln
	}
	flush()
	return out
}

func findNotableLogLines(lines []string, limit int) []string {
	markers := []string{
		"err:", "error:", "fatal", "assertion", "exception", "unhandled",
		"segfault", "sigsegv", "sigabrt", "vk_error", "vkcreate", "hresult",
		"c0000135", "c0000005", "status_dll_not_found", "badrrcrtc", "noexec",
		"out of memory", "max_map_count", "d3d11: failed", "vkd3d", "dxvk",
		"gstreamer", "wmvcore", "mfplat", "quartz", "esync",
		"could not", "failed to", "cannot find", "not found", "missing",
		"abort(", "wine: ", "backtrace", "crash",
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range lines {
		ln := strings.TrimSpace(raw)
		if ln == "" {
			continue
		}
		low := strings.ToLower(ln)
		// Skip benign noisy probes.
		if strings.Contains(low, "openxr: unable to get required") ||
			strings.Contains(low, "process set as dpi aware") {
			continue
		}
		hit := false
		for _, m := range markers {
			if strings.Contains(low, m) {
				hit = true
				break
			}
		}
		if !hit || seen[ln] {
			continue
		}
		seen[ln] = true
		out = append(out, ask.Fit(ln, 220))
		if len(out) >= limit {
			break
		}
	}
	return out
}
