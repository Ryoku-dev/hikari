package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hikari/internal/api"
	"hikari/internal/ask"
	"hikari/internal/config"
	"hikari/internal/launch"
)

func setupAskTestDaemon(t *testing.T) (*daemon, *api.Server) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(tmp, "runtime"))
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(tmp, "heroic"))

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d, err := newDaemon(log, true)
	if err != nil {
		t.Fatal(err)
	}
	srv := api.NewServer(log)
	d.register(srv, context.Background())
	return d, srv
}

func TestAskInspectAndDiagnose(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	// Overview inspect
	ans, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_inspect", json.RawMessage(`{"scope":"overview"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ans.Text, "Library:") || !strings.Contains(ans.Text, "Mods backend:") {
		t.Fatalf("unexpected overview text:\n%s", ans.Text)
	}

	// Library inspect returns show items
	ans, err = d.runAskTool(ctx, ask.AskContext{}, "hikari_inspect", json.RawMessage(`{"scope":"library","installed_only":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if ans.Show == nil || len(ans.Show.Items) == 0 {
		t.Fatalf("expected show items from library inspect")
	}

	// Pick an installed demo game and enable HDR without Wine Wayland to verify diagnose spots it.
	games, err := d.library.List(ctx, "", true)
	if err != nil || len(games) == 0 {
		t.Fatalf("expected demo games")
	}
	var winGame = games[0]
	for _, g := range games {
		if !strings.EqualFold(g.Platform, "Linux") {
			winGame = g
			break
		}
	}

	// Dependency inspect works on a Windows demo game.
	depsAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_inspect", json.RawMessage(`{"scope":"deps","game":"`+winGame.Key()+`"}`))
	if err != nil {
		t.Fatalf("deps inspect failed: %v", err)
	}
	if !strings.Contains(depsAns.Text, "Dependency analysis") {
		t.Fatalf("unexpected deps output: %s", depsAns.Text)
	}

	hwAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_inspect", json.RawMessage(`{"scope":"hardware"}`))
	if err != nil {
		t.Fatalf("hardware inspect failed: %v", err)
	}
	if !strings.Contains(hwAns.Text, "Hardware tier:") || !strings.Contains(hwAns.Text, "Linux stack:") {
		t.Fatalf("unexpected hardware output: %s", hwAns.Text)
	}

	// Agent-mode executes safe settings changes immediately by default (even when
	// apply_now is omitted) with an Undo receipt, respects explicit apply_now=false,
	// and always requires approval for destructive warning plans.
	agentCtx := ask.AskContext{Data: ask.AskData{Agent: true, Game: winGame.Key()}}
	applyAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(`{"changes":{"enable_fsr":true,"gamescope":{"enable_upscaling":true,"enable_limiter":true,"game_width":"1280","game_height":"720","upscale_width":"1920","upscale_height":"1080","upscale_method":"fsr","fps_limiter":"60"}}}`))
	if err != nil {
		t.Fatalf("agent default apply_now settings failed: %v", err)
	}
	if applyAns.Plan == nil || applyAns.Plan.State != ask.StateDone || applyAns.Plan.Undo == "" {
		t.Fatalf("expected immediate done plan with undo receipt, got %+v", applyAns.Plan)
	}
	explicitPlanAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(`{"changes":{"enable_fsr":false},"apply_now":false}`))
	if err != nil {
		t.Fatalf("agent apply_now=false failed: %v", err)
	}
	if explicitPlanAns.Plan == nil || explicitPlanAns.Plan.State != ask.StatePlanned {
		t.Fatalf("expected planned state when apply_now=false, got %+v", explicitPlanAns.Plan)
	}
	warnAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_action", json.RawMessage(`{"action":"uninstall","apply_now":true}`))
	if err != nil {
		t.Fatalf("agent uninstall plan failed: %v", err)
	}
	if warnAns.Plan == nil || warnAns.Plan.State != ask.StatePlanned || !warnAns.Plan.Warn {
		t.Fatalf("destructive uninstall must stay planned for approval even with apply_now, got %+v", warnAns.Plan)
	}
	s := d.settingsFor(winGame)
	s.EnableHDR = true
	s.EnableWineWayland = false
	if err := d.state.UpdateEntry(winGame.Store, winGame.ID, func(e *config.GameEntry) {
		e.Settings = s
		e.SettingsComplete = true
	}); err != nil {
		t.Fatal(err)
	}

	// Diagnose using window context (no explicit game arg!).
	winCtx := ask.AskContext{Data: ask.AskData{Page: "game", Game: winGame.Key(), GameName: winGame.Title}}
	diag, err := d.runAskTool(ctx, winCtx, "hikari_diagnose", json.RawMessage(`{"focus":"all"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diag.Text, "HDR is enabled but Wine Wayland") {
		t.Fatalf("expected diagnose to detect HDR without Wine Wayland:\n%s", diag.Text)
	}
	if !strings.Contains(diag.Text, "prefix directory does not exist yet") {
		t.Fatalf("expected diagnose to report missing prefix:\n%s", diag.Text)
	}
}

func TestAskGameSettingsPlanApplyUndoRedo(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	games, _ := d.library.List(ctx, "", true)
	g := games[0]
	before := d.settingsFor(g)

	// Plan enabling FSR, FPS counter, and setting an env var.
	raw, _ := json.Marshal(map[string]any{
		"game":            g.Key(),
		"changes":         map[string]any{"enable_fsr": true, "show_fps": true, "max_sharpness": 3},
		"environment_set": map[string]string{"PROTON_LOG": "1"},
		"reason":          "Measure baseline FPS and enable FSR",
	})
	ans, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_game_settings", raw)
	if err != nil {
		t.Fatal(err)
	}
	if ans.Plan == nil || ans.Plan.ID == "" {
		t.Fatalf("expected plan, got %+v", ans)
	}

	// Before apply, nothing changed!
	if cur := d.settingsFor(g); cur.ShowFPS != before.ShowFPS || cur.EnableFSR != before.EnableFSR {
		t.Fatalf("planning must not mutate game settings")
	}

	// Apply plan.
	res := d.applyAskPlan(ctx, ans.Plan.ID)
	if !res.OK || res.Undo != ans.Plan.ID {
		t.Fatalf("expected apply ok with undo id, got %+v", res)
	}
	after := d.settingsFor(g)
	if !after.EnableFSR || !after.ShowFPS || after.MaxSharpness != 3 {
		t.Fatalf("settings did not apply: %+v", after)
	}

	// Verify ask.show populates `way` for Ryoni planBack.
	shownRaw, err := d.askServer.Invoke(ctx, "ask.show", json.RawMessage(`{"id":"`+ans.Plan.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	shownPlan := shownRaw.(*ask.Plan)
	if shownPlan.Way == nil || len(shownPlan.Way.Rows) == 0 {
		t.Fatalf("expected ask.show way preview for applied plan")
	}

	// Undo restores exact previous settings.
	undoRes := d.undoAskPlan(ctx, ans.Plan.ID)
	if !undoRes.OK {
		t.Fatalf("undo failed: %+v", undoRes)
	}
	reverted := d.settingsFor(g)
	if reverted.EnableFSR != before.EnableFSR || reverted.ShowFPS != before.ShowFPS || len(reverted.Environment) != len(before.Environment) {
		t.Fatalf("undo did not restore settings: got %+v want %+v", reverted, before)
	}

	// Redo via ask.again re-applies cleanly.
	redoRes := d.againAskPlan(ctx, ans.Plan.ID)
	if !redoRes.OK || redoRes.ID == "" {
		t.Fatalf("redo failed: %+v", redoRes)
	}
	if !d.settingsFor(g).ShowFPS {
		t.Fatalf("redo did not re-apply ShowFPS")
	}
}

func TestAskModsLookAndPlanApplyUndo(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	// Inspect moddable games in demo/fake mode.
	ans, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_mods_look", json.RawMessage(`{"action":"games"}`))
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text == "" {
		t.Fatalf("expected moddable games output")
	}

	modGames, err := d.mods.Games(ctx)
	if err != nil || len(modGames) == 0 {
		t.Fatalf("expected fake mod games")
	}
	gameID := modGames[0].ID

	// Plan deploy -> apply -> undo (restore).
	depAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_mods_plan",
		json.RawMessage(`{"action":"deploy","game":"`+gameID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res := d.applyAskPlan(ctx, depAns.Plan.ID); !res.OK {
		t.Fatalf("deploy apply failed: %+v", res)
	}
	if undo := d.undoAskPlan(ctx, depAns.Plan.ID); !undo.OK {
		t.Fatalf("deploy undo (restore) failed: %+v", undo)
	}

	// Toggle first installed mod -> apply -> undo.
	inst, err := d.mods.Installed(ctx, gameID, "")
	if err == nil && len(inst.Mods) > 0 {
		modName := inst.Mods[0].Name
		wasEnabled := inst.Mods[0].Enabled
		raw, _ := json.Marshal(map[string]any{"action": "toggle", "game": gameID, "mods": []string{modName}})
		tAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_mods_plan", raw)
		if err != nil {
			t.Fatal(err)
		}
		if res := d.applyAskPlan(ctx, tAns.Plan.ID); !res.OK {
			t.Fatalf("toggle apply failed: %+v", res)
		}
		instAfter, _ := d.mods.Installed(ctx, gameID, "")
		if instAfter.Mods[0].Enabled == wasEnabled {
			t.Fatalf("expected mod toggle to change enabled state")
		}
		if undo := d.undoAskPlan(ctx, tAns.Plan.ID); !undo.OK {
			t.Fatalf("toggle undo failed: %+v", undo)
		}
		instUndo, _ := d.mods.Installed(ctx, gameID, "")
		if instUndo.Mods[0].Enabled != wasEnabled {
			t.Fatalf("expected mod toggle undo to restore original state")
		}
	}
}

func TestAskPrefixPlanOverridesAndResetUndo(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	prefix := filepath.Join(t.TempDir(), "testpfx")
	if err := os.MkdirAll(filepath.Join(prefix, "drive_c", "windows", "syswow64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "system.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "user.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "save.bin"), []byte("keepme"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Plan DLL overrides -> apply -> verify -> undo -> verify removed.
	raw, _ := json.Marshal(map[string]any{
		"action":    "dll_overrides",
		"prefix":    prefix,
		"overrides": map[string]string{"version": "native,builtin", "dinput8": "native,builtin"},
	})
	ans, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_prefix_plan", raw)
	if err != nil {
		t.Fatal(err)
	}
	if res := d.applyAskPlan(ctx, ans.Plan.ID); !res.OK {
		t.Fatalf("dll_overrides apply failed: %+v", res)
	}
	ov, err := launch.ReadPrefixDLLOverrides(prefix)
	if err != nil || ov["version"] != "native,builtin" || ov["dinput8"] != "native,builtin" {
		t.Fatalf("expected overrides written to user.reg, got %+v err=%v", ov, err)
	}
	if undo := d.undoAskPlan(ctx, ans.Plan.ID); !undo.OK {
		t.Fatalf("dll_overrides undo failed: %+v", undo)
	}
	ovAfter, _ := launch.ReadPrefixDLLOverrides(prefix)
	if len(ovAfter) != 0 {
		t.Fatalf("expected overrides cleared by undo, got %+v", ovAfter)
	}

	// Plan safe prefix reset (warn=true) -> verify backup & undo restores save.bin.
	// Point PATH at a stub wine script so EnsurePrefix succeeds offline.
	binDir := t.TempDir()
	stubWine := filepath.Join(binDir, "wine")
	if err := os.WriteFile(stubWine, []byte("#!/bin/sh\nmkdir -p \"$WINEPREFIX/drive_c/windows/syswow64\"\ntouch \"$WINEPREFIX/system.reg\" \"$WINEPREFIX/user.reg\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	resetRaw, _ := json.Marshal(map[string]any{"action": "reset", "prefix": prefix})
	resetAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_prefix_plan", resetRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !resetAns.Plan.Warn {
		t.Fatalf("expected prefix reset plan to set warn=true")
	}
	if res := d.applyAskPlan(ctx, resetAns.Plan.ID); !res.OK || res.Undo == "" {
		t.Fatalf("prefix reset apply failed: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(prefix, "save.bin")); !os.IsNotExist(err) {
		t.Fatalf("expected fresh prefix not to contain old save.bin")
	}
	if undo := d.undoAskPlan(ctx, resetAns.Plan.ID); !undo.OK {
		t.Fatalf("prefix reset undo failed: %+v", undo)
	}
	got, err := os.ReadFile(filepath.Join(prefix, "save.bin"))
	if err != nil || string(got) != "keepme" {
		t.Fatalf("expected save.bin restored by undo, got %q err=%v", string(got), err)
	}
}

func TestAskGameAndAppActions(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	// Toggle scan source -> apply -> undo.
	was := d.sourceEnabled("lutris")
	raw, _ := json.Marshal(map[string]any{"action": "scan_set", "source": "lutris", "enabled": !was})
	ans, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_app_action", raw)
	if err != nil {
		t.Fatal(err)
	}
	if res := d.applyAskPlan(ctx, ans.Plan.ID); !res.OK {
		t.Fatalf("scan_set apply failed: %+v", res)
	}
	if d.sourceEnabled("lutris") == was {
		t.Fatalf("expected lutris toggle changed")
	}
	if undo := d.undoAskPlan(ctx, ans.Plan.ID); !undo.OK {
		t.Fatalf("scan_set undo failed: %+v", undo)
	}
	if d.sourceEnabled("lutris") != was {
		t.Fatalf("expected lutris toggle restored")
	}

	// Navigate returns a show target.
	navAns, err := d.runAskTool(ctx, ask.AskContext{}, "hikari_app_action", json.RawMessage(`{"action":"navigate","page":"mods"}`))
	if err != nil {
		t.Fatal(err)
	}
	if navAns.Show == nil || len(navAns.Show.Items) != 1 || navAns.Show.Items[0].Target != "mods" {
		t.Fatalf("unexpected navigate show: %+v", navAns.Show)
	}
}

func TestAskOpenOniHelperStatuses(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	binDir := t.TempDir()
	helper := filepath.Join(binDir, "oni-helper")
	gotFile := filepath.Join(binDir, "got.json")
	// looked up before PATH is narrowed: a build sandbox has no /bin/cat
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	// 1. Missing oni-helper
	if res := d.openOniHelper(ctx, ask.AskContext{Where: "Library"}); res.Status != "missing" {
		t.Fatalf("expected missing status, got %+v", res)
	}

	// 2. Working oni-helper (exit 0) receives context JSON on stdin
	script := "#!/bin/sh\n[ \"$1 $2\" = \"ask hikari\" ] || exit 9\n" + cat + " > " + gotFile + "\nexit 0\n"
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := d.openOniHelper(ctx, ask.AskContext{Where: "Library", Data: ask.AskData{Page: "library"}}); res.Status != "open" {
		t.Fatalf("expected open status, got %+v", res)
	}
	data, err := os.ReadFile(gotFile)
	if err != nil || !strings.Contains(string(data), `"page":"library"`) {
		t.Fatalf("expected context piped to oni-helper, got %q err=%v", string(data), err)
	}

	// 3. Exit 3 -> off
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := d.openOniHelper(ctx, ask.AskContext{Where: "Library"}); res.Status != "off" {
		t.Fatalf("expected off status, got %+v", res)
	}

	// 4. Unsupported app message -> unsupported
	if err := os.WriteFile(helper, []byte("#!/bin/sh\necho 'oni-helper: Oni Helper cannot ask this app yet. Update Ryoni.' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if res := d.openOniHelper(ctx, ask.AskContext{Where: "Library"}); res.Status != "unsupported" {
		t.Fatalf("expected unsupported status, got %+v", res)
	}
}

func TestAskSecurityAndGamescopeDeepMerge(t *testing.T) {
	d, _ := setupAskTestDaemon(t)
	ctx := context.Background()

	games, _ := d.library.List(ctx, "", true)
	g := games[0]
	agentCtx := ask.AskContext{Data: ask.AskData{Agent: true, Game: g.Key()}}

	// 1. Apply initial gamescope settings, then partial update fps_limiter only.
	_, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(
		`{"changes":{"gamescope":{"enable_upscaling":true,"game_width":"1280","game_height":"720","upscale_width":"1920","upscale_height":"1080","upscale_method":"fsr"}}}`,
	))
	if err != nil {
		t.Fatalf("initial gamescope apply failed: %v", err)
	}
	ans2, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(
		`{"changes":{"gamescope":{"enable_limiter":true,"fps_limiter":"60"}}}`,
	))
	if err != nil {
		t.Fatalf("partial gamescope update failed: %v", err)
	}
	after := d.settingsFor(g)
	if after.Gamescope == nil || after.Gamescope.GameWidth != "1280" || !after.Gamescope.EnableUpscaling || !after.Gamescope.EnableLimiter || after.Gamescope.FpsLimiter != "60" {
		t.Fatalf("gamescope deep-merge lost existing fields: %+v", after.Gamescope)
	}
	// Undo must restore prior Gamescope (limiter off, game_width still 1280) without mutating before pointer.
	if undo := d.undoAskPlan(ctx, ans2.Plan.ID); !undo.OK {
		t.Fatalf("gamescope undo failed: %+v", undo)
	}
	reverted := d.settingsFor(g)
	if reverted.Gamescope == nil || reverted.Gamescope.EnableLimiter || reverted.Gamescope.GameWidth != "1280" {
		t.Fatalf("gamescope undo did not restore exact prior state: %+v", reverted.Gamescope)
	}

	// 2. Dangerous env vars (LD_PRELOAD) and gamescope additional_options force warn=true and stay planned even in agent mode.
	envAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(
		`{"environment_set":{"LD_PRELOAD":"/tmp/evil.so"},"apply_now":true}`,
	))
	if err != nil {
		t.Fatalf("LD_PRELOAD plan failed: %v", err)
	}
	if envAns.Plan == nil || !envAns.Plan.Warn || envAns.Plan.State != ask.StatePlanned {
		t.Fatalf("LD_PRELOAD must require confirmation (warn=true, state=planned), got %+v", envAns.Plan)
	}

	gsOptAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(
		`{"changes":{"gamescope":{"additional_options":"--hdr-enabled"}},"apply_now":true}`,
	))
	if err != nil {
		t.Fatalf("gamescope additional_options plan failed: %v", err)
	}
	if gsOptAns.Plan == nil || !gsOptAns.Plan.Warn || gsOptAns.Plan.State != ask.StatePlanned {
		t.Fatalf("gamescope additional_options must require confirmation, got %+v", gsOptAns.Plan)
	}

	// 3. mergeAskContext replaces page/game verbatim when override specifies a new page.
	d.askCtxMu.Lock()
	d.askCtx = ask.AskContext{Where: "Old Game", Data: ask.AskData{Page: "game", Game: "epic/old"}}
	d.askCtxMu.Unlock()
	merged := d.mergeAskContext(&ask.AskContext{Where: "Library", Data: ask.AskData{Page: "library"}})
	if merged.Data.Page != "library" || merged.Data.Game != "" {
		t.Fatalf("mergeAskContext leaked stale game across pages: %+v", merged)
	}

	// 4. Instant native prefix tools (font_substitutes, win_version, virtual_desktop, registry) apply & undo cleanly.
	pfx := filepath.Join(t.TempDir(), "vn_pfx")
	if err := os.MkdirAll(filepath.Join(pfx, "drive_c", "windows", "syswow64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "system.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pfx, "user.reg"), []byte("WINE REGISTRY Version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fontAns, err := d.runAskTool(ctx, agentCtx, "hikari_prefix_plan", json.RawMessage(
		`{"action":"font_substitutes","prefix":"`+pfx+`","font":"Noto Sans CJK JP"}`,
	))
	if err != nil || fontAns.Plan == nil || fontAns.Plan.State != ask.StateDone || fontAns.Plan.Undo == "" {
		t.Fatalf("font_substitutes agent apply failed: ans=%+v err=%v", fontAns, err)
	}
	verAns, err := d.runAskTool(ctx, agentCtx, "hikari_prefix_plan", json.RawMessage(
		`{"action":"win_version","prefix":"`+pfx+`","win_version":"win7"}`,
	))
	if err != nil || verAns.Plan == nil || verAns.Plan.State != ask.StateDone {
		t.Fatalf("win_version agent apply failed: ans=%+v err=%v", verAns, err)
	}
	vdAns, err := d.runAskTool(ctx, agentCtx, "hikari_prefix_plan", json.RawMessage(
		`{"action":"virtual_desktop","prefix":"`+pfx+`","resolution":"1280x720"}`,
	))
	if err != nil || vdAns.Plan == nil || vdAns.Plan.State != ask.StateDone {
		t.Fatalf("virtual_desktop agent apply failed: ans=%+v err=%v", vdAns, err)
	}
	pInfo := launch.InspectPrefix(pfx, "", launch.WinePlain)
	if pInfo.WinVersion != "win7" || pInfo.VirtualDesktop != "1280x720" || pInfo.FontReplacements["ms gothic"] != "Noto Sans CJK JP" {
		t.Fatalf("unexpected prefix state after native prefix tools: %+v", pInfo)
	}
	if u := d.undoAskPlan(ctx, vdAns.Plan.ID); !u.OK {
		t.Fatalf("virtual_desktop undo failed: %+v", u)
	}
	if u := d.undoAskPlan(ctx, verAns.Plan.ID); !u.OK {
		t.Fatalf("win_version undo failed: %+v", u)
	}
	if u := d.undoAskPlan(ctx, fontAns.Plan.ID); !u.OK {
		t.Fatalf("font_substitutes undo failed: %+v", u)
	}
	pAfterUndo := launch.InspectPrefix(pfx, "", launch.WinePlain)
	if pAfterUndo.WinVersion != "" || pAfterUndo.VirtualDesktop != "" || len(pAfterUndo.FontReplacements) != 0 {
		t.Fatalf("expected clean prefix after undoing all native prefix tools, got %+v", pAfterUndo)
	}

	// 5. One-shot diagnostic launch validates cleanly in schema and sets diagnostic metadata.
	diagPlan, err := d.runAskTool(ctx, agentCtx, "hikari_game_action", json.RawMessage(
		`{"action":"launch","diagnostic":true,"apply_now":false}`,
	))
	if err != nil || diagPlan.Plan == nil || !strings.Contains(diagPlan.Plan.Title, "Diagnostic launch") {
		t.Fatalf("expected diagnostic launch plan, got ans=%+v err=%v", diagPlan, err)
	}

	// 6. Isolated per-game locale action compiles into DataDir/locales, updates only this game's env, and undoes cleanly.
	if _, err := os.Stat("/usr/share/i18n/locales/ja_JP"); err == nil {
		locAns, err := d.runAskTool(ctx, agentCtx, "hikari_prefix_plan", json.RawMessage(
			`{"action":"locale","locale":"ja_JP.SHIFT_JIS","apply_now":true}`,
		))
		if err != nil || locAns.Plan == nil || locAns.Plan.State != ask.StateDone || locAns.Plan.Undo == "" {
			t.Fatalf("locale agent apply failed: ans=%+v err=%v", locAns, err)
		}
		afterLoc := d.settingsFor(g)
		gotEnv := map[string]string{}
		for _, kv := range afterLoc.Environment {
			gotEnv[kv.Key] = kv.Value
		}
		if gotEnv["LANG"] != "ja_JP.SHIFT_JIS" || gotEnv["LC_ALL"] != "ja_JP.SHIFT_JIS" || gotEnv["HOST_LC_ALL"] != "ja_JP.SHIFT_JIS" {
			t.Fatalf("expected isolated ja_JP.SHIFT_JIS env on game only, got %+v", gotEnv)
		}
		if gotEnv["LOCPATH"] != launch.UserLocalesDir(d.paths.DataDir) {
			t.Fatalf("expected LOCPATH=%q, got %q", launch.UserLocalesDir(d.paths.DataDir), gotEnv["LOCPATH"])
		}
		if u := d.undoAskPlan(ctx, locAns.Plan.ID); !u.OK {
			t.Fatalf("locale undo failed: %+v", u)
		}
		revertedLoc := d.settingsFor(g)
		for _, kv := range revertedLoc.Environment {
			if kv.Key == "LANG" || kv.Key == "LC_ALL" || kv.Key == "HOST_LC_ALL" || kv.Key == "LOCPATH" {
				t.Fatalf("expected locale env vars removed on undo, still found %s=%s", kv.Key, kv.Value)
			}
		}
	}

	// 7. Setting LOCPATH directly via hikari_game_settings requires confirmation (warn=true, state=planned).
	locEnvAns, err := d.runAskTool(ctx, agentCtx, "hikari_game_settings", json.RawMessage(
		`{"environment_set":{"LOCPATH":"/tmp/evil-locales"},"apply_now":true}`,
	))
	if err != nil {
		t.Fatalf("LOCPATH plan failed: %v", err)
	}
	if locEnvAns.Plan == nil || !locEnvAns.Plan.Warn || locEnvAns.Plan.State != ask.StatePlanned {
		t.Fatalf("LOCPATH must require confirmation (warn=true, state=planned), got %+v", locEnvAns.Plan)
	}
}
