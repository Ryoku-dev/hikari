package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hikari/internal/ask"
	"hikari/internal/config"
	"hikari/internal/dxvk"
	"hikari/internal/launch"
	"hikari/internal/library"
	"hikari/internal/mods"
	"hikari/internal/opti"
	"hikari/internal/providers/local"
	"hikari/internal/winemgr"
)

type settingsChangePayload struct {
	Store    string              `json:"store"`
	ID       string              `json:"id"`
	Settings config.GameSettings `json:"settings"`
}

type optiChangePayload struct {
	Store    string `json:"store"`
	ID       string `json:"id"`
	Action   string `json:"action"` // install | uninstall
	Upscaler string `json:"upscaler,omitempty"`
	FrameGen bool   `json:"framegen,omitempty"`
}

type modsChangePayload struct {
	Action      string   `json:"action"`
	Game        string   `json:"game,omitempty"`
	Profile     string   `json:"profile,omitempty"`
	Name        string   `json:"name,omitempty"`
	Names       []string `json:"names,omitempty"`
	DeployAfter bool     `json:"deploy_after,omitempty"`
	Path        string   `json:"path,omitempty"`
	Staging     string   `json:"staging,omitempty"`
	Prefix      string   `json:"prefix,omitempty"`
	Archive     string   `json:"archive,omitempty"`
	URL         string   `json:"url,omitempty"`
	ModID       int      `json:"mod_id,omitempty"`
	FileID      int      `json:"file_id,omitempty"`
}

type prefixChangePayload struct {
	Action       string                 `json:"action"`
	Target       prefixTargetParams     `json:"target"`
	Overrides    map[string]string      `json:"overrides,omitempty"`
	Font         string                 `json:"font,omitempty"`
	Locale       string                 `json:"locale,omitempty"`
	WinVersion   string                 `json:"win_version,omitempty"`
	Resolution   string                 `json:"resolution,omitempty"`
	DesktopName  string                 `json:"desktop_name,omitempty"`
	RegSection   string                 `json:"reg_section,omitempty"`
	RegValues    map[string]string      `json:"reg_values,omitempty"`
	Tools        []string               `json:"tools,omitempty"`
	Verbs        []string               `json:"verbs,omitempty"`
	Backup       string                 `json:"backup,omitempty"`
	Prefix       string                 `json:"prefix,omitempty"`
	UndoSettings *settingsChangePayload `json:"undo_settings,omitempty"`
}

type wineBuildPayload struct {
	Action string `json:"action"` // install | remove
	Tag    string `json:"tag,omitempty"`
	Name   string `json:"name,omitempty"`
}

type gameActionPayload struct {
	Action     string   `json:"action"`
	Store      string   `json:"store,omitempty"`
	ID         string   `json:"id,omitempty"`
	Args       []string `json:"args,omitempty"`
	Path       string   `json:"path,omitempty"`
	Title      string   `json:"title,omitempty"`
	Platform   string   `json:"platform,omitempty"`
	Direction  string   `json:"direction,omitempty"`
	Favorite   *bool    `json:"favorite,omitempty"`
	KeepFiles  bool     `json:"keep_files,omitempty"`
	Diagnostic bool     `json:"diagnostic,omitempty"`
}

