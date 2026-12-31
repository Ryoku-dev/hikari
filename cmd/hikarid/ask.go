package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/ask"
	"hikari/internal/launch"
	"hikari/internal/library"
)

// Variables overridden in tests.
var (
	askBubbleWait = 10 * time.Second
)

// AskOpenResult mirrors Ryofiles' AskResult for opening Oni Helper.
type AskOpenResult struct {
	Status string `json:"status"` // open, off, missing, unsupported, failed
	Said   string `json:"said,omitempty"`
}

func (d *daemon) registerAsk(srv *api.Server) {
	d.askServer = srv
	d.registerAskChat(srv)

	srv.Register("ask.context.set", func(c context.Context, params json.RawMessage) (any, error) {
		var ctx ask.AskContext
		if err := json.Unmarshal(params, &ctx); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "invalid ask context: %s", err)
		}
		if ctx.Where == "" {
			ctx.Where = "Hikari"
		}
		ctx.Where = ask.Fit(ctx.Where, 80)
		ctx.About = ask.Fit(ctx.About, 80)
		d.askCtxMu.Lock()
		d.askCtx = ctx
		d.askCtxMu.Unlock()
		return map[string]any{"ok": true}, nil
	})

	srv.Register("ask.context.get", func(c context.Context, params json.RawMessage) (any, error) {
		return d.currentAskContext(), nil
	})

	srv.Register("ask.open", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Context  *ask.AskContext `json:"context"`
			Question string          `json:"question"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &p)
		}
		ctx := d.currentAskContext()
		if p.Context != nil {
			ctx = *p.Context
			d.askCtxMu.Lock()
			d.askCtx = ctx
			d.askCtxMu.Unlock()
		}
		if p.Question != "" {
			q := []rune(p.Question)
			if len(q) > 4000 {
				q = q[:4000]
			}
			ctx.Question = string(q)
		}
		return d.openOniHelper(c, ctx), nil
	})

	srv.Register("ask.instructions", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Context *ask.AskContext `json:"context"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &p)
		}
		ctx := d.mergeAskContext(p.Context)
		return map[string]any{"instructions": d.buildAskInstructions(c, ctx)}, nil
	})

	srv.Register("ask.tool", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Name    string          `json:"name"`
			Args    json.RawMessage `json:"arguments"`
			Context *ask.AskContext `json:"context"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {name, arguments?, context?}")
		}
		ctx := d.mergeAskContext(p.Context)
		actID := nextAskID("act")
		title := describeAskTool(p.Name, p.Args)
		turnID, chatID := d.resolveAskTurnID(ctx)
		d.recordAskTurnActivityStart(turnID, actID, p.Name, title)
		evStart := map[string]any{
			"id": actID, "turn": turnID, "phase": "start", "tool": p.Name, "title": title,
		}
		if chatID != "" {
			evStart["chat_id"] = chatID
		}
		srv.Publish("ask.activity", evStart)
		ans, err := d.runAskTool(c, ctx, p.Name, p.Args)
		if err != nil {
			clean := ask.Nameless(err).Error()
			detail := ask.Fit(clean, 240)
			d.recordAskTurnActivityDone(turnID, actID, p.Name, false, detail)
			evDone := map[string]any{
				"id": actID, "turn": turnID, "phase": "done", "tool": p.Name, "title": title,
				"ok": false, "detail": detail,
			}
			if chatID != "" {
				evDone["chat_id"] = chatID
			}
			srv.Publish("ask.activity", evDone)
			var plain ask.PlainWhy
			if errors.As(err, &plain) {
				return map[string]any{"error": err.Error(), "plain": true}, nil
			}
			return nil, api.Errorf(api.CodeInvalidParams, "%s", clean)
		}
		detail := ""
		if ans.Plan != nil {
			detail = ans.Plan.Title
		} else if first, _, _ := strings.Cut(strings.TrimSpace(ans.Text), "\n"); first != "" {
			detail = ask.Fit(ask.SanitizeText(first), 240)
		}
		d.recordAskTurnActivityDone(turnID, actID, p.Name, true, detail)
		evDone := map[string]any{
			"id": actID, "turn": turnID, "phase": "done", "tool": p.Name, "title": title,
			"ok": true, "detail": detail,
		}
		if chatID != "" {
			evDone["chat_id"] = chatID
		}
		srv.Publish("ask.activity", evDone)
		return ans, nil
	})

	srv.Register("ask.show", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		plan, err := d.askStore.Load(p.ID)
		if err != nil {
			return nil, api.Errorf(api.CodeNotFound, "plan %s was not found", p.ID)
		}
		if plan.State == ask.StateDone {
			plan.Way = ask.BuildWayView(plan)
		}
		return plan, nil
	})

	srv.Register("ask.view", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		plan, err := d.askStore.Load(p.ID)
		if err != nil {
			return nil, api.Errorf(api.CodeNotFound, "plan %s was not found", p.ID)
		}
		view := ask.FormatPlanView(plan)
		if view.State == ask.StateRunning {
			if lock, lockErr := d.askStore.Lock(p.ID); lockErr == nil {
				_ = lock.Close()
				view.State = "halted"
			}
		}
		return view, nil
	})

	srv.Register("ask.apply", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		res := d.applyAskPlan(c, p.ID)
		return res, nil
	})

	srv.Register("ask.undo", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		res := d.undoAskPlan(c, p.ID)
		return res, nil
	})

	srv.Register("ask.again", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		res := d.againAskPlan(c, p.ID)
		return res, nil
	})

	srv.Register("ask.drop", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		plan, _ := d.askStore.Load(p.ID)
		if plan != nil && plan.State == ask.StateRunning {
			return nil, api.Errorf(api.CodeBusy, "This change is currently running and cannot be dropped")
		}
		dropped := d.askStore.Drop(p.ID)
		if dropped {
			win := ""
			if plan != nil {
				win = plan.Window
			}
			d.publishAskJob(p.ID, "gone", win)
		}
		return map[string]any{"dropped": dropped}, nil
	})

	srv.Register("ask.open_target", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Target string `json:"target"`
		}
		if err := json.Unmarshal(params, &p); err != nil || strings.TrimSpace(p.Target) == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {target}")
		}
		target := strings.TrimSpace(p.Target)
		srv.Publish("ask.navigate", map[string]any{"target": target})
		return map[string]any{"target": target}, nil
	})
}

func (d *daemon) currentAskContext() ask.AskContext {
	d.askCtxMu.Lock()
	ctx := d.askCtx
	d.askCtxMu.Unlock()
	if ctx.Where == "" {
		ctx.Where = "Hikari"
	}
	return ctx
}

func (d *daemon) mergeAskContext(override *ask.AskContext) ask.AskContext {
	cur := d.currentAskContext()
	if override == nil {
		return cur
	}
	if override.Where != "" {
		cur.Where = override.Where
	}
	// When the caller passes a full context snapshot (page/turn/chat_id set),
	// replace per-page fields verbatim so navigating away from a game or
	// running concurrent chats never bleeds stale game context.
	fullSnapshot := override.Data.Page != "" || override.Data.Turn != "" || override.Data.ChatID != ""
	if fullSnapshot {
		cur.About = override.About
		if override.Data.Window != "" {
			cur.Data.Window = override.Data.Window
		}
		cur.Data.Page = override.Data.Page
		cur.Data.Subpage = override.Data.Subpage
		cur.Data.Game = override.Data.Game
		cur.Data.GameName = override.Data.GameName
		cur.Data.ModsGame = override.Data.ModsGame
		cur.Data.Draws = override.Data.Draws
		cur.Data.Turn = override.Data.Turn
		cur.Data.ChatID = override.Data.ChatID
		cur.Data.Agent = override.Data.Agent
		return cur
	}
	if override.About != "" {
		cur.About = override.About
	}
	if override.Data.Window != "" {
		cur.Data.Window = override.Data.Window
	}
	if override.Data.Subpage != "" {
		cur.Data.Subpage = override.Data.Subpage
	}
	if override.Data.Game != "" {
		cur.Data.Game = override.Data.Game
	}
	if override.Data.GameName != "" {
		cur.Data.GameName = override.Data.GameName
	}
	if override.Data.ModsGame != "" {
		cur.Data.ModsGame = override.Data.ModsGame
	}
	if override.Data.Draws {
		cur.Data.Draws = true
	}
	if override.Data.Agent {
		cur.Data.Agent = true
	}
	return cur
}

func (d *daemon) publishAskJob(id, state, window string) {
	if d.askServer == nil {
		return
	}
	ev := map[string]any{"job": id, "state": state}
	if window != "" {
		ev["window"] = window
	}
	d.askServer.Publish("ask.job", ev)
}

func (d *daemon) openOniHelper(ctx context.Context, askCtx ask.AskContext) AskOpenResult {
	helper, err := exec.LookPath("oni-helper")
	if err != nil {
		if _, _, hubErr := runAskBriefly(ctx, nil, "ryoku-shell", "hub", "open", "oni-helper"); hubErr != nil {
			return AskOpenResult{Status: "missing", Said: "Oni Helper is not installed"}
		}
		return AskOpenResult{Status: "missing"}
	}
	raw, err := json.Marshal(askCtx)
	if err != nil {
		return AskOpenResult{Status: "failed", Said: "Could not prepare context for Oni Helper"}
	}
	code, said, runErr := runAskBriefly(ctx, raw, helper, "ask", "hikari")
	lower := strings.ToLower(said)
	switch {
	case code == 0:
		return AskOpenResult{Status: "open"}
	case code == 3:
		return AskOpenResult{Status: "off"}
	case errors.Is(runErr, context.DeadlineExceeded):
		return AskOpenResult{Status: "failed", Said: "Oni Helper did not answer"}
	case strings.Contains(lower, "cannot ask this app") || strings.Contains(lower, "usage:"):
		return AskOpenResult{
			Status: "unsupported",
			Said:   "Oni Helper does not support Hikari yet. Update Ryoni, then restart Oni Helper",
		}
	case said == "":
		return AskOpenResult{Status: "failed", Said: "Oni Helper could not be opened"}
	default:
		return AskOpenResult{Status: "failed", Said: said}
	}
}

func runAskBriefly(ctx context.Context, input []byte, name string, args ...string) (code int, said string, err error) {
	runCtx, stop := context.WithTimeout(ctx, askBubbleWait)
	defer stop()
	cmd := exec.CommandContext(runCtx, name, args...)
	var errs bytes.Buffer
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	cmd.Stderr = &errs
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	code = -1
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	if runCtx.Err() != nil {
		err = runCtx.Err()
	}
	said, _, _ = strings.Cut(strings.TrimSpace(errs.String()), "\n")
	return code, ask.Fit(said, 200), err
}

func (d *daemon) detectHardwareProfile(ctx context.Context) launch.HardwareProfile {
	var known []launch.GPUInfo
	if d.opti != nil {
		if gpus, err := d.opti.DetectGPUs(ctx); err == nil {
			for _, g := range gpus {
				known = append(known, launch.GPUInfo{Name: g.Name, Vendor: g.Vendor})
			}
		}
	}
	return launch.DetectHardware(ctx, known)
}

func (d *daemon) buildAskInstructions(ctx context.Context, askCtx ask.AskContext) string {
	var b strings.Builder
	b.WriteString(ask.DefaultInstructions)
	fmt.Fprintf(&b, "\nToday is %s.", time.Now().Format("Monday, 2 January 2006"))
	if hw := d.detectHardwareProfile(ctx); hw.Tier != "" {
		fmt.Fprintf(&b, "\nHost hardware snapshot: %s.", launch.FormatHardwareOneLine(hw))
	}

	if askCtx.Data.Page != "" {
		fmt.Fprintf(&b, " Open page: %s.", askCtx.Data.Page)
	}
	if askCtx.Data.Game != "" {
		if askCtx.Data.GameName != "" {
			fmt.Fprintf(&b, " Active game: %q (%s).", askCtx.Data.GameName, askCtx.Data.Game)
		} else {
			fmt.Fprintf(&b, " Active game: %s.", askCtx.Data.Game)
		}
	} else if askCtx.Data.ModsGame != "" {
		fmt.Fprintf(&b, " Active mods game: %s.", askCtx.Data.ModsGame)
	}

	// Preload active game snapshot so the agent can skip an extra inspect round trip.
	if askCtx.Data.Game != "" || (askCtx.Data.Page == "game" && strings.Contains(askCtx.Data.Subpage, "/")) {
		if g, gErr := d.resolveAskGame(ctx, askCtx, askCtx.Data.Game); gErr == nil {
			s := d.settingsFor(g)
			fmt.Fprintf(&b, "\nActive game snapshot: %q (%s/%s, %s, runner=%s, installed=%v)",
				g.Title, g.Store, g.ID, g.Platform, g.Runner, g.Installed)
			// Only expose raw filesystem paths in sidebar Agent mode (which has scoped
			// local file tools); external Oni Helper callers receive redacted names.
			showPath := func(p string) string {
				if askCtx.Data.Agent {
					return p
				}
				return ask.PlaceName(p)
			}
			if g.InstallPath != "" {
				fmt.Fprintf(&b, " | install_dir=%s", showPath(g.InstallPath))
			}
			if exe := d.gameExePath(g); exe != "" {
				fmt.Fprintf(&b, " | exe=%s", showPath(exe))
			}
			if !strings.EqualFold(g.Platform, "Linux") {
				wName := s.WineVersion.Name
				if wName == "" {
					wName = "(none assigned)"
				}
				wt := launch.WinePlain
				if s.WineVersion.Type == "proton" {
					wt = launch.WineProtonUmu
				}
				pInfo := launch.InspectPrefix(s.WinePrefix, s.WineVersion.Bin, wt)
				pState := "missing"
				if pInfo.Exists {
					pState = "ok"
					if len(pInfo.Issues) > 0 {
						pState = "issues: " + strings.Join(pInfo.Issues, "; ")
					}
				}
				fmt.Fprintf(&b, " | wine=%s (%s) | prefix=%s (%s)", wName, s.WineVersion.Type, showPath(s.WinePrefix), pState)
				if s.EnableHDR && !s.EnableWineWayland {
					b.WriteString(" | WARN: HDR on with Wayland off")
				}
			}
			if rec, ok := d.games.LastRun(g.Store, g.ID); ok {
				fmt.Fprintf(&b, " | last_run: running=%v exit=%d", rec.Running, rec.ExitCode)
				if rec.Error != "" {
					fmt.Fprintf(&b, " err=%q", ask.Fit(rec.Error, 120))
				}
			}
			if modKey := d.modsKeyFor(ctx, g); modKey != "" {
				fmt.Fprintf(&b, " | mods_handler=%s", modKey)
			}
			b.WriteString(".")
		}
	}

	// Preload installed Wine/Proton build names so switching builds takes one call.
	if wines, wErr := d.wine.List(ctx); wErr == nil && len(wines) > 0 {
		names := make([]string, 0, min(len(wines), 16))
		for _, w := range wines[:min(len(wines), 16)] {
			names = append(names, fmt.Sprintf("%s (%s)", w.Name, w.Type))
		}
		fmt.Fprintf(&b, "\nInstalled Wine/Proton builds: %s", strings.Join(names, ", "))
		if len(wines) > 16 {
			fmt.Fprintf(&b, " and %d more", len(wines)-16)
		}
		b.WriteString(".")
	}

	games, err := d.library.List(ctx, "", false)
	if err == nil {
		installed := 0
		var names []string
		for _, g := range games {
			if g.Installed {
				installed++
				if len(names) < 10 {
					names = append(names, fmt.Sprintf("%q (%s/%s)", g.Title, g.Store, g.ID))
				}
			}
		}
		running := d.games.Running()
		fmt.Fprintf(&b, "\nLibrary: %d games total, %d installed, %d running.", len(games), installed, len(running))
		if len(names) > 0 {
			b.WriteString(" Installed: " + strings.Join(names, ", "))
			if installed > len(names) {
				fmt.Fprintf(&b, " and %d more.", installed-len(names))
			} else {
				b.WriteString(".")
			}
		}
	}
	return b.String()
}

// resolveAskGame finds a game from an explicit "store/id", id, or title, or
// falls back to the game currently open in the Hikari window.
func (d *daemon) resolveAskGame(ctx context.Context, askCtx ask.AskContext, ref string) (library.Game, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = strings.TrimSpace(askCtx.Data.Game)
		if ref == "" && askCtx.Data.Page == "game" && strings.Contains(askCtx.Data.Subpage, "/") {
			ref = askCtx.Data.Subpage
		}
		if ref == "" && askCtx.Data.ModsGame != "" {
			ref = askCtx.Data.ModsGame
		}
	}
	if ref == "" {
		return library.Game{}, ask.PlainWhy("Name a game, or open a game page first.")
	}
	if store, id, ok := strings.Cut(ref, "/"); ok && store != "" && id != "" {
		if g, err := d.library.Get(ctx, store, id); err == nil {
			return g, nil
		}
	}
	games, err := d.library.List(ctx, "", false)
	if err != nil {
		return library.Game{}, err
	}
	// Exact id or exact title match (prefer installed).
	var exact []library.Game
	for _, g := range games {
		if strings.EqualFold(g.ID, ref) || strings.EqualFold(g.Title, ref) || strings.EqualFold(g.Key(), ref) {
			exact = append(exact, g)
		}
	}
	if g, ok := pickUniqueGame(exact); ok {
		return g, nil
	}
	if len(exact) > 1 {
		return library.Game{}, ambiguousGameError(ref, exact)
	}
	// Substring match against title or id.
	low := strings.ToLower(ref)
	var partial []library.Game
	for _, g := range games {
		if strings.Contains(strings.ToLower(g.Title), low) || strings.Contains(strings.ToLower(g.ID), low) {
			partial = append(partial, g)
		}
	}
	if g, ok := pickUniqueGame(partial); ok {
		return g, nil
	}
	if len(partial) > 1 {
		return library.Game{}, ambiguousGameError(ref, partial)
	}
	return library.Game{}, ask.PlainWhy(fmt.Sprintf("No game matching %q was found in the library.", ref))
}

func pickUniqueGame(matches []library.Game) (library.Game, bool) {
	if len(matches) == 1 {
		return matches[0], true
	}
	var installed []library.Game
	for _, g := range matches {
		if g.Installed {
			installed = append(installed, g)
		}
	}
	if len(installed) == 1 {
		return installed[0], true
	}
	return library.Game{}, false
}

func ambiguousGameError(ref string, matches []library.Game) error {
	var labels []string
	for _, g := range matches[:min(5, len(matches))] {
		labels = append(labels, fmt.Sprintf("%s (%s/%s)", g.Title, g.Store, g.ID))
	}
	return fmt.Errorf("%q matches more than one game: %s. Specify store/id", ref, strings.Join(labels, ", "))
}