type appActionPayload struct {
	Action  string `json:"action"`
	Store   string `json:"store,omitempty"`
	Source  string `json:"source,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
	Name    string `json:"name,omitempty"`
}

// applyAskPlan executes a planned job once within its apply window, persisting
// state and recorded undo data for every step.
func (d *daemon) applyAskPlan(ctx context.Context, id string) ask.ApplyResult {
	lock, err := d.askStore.Lock(id)
	if err != nil {
		return ask.ApplyResult{Code: "busy", Said: err.Error()}
	}
	defer lock.Close()

	plan, err := d.askStore.Load(id)
	if err != nil {
		return ask.ApplyResult{Code: "gone", Said: "This plan is no longer available. Ask again"}
	}
	if plan.State != ask.StatePlanned {
		if plan.State == ask.StateDone {
			return ask.ApplyResult{Code: "gone", Said: "This plan was already applied", Undo: plan.ID}
		}
		return ask.ApplyResult{Code: "gone", Said: "This plan can no longer be applied. Ask again"}
	}
	if !plan.Again && time.Since(time.Unix(plan.Planned, 0)) > ask.PlanApplyWindow {
		return ask.ApplyResult{Code: "gone", Said: "This plan expired after 15 minutes. Ask again"}
	}

	plan.State = ask.StateRunning
	plan.Applied = time.Now().Unix()
	_ = d.askStore.Save(plan)
	d.publishAskJob(plan.ID, ask.StateRunning, plan.Window)

	var doneMsgs []string
	for i := range plan.Changes {
		ch := &plan.Changes[i]
		if ch.Kind == "display.only" {
			ch.Done = true
			continue
		}
		msg, err := d.executeAskChange(ctx, ch)
		if err != nil {
			ch.Failed = err.Error()
			// Roll back earlier completed steps when possible.
			cleanRollback := d.rollbackPartial(ctx, plan, i)
			if cleanRollback {
				plan.State = ask.StatePlanned
				_ = d.askStore.Save(plan)
				d.publishAskJob(plan.ID, ask.StatePlanned, plan.Window)
			} else {
				plan.State = "failed"
				_ = d.askStore.Save(plan)
				d.publishAskJob(plan.ID, "failed", plan.Window)
			}
			return ask.ApplyResult{Code: "failed", Said: err.Error()}
		}
		ch.Done = true
		if msg != "" {
			doneMsgs = append(doneMsgs, msg)
		}
		_ = d.askStore.Save(plan)
	}

	plan.State = ask.StateDone
	plan.Way = ask.BuildWayView(plan)
	_ = d.askStore.Save(plan)
	d.publishAskJob(plan.ID, ask.StateDone, plan.Window)

	said := plan.Says
	if len(doneMsgs) > 0 {
		said = strings.Join(doneMsgs, ". ")
	}
	undoID := ""
	if planHasUndo(plan) {
		undoID = plan.ID
	}
	return ask.ApplyResult{OK: true, Said: ask.Fit(said, 500), Undo: undoID}
}

func (d *daemon) rollbackPartial(ctx context.Context, plan *ask.Plan, failedIdx int) bool {
	allUndone := true
	for i := failedIdx - 1; i >= 0; i-- {
		ch := &plan.Changes[i]
		if !ch.Done || ch.Kind == "display.only" {
			continue
		}
		if len(ch.Undo) == 0 {
			allUndone = false
			continue
		}
		if _, err := d.undoAskChange(ctx, ch); err != nil {
			allUndone = false
			continue
		}
		ch.Done = false
	}
	return allUndone
}

func planHasUndo(p *ask.Plan) bool {
	for _, c := range p.Changes {
		if c.Done && len(c.Undo) > 0 && c.Kind != "display.only" {
			return true
		}
	}
	return false
}

// undoAskPlan reverses a completed plan in reverse step order.
func (d *daemon) undoAskPlan(ctx context.Context, id string) ask.ApplyResult {
	lock, err := d.askStore.Lock(id)
	if err != nil {
		return ask.ApplyResult{Code: "busy", Said: err.Error()}
	}
	defer lock.Close()

	plan, err := d.askStore.Load(id)
	if err != nil {
		return ask.ApplyResult{Code: "gone", Said: "There is nothing to put back"}
	}
	if plan.State == ask.StateBack {
		return ask.ApplyResult{Code: "gone", Said: "Nothing changed, it was already undone"}
	}
	if plan.State != ask.StateDone {
		return ask.ApplyResult{Code: "gone", Said: "There is nothing to put back"}
	}
	if !planHasUndo(plan) {
		return ask.ApplyResult{Code: "failed", Said: "This change cannot be undone automatically"}
	}

	var undone []string
	for i := len(plan.Changes) - 1; i >= 0; i-- {
		ch := &plan.Changes[i]
		if ch.Kind == "display.only" {
			ch.Back = true
			continue
		}
		if !ch.Done || ch.Back {
			continue
		}
		if len(ch.Undo) == 0 {
			continue
		}
		msg, err := d.undoAskChange(ctx, ch)
		if err != nil {
			ch.Failed = err.Error()
			_ = d.askStore.Save(plan)
			return ask.ApplyResult{Code: "failed", Said: "Undo failed: " + err.Error(), Undo: plan.ID}
		}
		ch.Back = true
		if msg != "" {
			undone = append(undone, msg)
		}
		_ = d.askStore.Save(plan)
	}

	plan.State = ask.StateBack
	_ = d.askStore.Save(plan)
	d.publishAskJob(plan.ID, ask.StateBack, plan.Window)

	said := "Undid: " + plan.Says
	if len(undone) > 0 {
		said = strings.Join(undone, ". ")
	}
	return ask.ApplyResult{OK: true, Said: ask.Fit(said, 500)}
}

// againAskPlan re-applies an undone plan as a fresh plan (matching Ryofiles jobAgain).
func (d *daemon) againAskPlan(ctx context.Context, id string) ask.ApplyResult {
	lock, err := d.askStore.Lock(id)
	if err != nil {
		return ask.ApplyResult{Code: "busy", Said: err.Error()}
	}
	defer lock.Close()

	old, err := d.askStore.Load(id)
	if err != nil || old.State != ask.StateBack {
		return ask.ApplyResult{Code: "gone", Said: "There is nothing to redo"}
	}
	fresh := *old
	fresh.ID = ""
	fresh.State = ask.StatePlanned
	fresh.Planned = time.Now().Unix()
	fresh.Applied = 0
	fresh.Again = true
	fresh.Way = nil
	fresh.Changes = make([]ask.Change, len(old.Changes))
	for i, c := range old.Changes {
		c.Done = false
		c.Back = false
		c.Failed = ""
		fresh.Changes[i] = c
	}
	if err := d.askStore.Create(&fresh); err != nil {
		return ask.ApplyResult{Code: "failed", Said: err.Error()}
	}
	res := d.applyAskPlan(ctx, fresh.ID)
	if res.OK {
		res.ID = fresh.ID
	} else {
		d.askStore.Drop(fresh.ID)
	}
	return res
}

func (d *daemon) executeAskChange(ctx context.Context, ch *ask.Change) (string, error) {
	switch ch.Kind {
	case "game.settings":
		var p settingsChangePayload
		if err := json.Unmarshal(ch.Params, &p); err != nil {
			return "", err
		}
		g, err := d.library.Get(ctx, p.Store, p.ID)
		if err != nil {
			return "", err
		}
		if err := checkTargetExe(g, p.Settings.TargetExe); err != nil {
			return "", err
		}
		s := p.Settings
		launch.DropDefaultPrefix(g, d.settings.Defaults, &s)
		if err := d.state.UpdateEntry(p.Store, p.ID, func(e *config.GameEntry) {
			e.Settings = s
			e.SettingsComplete = true
		}); err != nil {
			return "", err
		}
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": p.Store, "updated": []string{p.ID}})
		}
		return fmt.Sprintf("Updated settings for %s", g.Title), nil

	case "opti.change":
		var p optiChangePayload
		if err := json.Unmarshal(ch.Params, &p); err != nil {
			return "", err
		}
		g, err := d.library.Get(ctx, p.Store, p.ID)
		if err != nil {
			return "", err
		}
		if p.Action == "uninstall" {
			if err := d.opti.Uninstall(ctx, p.ID, d.gameExePath(g), g.InstallPath); err != nil {
				return "", err
			}
			if d.askServer != nil {
				d.askServer.Publish("opti.changed", map[string]any{"store": p.Store, "id": p.ID, "installed": false})
			}
			return fmt.Sprintf("Uninstalled OptiScaler from %s", g.Title), nil
		}
		releases, rErr := d.opti.ListReleases(ctx)
		if rErr != nil || len(releases) == 0 {
			return "", fmt.Errorf("no OptiScaler release available")
		}
		opts := opti.InstallOptions{
			GameID: g.ID, InstallDir: g.InstallPath, ExePath: d.gameExePath(g),
			Version: releases[0].Tag, Upscaler: p.Upscaler, FrameGen: p.FrameGen,
			SpoofDLSS: opti.DefaultSpoof(opti.GPU{}),
		}
		if gpus, err := d.opti.DetectGPUs(ctx); err == nil && len(gpus) > 0 {
			opts.SpoofDLSS = opti.DefaultSpoof(gpus[0])
		}
		if err := d.opti.Install(ctx, opts, func(opti.Progress) {}); err != nil {
			return "", err
		}
		if d.askServer != nil {
			d.askServer.Publish("opti.changed", map[string]any{"store": p.Store, "id": p.ID, "installed": true})
		}
		return fmt.Sprintf("Installed OptiScaler for %s", g.Title), nil

	case "mods.action":
		return d.executeModsAction(ctx, ch)

	case "prefix.action":
		return d.executePrefixAction(ctx, ch)

	case "wine.build":
		var p wineBuildPayload
		if err := json.Unmarshal(ch.Params, &p); err != nil {
			return "", err
		}
		if p.Action == "remove" {
			if err := d.wine.Remove(ctx, p.Name); err != nil {
				return "", err
			}
			return fmt.Sprintf("Removed Wine/Proton build %s", p.Name), nil
		}
		name, err := d.wine.Download(ctx, p.Tag, func(pr winemgr.DownloadProgress) {
			if d.askServer != nil {
				ev := map[string]any{"phase": pr.Phase, "done": pr.Done, "name": pr.Name}
				if pr.Percent != nil {
					ev["percent"] = *pr.Percent
				}
				d.askServer.Publish("wine.progress", ev)
			}
		})
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(wineBuildPayload{Action: "remove", Name: name})
		return fmt.Sprintf("Installed Wine/Proton build %s", name), nil

	case "game.action":
		return d.executeGameAction(ctx, ch)

	case "app.action":
		return d.executeAppAction(ctx, ch.Params)

	default:
		return "", fmt.Errorf("unsupported change kind %q", ch.Kind)
	}
}

func (d *daemon) undoAskChange(ctx context.Context, ch *ask.Change) (string, error) {
	switch ch.Kind {
	case "game.settings", "opti.change", "app.action":
		rev := *ch
		rev.Params = ch.Undo
		return d.executeAskChange(ctx, &rev)

	case "mods.action":
		rev := *ch
		rev.Params = ch.Undo
		return d.executeModsAction(ctx, &rev)

	case "prefix.action":
		var u prefixChangePayload
		if err := json.Unmarshal(ch.Undo, &u); err != nil {
			return "", err
		}
		if u.Action == "restore_backup" {
			if err := launch.RestorePrefixBackup(u.Prefix, u.Backup); err != nil {
				return "", err
			}
			return fmt.Sprintf("Restored prefix backup to %s", ask.PlaceName(u.Prefix)), nil
		}
		if u.Action == "restore_settings" && u.UndoSettings != nil {
			raw, _ := json.Marshal(u.UndoSettings)
			rev := *ch
			rev.Kind = "game.settings"
			rev.Params = raw
			return d.executeAskChange(ctx, &rev)
		}
		rev := *ch
		rev.Params = ch.Undo
		return d.executePrefixAction(ctx, &rev)

	case "wine.build":
		rev := *ch
		rev.Params = ch.Undo
		return d.executeAskChange(ctx, &rev)

	case "game.action":
		rev := *ch
		rev.Params = ch.Undo
		return d.executeGameAction(ctx, &rev)

	default:
		return "", fmt.Errorf("undo not supported for %q", ch.Kind)
	}
}

func (d *daemon) runModsSync(ctx context.Context, game, phase string, fn func(context.Context, mods.Sink) error) error {
	d.modsMu.Lock()
	if d.modsJob != "" {
		busy := d.modsJob
		d.modsMu.Unlock()
		return fmt.Errorf("a mods job (%s) is already running", busy)
	}
	jobCtx, cancel := context.WithCancel(ctx)
	jobID := fmt.Sprintf("mods-%d", time.Now().UnixNano())
	d.modsJob = phase
	d.modsCancel = cancel
	d.modsMu.Unlock()

	defer func() {
		cancel()
		d.modsMu.Lock()
		d.modsJob = ""
		d.modsCancel = nil
		d.modsMu.Unlock()
	}()

	sink := mods.Sink{
		Log: func(line string) {
			if d.askServer != nil {
				d.askServer.Publish("mods.log", map[string]any{"job": jobID, "game": game, "line": line})
			}
		},
		AuthURL: func(url string) {
			if d.askServer != nil {
				d.askServer.Publish("mods.auth_url", map[string]any{"job": jobID, "url": url})
			}
		},
		Progress: func(p mods.Progress) {
			if d.askServer != nil {
				d.askServer.Publish("mods.progress", map[string]any{
					"job": jobID, "game": game, "phase": phase,
					"current": p.Current, "total": p.Total, "message": p.Message,
				})
			}
		},
	}
	err := fn(jobCtx, sink)
	if d.askServer != nil {
		ev := map[string]any{"job": jobID, "game": game, "ok": err == nil}
		if err != nil {
			ev["error"] = modsJobError(err)
		}
		d.askServer.Publish("mods.done", ev)
	}
	return err
}

func (d *daemon) executeModsAction(ctx context.Context, ch *ask.Change) (string, error) {
	var p modsChangePayload
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		return "", err
	}
	d.refreshModsSettings()
	switch p.Action {
	case "setup":
		err := d.runModsSync(ctx, "", "setting up", func(c context.Context, sink mods.Sink) error {
			return d.mods.Setup(c, sink)
		})
		if err != nil {
			return "", err
		}
		return "Mods backend setup finished", nil

	case "configure":
		done, err := d.mods.Configure(ctx, mods.ConfigureRequest{
			Game: p.Game, Path: p.Path, Staging: p.Staging, Prefix: p.Prefix,
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Configured mods for %s at %s", done.Game, ask.PlaceName(done.GamePath)), nil

	case "deploy":
		err := d.runModsSync(ctx, p.Game, "deploying", func(c context.Context, sink mods.Sink) error {
			return d.mods.Deploy(c, p.Game, p.Profile, sink)
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Deployed mods for %s", p.Game), nil

	case "restore":
		err := d.runModsSync(ctx, p.Game, "restoring", func(c context.Context, sink mods.Sink) error {
			return d.mods.Restore(c, p.Game, sink)
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Restored %s game folder", p.Game), nil

	case "repair":
		var left int
		err := d.runModsSync(ctx, p.Game, "repairing", func(c context.Context, sink mods.Sink) error {
			if err := d.mods.Deploy(c, p.Game, p.Profile, sink); err != nil {
				return err
			}
			after, err := d.mods.Health(c, p.Game, p.Profile, false)
			if err != nil {
				return err
			}
			left = mods.Broken(after)
			return nil
		})
		if err != nil {
			return "", err
		}
		if left > 0 {
			return fmt.Sprintf("Redeployed %s, %d issue(s) remain", p.Game, left), nil
		}
		return fmt.Sprintf("Repaired mods for %s, every loader is in place", p.Game), nil

	case "toggle":
		enabled, err := d.mods.Toggle(ctx, p.Game, p.Profile, p.Name)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s is now %s", p.Name, boolEnabled(enabled)), nil

	case "toggle_batch":
		var toggled []string
		for _, name := range p.Names {
			enabled, err := d.mods.Toggle(ctx, p.Game, p.Profile, name)
			if err != nil {
				// Roll back mods already toggled in this batch before failing.
				for i := len(toggled) - 1; i >= 0; i-- {
					_, _ = d.mods.Toggle(ctx, p.Game, p.Profile, toggled[i])
				}
				return "", err
			}
			toggled = append(toggled, name)
			_ = enabled
		}
		if p.DeployAfter {
			err := d.runModsSync(ctx, p.Game, "deploying", func(c context.Context, sink mods.Sink) error {
				return d.mods.Deploy(c, p.Game, p.Profile, sink)
			})
			if err != nil {
				for i := len(toggled) - 1; i >= 0; i-- {
					_, _ = d.mods.Toggle(ctx, p.Game, p.Profile, toggled[i])
				}
				return "", err
			}
			return fmt.Sprintf("Updated %d mod(s) and redeployed %s", len(toggled), p.Game), nil
		}
		return fmt.Sprintf("Updated %d mod(s) for %s", len(toggled), p.Game), nil

	case "install":
		var installedName string
		err := d.runModsSync(ctx, p.Game, "installing", func(c context.Context, sink mods.Sink) error {
			name, err := d.mods.Install(c, mods.InstallRequest{
				Game: p.Game, Profile: p.Profile, Archive: p.Archive, URL: p.URL,
				Name: p.Name, ModID: p.ModID, FileID: p.FileID,
			}, sink)
			if err != nil {
				return err
			}
			installedName = name
			return d.deployAfterInstall(c, sink, p.Game, p.Profile)
		})
		if err != nil {
			return "", err
		}
		if installedName != "" {
			ch.Undo, _ = json.Marshal(modsChangePayload{Action: "remove", Game: p.Game, Profile: p.Profile, Name: installedName})
			return fmt.Sprintf("Installed mod %s for %s", installedName, p.Game), nil
		}
		return fmt.Sprintf("Installed mod for %s", p.Game), nil

	case "update":
		var updated string
		err := d.runModsSync(ctx, p.Game, "updating", func(c context.Context, sink mods.Sink) error {
			res, err := d.mods.Update(c, p.Game, p.Profile, p.Name, sink)
			if err != nil {
				return err
			}
			updated = res.Mod
			return nil
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Updated mod %s for %s", updated, p.Game), nil

	case "remove":
		err := d.runModsSync(ctx, p.Game, "removing", func(c context.Context, sink mods.Sink) error {
			return d.mods.Remove(c, p.Game, p.Profile, p.Name, sink)
		})
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed mod %s from %s", p.Name, p.Game), nil

	default:
		return "", fmt.Errorf("unknown mods action %q", p.Action)
	}
}

func (d *daemon) executePrefixAction(ctx context.Context, ch *ask.Change) (string, error) {
	var p prefixChangePayload
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		return "", err
	}
	prefix, settings, wineType, g, err := d.resolvePrefixTarget(ctx, p.Target)
	if err != nil {
		return "", err
	}
	if p.Action == "locale" {
		if g == nil {
			return "", fmt.Errorf("locale requires a target game")
		}
		userLocDir := launch.UserLocalesDir(d.paths.DataDir)
		activeName, already, usedUserDir, err := launch.EnsureUserLocale(ctx, userLocDir, p.Locale)
		if err != nil {
			return "", err
		}
		before := d.settingsFor(*g)
		after := before
		envMap := map[string]string{}
		for _, ev := range after.Environment {
			envMap[ev.Key] = ev.Value
		}
		envMap["LANG"] = activeName
		envMap["LC_ALL"] = activeName
		envMap["HOST_LC_ALL"] = activeName
		if usedUserDir {
			cleanUser := filepath.Clean(userLocDir)
			var parts []string
			seenUser := false
			if cur := strings.TrimSpace(envMap["LOCPATH"]); cur != "" {
				for _, part := range strings.Split(cur, string(os.PathListSeparator)) {
					part = strings.TrimSpace(part)
					if part == "" {
						continue
					}
					if filepath.Clean(part) == cleanUser {
						seenUser = true
					}
					parts = append(parts, part)
				}
			}
			if !seenUser {
				parts = append([]string{userLocDir}, parts...)
			}
			envMap["LOCPATH"] = strings.Join(parts, string(os.PathListSeparator))
		} else if cur := strings.TrimSpace(envMap["LOCPATH"]); cur != "" {
			// host already has this locale, yank our old dir out if it's still hanging around
			cleanUser := filepath.Clean(userLocDir)
			var kept []string
			for _, part := range strings.Split(cur, string(os.PathListSeparator)) {
				part = strings.TrimSpace(part)
				if part == "" || filepath.Clean(part) == cleanUser {
					continue
				}
				kept = append(kept, part)
			}
			if len(kept) == 0 {
				delete(envMap, "LOCPATH")
			} else {
				envMap["LOCPATH"] = strings.Join(kept, string(os.PathListSeparator))
			}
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
		if err := d.state.UpdateEntry(g.Store, g.ID, func(e *config.GameEntry) {
			e.Settings = after
			e.SettingsComplete = true
		}); err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "restore_settings",
			Target: p.Target,
			UndoSettings: &settingsChangePayload{
				Store:    g.Store,
				ID:       g.ID,
				Settings: before,
			},
		})
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": g.Store, "updated": []string{g.ID}})
		}
		if usedUserDir {
			stateWord := "compiled"
			if already {
				stateWord = "verified existing"
			}
			return fmt.Sprintf("Set %s=%s for %s (%s isolated locale under %s; desktop unchanged)", "LANG/LC_ALL/HOST_LC_ALL", activeName, g.Title, stateWord, ask.PlaceName(userLocDir)), nil
		}
		return fmt.Sprintf("Set %s=%s for %s (already active on host; desktop unchanged)", "LANG/LC_ALL/HOST_LC_ALL", activeName, g.Title), nil
	}
	if wineType == launch.WineNative {
		return "", fmt.Errorf("this is a native Linux game and has no Wine prefix")
	}

	switch p.Action {
	case "init":
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-init", d.paths.Home)
		if err != nil {
			return "", err
		}
		if err := launch.EnsurePrefix(ctx, d.run, d.eng, settings, wineType, env); err != nil {
			return "", err
		}
		return fmt.Sprintf("Initialized prefix at %s", ask.PlaceName(prefix)), nil

	case "repair":
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-repair", d.paths.Home)
		if err != nil {
			return "", err
		}
		if err := launch.EnsurePrefix(ctx, d.run, d.eng, settings, wineType, env); err != nil {
			return "", err
		}
		launch.PrepareExtras(ctx, d.run, d.eng, d.tools, d.log, settings, wineType, env)
		launch.PrepareRuntimes(ctx, d.runtimes, d.log, settings, wineType)
		if g != nil {
			if ov := d.modOverrides(ctx, *g); len(ov) > 0 {
				_, _ = launch.SetPrefixDLLOverrides(launch.PrefixRoot(prefix, wineType), ov)
			}
		}
		return fmt.Sprintf("Repaired prefix at %s", ask.PlaceName(prefix)), nil

	case "reset":
		_ = launch.StopPrefix(ctx, d.run, d.eng, settings)
		backup, err := launch.ResetPrefixBackup(prefix)
		if err != nil {
			return "", err
		}
		env, envErr := launch.SetupWineEnvVars(settings, wineType, "prefix-reset", d.paths.Home)
		if envErr != nil {
			if backup != "" {
				_ = launch.RestorePrefixBackup(prefix, backup)
			}
			return "", envErr
		}
		if initErr := launch.EnsurePrefix(ctx, d.run, d.eng, settings, wineType, env); initErr != nil {
			if backup != "" {
				_ = launch.RestorePrefixBackup(prefix, backup)
			}
			return "", initErr
		}
		if backup != "" {
			ch.Undo, _ = json.Marshal(prefixChangePayload{
				Action: "restore_backup", Prefix: prefix, Backup: backup,
			})
			return fmt.Sprintf("Reset prefix at %s (previous prefix backed up)", ask.PlaceName(prefix)), nil
		}
		return fmt.Sprintf("Created fresh prefix at %s", ask.PlaceName(prefix)), nil

	case "stop":
		if err := launch.StopPrefix(ctx, d.run, d.eng, settings); err != nil {
			return "", err
		}
		return fmt.Sprintf("Stopped Wine processes in %s", ask.PlaceName(prefix)), nil

	case "dll_overrides":
		root := launch.PrefixRoot(prefix, wineType)
		prev, err := launch.SetPrefixDLLOverrides(root, p.Overrides)
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "dll_overrides", Target: p.Target, Overrides: prev,
		})
		return fmt.Sprintf("Updated %d DLL override(s) in %s", len(p.Overrides), ask.PlaceName(prefix)), nil

	case "font_substitutes":
		root := launch.PrefixRoot(prefix, wineType)
		prev, err := launch.SetPrefixFontSubstitutes(root, p.Font)
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "registry", Target: p.Target, RegSection: `Software\\Wine\\Fonts\\Replacements`, RegValues: prev,
		})
		return fmt.Sprintf("Mapped Japanese fonts to %s in %s", p.Font, ask.PlaceName(prefix)), nil

	case "win_version":
		root := launch.PrefixRoot(prefix, wineType)
		prev, err := launch.SetPrefixWinVersion(root, p.WinVersion)
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "win_version", Target: p.Target, WinVersion: prev,
		})
		if p.WinVersion == "" {
			return fmt.Sprintf("Restored default Windows version in %s", ask.PlaceName(prefix)), nil
		}
		return fmt.Sprintf("Set Windows version to %s in %s", p.WinVersion, ask.PlaceName(prefix)), nil

	case "virtual_desktop":
		root := launch.PrefixRoot(prefix, wineType)
		prevName, prevRes, err := launch.SetPrefixVirtualDesktopWithName(root, p.DesktopName, p.Resolution)
		if err != nil {
			return "", err
		}
		undoRes := prevRes
		if undoRes == "" {
			undoRes = "off"
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "virtual_desktop", Target: p.Target, DesktopName: prevName, Resolution: undoRes,
		})
		if strings.EqualFold(p.Resolution, "off") || p.Resolution == "" {
			return fmt.Sprintf("Disabled Wine virtual desktop in %s", ask.PlaceName(prefix)), nil
		}
		return fmt.Sprintf("Enabled %s Wine virtual desktop in %s", p.Resolution, ask.PlaceName(prefix)), nil

	case "registry":
		root := launch.PrefixRoot(prefix, wineType)
		prev, err := launch.SetPrefixRegSection(root, p.RegSection, p.RegValues)
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(prefixChangePayload{
			Action: "registry", Target: p.Target, RegSection: p.RegSection, RegValues: prev,
		})
		return fmt.Sprintf("Updated %d registry key(s) in %s (%s)", len(p.RegValues), ask.PlaceName(prefix), p.RegSection), nil

	case "install_extras":
		if wineType == launch.WineProtonUmu || wineType == launch.WineProtonDirect {
			return "", fmt.Errorf("Proton prefixes bundle DXVK and VKD3D automatically; manual install_extras is only for plain Wine prefixes (for NVAPI on Proton, set PROTON_ENABLE_NVAPI=1)")
		}
		for _, t := range p.Tools {
			switch strings.ToLower(t) {
			case string(dxvk.DXVK):
				settings.AutoInstallDxvk = true
			case string(dxvk.VKD3D):
				settings.AutoInstallVkd3d = true
			case string(dxvk.NVAPI), "nvapi":
				settings.AutoInstallDxvkNvapi = true
			}
		}
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-extras", d.paths.Home)
		if err != nil {
			return "", err
		}
		launch.PrepareExtras(ctx, d.run, d.eng, d.tools, d.log, settings, launch.WinePlain, env)
		return fmt.Sprintf("Installed %s into %s", strings.Join(p.Tools, ", "), ask.PlaceName(prefix)), nil

	case "winetricks":
		summary, err := launch.RunWinetricks(ctx, d.run, d.eng, settings, wineType, p.Verbs)
		if err != nil {
			return "", err
		}
		if summary != "" {
			return fmt.Sprintf("Winetricks (%s): %s", ask.PlaceName(prefix), summary), nil
		}
		return fmt.Sprintf("Applied winetricks (%s) to %s", strings.Join(p.Verbs, ", "), ask.PlaceName(prefix)), nil

	default:
		return "", fmt.Errorf("unknown prefix action %q", p.Action)
	}
}

func (d *daemon) executeGameAction(ctx context.Context, ch *ask.Change) (string, error) {
	var p gameActionPayload
	if err := json.Unmarshal(ch.Params, &p); err != nil {
		return "", err
	}
	switch p.Action {
	case "add_local":
		g, err := d.local.Add(local.Spec{Title: p.Title, Executable: p.Path, Platform: p.Platform})
		if err != nil {
			return "", err
		}
		ch.Undo, _ = json.Marshal(gameActionPayload{Action: "remove_local", Store: library.StoreLocal, ID: g.ID})
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": library.StoreLocal, "added": []string{g.ID}})
		}
		return fmt.Sprintf("Added local game %s", g.Title), nil

	case "remove_local":
		if err := d.local.Remove(p.ID); err != nil {
			return "", err
		}
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": library.StoreLocal, "removed": []string{p.ID}})
		}
		return "Removed local game", nil

	case "favorite":
		var fav bool
		if err := d.state.UpdateEntry(p.Store, p.ID, func(e *config.GameEntry) {
			if p.Favorite != nil {
				e.Favorite = *p.Favorite
			} else {
				e.Favorite = !e.Favorite
			}
			fav = e.Favorite
		}); err != nil {
			return "", err
		}
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": p.Store, "updated": []string{p.ID}})
		}
		if fav {
			return "Added game to favorites", nil
		}
		return "Removed game from favorites", nil

	case "launch":
		g, err := d.library.Get(ctx, p.Store, p.ID)
		if err != nil {
			return "", err
		}
		if d.askServer == nil {
			return "", fmt.Errorf("daemon server unavailable")
		}
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID, "args": p.Args, "diagnostic": p.Diagnostic})
		if _, err := d.callLocalRPC(ctx, "game.launch", raw); err != nil {
			return "", err
		}
		if p.Diagnostic {
			return fmt.Sprintf("Launched %s (one-shot diagnostic logging)", g.Title), nil
		}
		return fmt.Sprintf("Launched %s", g.Title), nil

	case "stop":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID})
		if _, err := d.callLocalRPC(ctx, "game.stop", raw); err != nil {
			return "", err
		}
		return "Stopped game", nil

	case "install":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID, "path": p.Path, "platform": p.Platform})
		if _, err := d.callLocalRPC(ctx, "game.install", raw); err != nil {
			return "", err
		}
		return fmt.Sprintf("Started install into %s", ask.PlaceName(p.Path)), nil

	case "update":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID})
		if _, err := d.callLocalRPC(ctx, "game.update", raw); err != nil {
			return "", err
		}
		return "Started game update", nil

	case "repair":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID})
		if _, err := d.callLocalRPC(ctx, "game.repair", raw); err != nil {
			return "", err
		}
		return "Started game repair", nil

	case "saves_sync":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID, "direction": p.Direction})
		if _, err := d.callLocalRPC(ctx, "game.saves.sync", raw); err != nil {
			return "", err
		}
		return "Synced cloud saves", nil

	case "uninstall":
		raw, _ := json.Marshal(map[string]any{"store": p.Store, "id": p.ID, "keep_files": p.KeepFiles})
		if _, err := d.callLocalRPC(ctx, "game.uninstall", raw); err != nil {
			return "", err
		}
		return "Uninstalled game", nil

	default:
		return "", fmt.Errorf("unknown game action %q", p.Action)
	}
}

func (d *daemon) executeAppAction(ctx context.Context, raw json.RawMessage) (string, error) {
	var p appActionPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", err
	}
	switch p.Action {
	case "refresh":
		params, _ := json.Marshal(map[string]any{"store": p.Store})
		if _, err := d.handleRefresh(ctx, params); err != nil {
			return "", err
		}
		if p.Store != "" {
			return fmt.Sprintf("Refreshed %s library", p.Store), nil
		}
		return "Refreshed library", nil

	case "scan_set":
		if err := d.setSource(p.Source, p.Enabled); err != nil {
			return "", err
		}
		if d.askServer != nil {
			d.askServer.Publish("library.changed", map[string]any{"store": ""})
		}
		return fmt.Sprintf("Game source %s is now %s", p.Source, boolWord(p.Enabled)), nil

	case "source_add":
		params, _ := json.Marshal(map[string]any{"url": p.Source, "name": p.Name})
		if _, err := d.callLocalRPC(ctx, "sources.add", params); err != nil {
			return "", err
		}
		return "Added download source", nil

	case "source_remove":
		params, _ := json.Marshal(map[string]any{"url": p.Source})
		if _, err := d.callLocalRPC(ctx, "sources.remove", params); err != nil {
			return "", err
		}
		return "Removed download source", nil

	case "source_refresh":
		params, _ := json.Marshal(map[string]any{"url": p.Source})
		if _, err := d.callLocalRPC(ctx, "sources.refresh", params); err != nil {
			return "", err
		}
		return "Refreshed download sources", nil

	case "hubcap_sync":
		if _, err := d.callLocalRPC(ctx, "hubcap.sync", json.RawMessage("{}")); err != nil {
			return "", err
		}
		return "Synced hubcapDB manifests", nil

	default:
		return "", fmt.Errorf("unknown app action %q", p.Action)
	}
}

// callLocalRPC invokes a registered daemon RPC handler directly in-process so
// ask.apply shares the exact same business logic and locking as direct RPCs.
func (d *daemon) callLocalRPC(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if d.askServer == nil {
		return nil, fmt.Errorf("daemon server is not ready")
	}
	return d.askServer.Invoke(ctx, method, params)
}
