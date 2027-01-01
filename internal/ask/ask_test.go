package ask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestToolSpecRyoniContract(t *testing.T) {
	tools := Tools()
	if len(tools) == 0 || len(tools) > 8 {
		t.Fatalf("Ryoni requires 1..8 tools, got %d", len(tools))
	}
	nameRe := regexp.MustCompile(`^hikari_[a-z0-9_]{1,40}$`)
	seen := map[string]bool{}
	for _, tool := range tools {
		if !nameRe.MatchString(tool.Name) {
			t.Fatalf("tool name %q violates Ryoni pattern", tool.Name)
		}
		if seen[tool.Name] {
			t.Fatalf("duplicate tool %q", tool.Name)
		}
		seen[tool.Name] = true
		if tool.Schema["type"] != "object" {
			t.Fatalf("tool %s schema type must be object", tool.Name)
		}
	}
}

func TestStoreAndFormatLimits(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "jobs"))
	plan := &Plan{
		Tool:  "hikari_game_settings",
		Says:  strings.Repeat("a", 120),
		Yes:   strings.Repeat("b", 40),
		Notes: []string{"First note", "Second note with\nnewline"},
		Changes: []Change{{
			Kind:  "game.settings",
			Label: "FSR\tsetting",
			From:  "off",
			To:    "on",
		}},
	}
	if err := store.Create(plan); err != nil {
		t.Fatal(err)
	}
	if !IDPattern.MatchString(plan.ID) {
		t.Fatalf("unexpected plan id %q", plan.ID)
	}
	loaded, err := store.Load(plan.ID)
	if err != nil || loaded.ID != plan.ID {
		t.Fatalf("failed to reload plan: %v", err)
	}

	view := FormatPlanView(loaded)
	if len([]rune(view.Title)) > 80 {
		t.Fatalf("title exceeds 80 runes: %d", len([]rune(view.Title)))
	}
	if len([]rune(view.Yes)) > 24 {
		t.Fatalf("yes exceeds 24 runes: %d", len([]rune(view.Yes)))
	}
	if strings.ContainsAny(view.Rows[0].Label, "\t\n") {
		t.Fatalf("control character leaked into row label: %q", view.Rows[0].Label)
	}

	lock, err := store.Lock(plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Lock(plan.ID); err == nil {
		t.Fatalf("expected second lock on same plan to fail")
	}
	_ = lock.Close()

	if !store.Drop(plan.ID) {
		t.Fatalf("expected Drop to succeed")
	}
	if _, err := store.Load(plan.ID); err == nil {
		t.Fatalf("expected dropped plan to be gone")
	}
}

type fakeMCPHandler struct {
	lastTool string
	lastArgs json.RawMessage
	answer   ToolAnswer
	err      error
}

func (f *fakeMCPHandler) Instructions(context.Context) string { return "test instructions" }
func (f *fakeMCPHandler) CallTool(_ context.Context, name string, args json.RawMessage) (ToolAnswer, error) {
	f.lastTool = name
	f.lastArgs = args
	return f.answer, f.err
}

func TestServeMCPProtocolAndCoercion(t *testing.T) {
	h := &fakeMCPHandler{
		answer: ToolAnswer{
			Text: "Plan ABCDEF234567: Toggle mod",
			Plan: &PlanView{
				ID: "ABCDEF234567", Title: "Toggle mod", Yes: "Apply",
				Rows: []PlanRow{{Label: "CET", From: "off", To: "on"}}, Total: 1,
			},
		},
	}

	reqs := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hikari_mods_plan","arguments":{"action":"enable","game":"cyberpunk","mods":"CET","deploy_after":"true"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"hikari_mods_plan","arguments":{"action":"enable","bogus":1}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeMCP(context.Background(), strings.NewReader(reqs), &out, h); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected 4 JSON-RPC replies, got %d:\n%s", len(lines), out.String())
	}
	byID := map[int]string{}
	for _, line := range lines {
		var hdr struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(line), &hdr); err != nil {
			t.Fatal(err)
		}
		byID[hdr.ID] = line
	}

	// 1. initialize advertises ryoku/places and instructions.
	var r1 map[string]any
	if err := json.Unmarshal([]byte(byID[1]), &r1); err != nil {
		t.Fatal(err)
	}
	res1 := r1["result"].(map[string]any)
	if res1["instructions"] != "test instructions" {
		t.Fatalf("unexpected instructions: %v", res1["instructions"])
	}
	caps := res1["capabilities"].(map[string]any)
	exp := caps["experimental"].(map[string]any)
	if _, ok := exp["ryoku/places"]; !ok {
		t.Fatalf("missing ryoku/places experimental capability")
	}

	// 2. tools/list returns <= 8 readOnlyHint tools.
	var r2 struct {
		Result struct {
			Tools []struct {
				Name        string          `json:"name"`
				Annotations map[string]bool `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(byID[2]), &r2); err != nil {
		t.Fatal(err)
	}
	if len(r2.Result.Tools) != 8 {
		t.Fatalf("expected 8 tools, got %d", len(r2.Result.Tools))
	}
	for _, tool := range r2.Result.Tools {
		if !tool.Annotations["readOnlyHint"] {
			t.Fatalf("tool %s must have readOnlyHint=true", tool.Name)
		}
	}

	// 3. Coercion turned "CET" into ["CET"] and "true" into true.
	var gotArgs struct {
		Mods        []string `json:"mods"`
		DeployAfter bool     `json:"deploy_after"`
	}
	if err := json.Unmarshal(h.lastArgs, &gotArgs); err != nil {
		t.Fatal(err)
	}
	if len(gotArgs.Mods) != 1 || gotArgs.Mods[0] != "CET" || !gotArgs.DeployAfter {
		t.Fatalf("expected coerced args, got %s", string(h.lastArgs))
	}

	// 4. Unknown argument on plan tool gets Ryoni's "No plan was made" prefix.
	if !strings.Contains(byID[4], "No plan was made and nothing will change.") {
		t.Fatalf("expected plan error prefix, got %s", byID[4])
	}

	// PlainWhy error phrasing.
	h.err = PlainWhy("Nothing in mod health is fixable by a redeploy.")
	var out2 bytes.Buffer
	reqPlain := `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"hikari_mods_plan","arguments":{"action":"repair","game":"cyberpunk"}}}` + "\n"
	if err := ServeMCP(context.Background(), strings.NewReader(reqPlain), &out2, h); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), "Say this to the person and add nothing:") {
		t.Fatalf("expected PlainWhy phrasing, got %s", out2.String())
	}
}

func TestNamelessSanitizesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	err := Nameless(errors.New("cannot open " + filepath.Join(home, "Games", "foo.exe")))
	if strings.Contains(err.Error(), home) || !strings.Contains(err.Error(), "~/Games/foo.exe") {
		t.Fatalf("expected home redacted to ~, got %q", err.Error())
	}
}

func TestCoerceAndValidateArgsExtended(t *testing.T) {
	var settingsTool, inspectTool, modsTool ToolSpec
	for _, ts := range Tools() {
		switch ts.Name {
		case "hikari_game_settings":
			settingsTool = ts
		case "hikari_inspect":
			inspectTool = ts
		case "hikari_mods_plan":
			modsTool = ts
		}
	}

	// JSON-stringified changes object and typed properties exist.
	chProp := settingsTool.Schema["properties"].(map[string]any)["changes"].(map[string]any)
	if chProp["properties"] == nil {
		t.Fatal("expected hikari_game_settings.changes to declare typed properties")
	}
	coerced, err := CoerceAndValidateArgs(settingsTool, json.RawMessage(`{"changes":"{\"enable_fsr\":true}","game":null}`))
	if err != nil {
		t.Fatalf("unexpected error coercing stringified object: %v", err)
	}
	if !strings.Contains(string(coerced), `"changes":{"enable_fsr":true}`) || strings.Contains(string(coerced), `"game"`) {
		t.Fatalf("unexpected coerced output: %s", string(coerced))
	}

	// Friendly error when a game setting is passed at top level.
	if _, err := CoerceAndValidateArgs(settingsTool, json.RawMessage(`{"enable_fsr":true}`)); err == nil || !strings.Contains(err.Error(), `inside "changes"`) {
		t.Fatalf("expected helpful nested-field error, got %v", err)
	}

	// Enum validation rejects invalid values with allowed choices.
	if _, err := CoerceAndValidateArgs(inspectTool, json.RawMessage(`{"scope":"bogus"}`)); err == nil || !strings.Contains(err.Error(), "overview") {
		t.Fatalf("expected enum error listing choices, got %v", err)
	}

	// JSON-stringified array & "on"/"off" boolean coercion.
	modsCoerced, err := CoerceAndValidateArgs(modsTool, json.RawMessage(`{"action":"enable","mods":"[\"CET\",\"RED4ext\"]","deploy_after":"on"}`))
	if err != nil {
		t.Fatalf("unexpected coercion error: %v", err)
	}
	var parsed struct {
		Mods        []string `json:"mods"`
		DeployAfter bool     `json:"deploy_after"`
	}
	if err := json.Unmarshal(modsCoerced, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.Mods) != 2 || parsed.Mods[0] != "CET" || !parsed.DeployAfter {
		t.Fatalf("unexpected parsed mods args: %+v", parsed)
	}
}

func TestHistoryStoreCRUDAndPrune(t *testing.T) {
	store := NewHistoryStore(t.TempDir())
	rec := &ChatRecord{
		ContextLabel: "Cyberpunk 2077",
		Game:         "epic/cyberpunk",
		Messages: []ChatMessage{
			{Role: "user", Content: "Fix launch crash with Proton"},
			{Role: "assistant", Content: "Switching to GE-Proton should help."},
		},
		Entries: []json.RawMessage{json.RawMessage(`{"kind":"user","text":"Fix launch crash with Proton"}`)},
	}
	if err := store.Save(rec); err != nil {
		t.Fatal(err)
	}
	if !IDPattern.MatchString(rec.ID) || rec.Title != "Fix launch crash with Proton" {
		t.Fatalf("unexpected saved record: %+v", rec)
	}

	list, err := store.List()
	if err != nil || len(list) != 1 || list[0].ID != rec.ID || list[0].Count != 2 {
		t.Fatalf("unexpected list result: %+v (err=%v)", list, err)
	}

	loaded, err := store.Load(rec.ID)
	if err != nil || loaded.Game != "epic/cyberpunk" || len(loaded.Entries) != 1 {
		t.Fatalf("unexpected loaded record: %+v (err=%v)", loaded, err)
	}

	if !store.Delete(rec.ID) {
		t.Fatal("expected Delete to return true")
	}
	if _, err := store.Load(rec.ID); err == nil {
		t.Fatal("expected Load after Delete to fail")
	}
}

func TestExtractSuggestions(t *testing.T) {
	raw := "Fixed **Kikokugai** and verified it launches cleanly.\n\n<suggestions>\n- Optimize settings for my hardware\n- Enable MangoHud to check frametimes\n* Check mod health & loaders\n- Extra fourth item ignored\n</suggestions>\n"
	clean, sugs := ExtractSuggestions(raw)
	if clean != "Fixed **Kikokugai** and verified it launches cleanly." {
		t.Fatalf("unexpected clean text: %q", clean)
	}
	if len(sugs) != 3 || sugs[0] != "Optimize settings for my hardware" || sugs[1] != "Enable MangoHud to check frametimes" || sugs[2] != "Check mod health & loaders" {
		t.Fatalf("unexpected suggestions: %#v", sugs)
	}

	// Unclosed trailing tag from interrupted stream still strips cleanly.
	partial := "Done updating settings.\n<suggestions>\n1. Launch and verify performance"
	clean2, sugs2 := ExtractSuggestions(partial)
	if clean2 != "Done updating settings." || len(sugs2) != 1 || sugs2[0] != "Launch and verify performance" {
		t.Fatalf("unexpected partial result: clean=%q sugs=%#v", clean2, sugs2)
	}

	// <suggestions> inside a fenced code block must NOT be stripped.
	fenced := "Example markup:\n```xml\n<suggestions>\n- Fake item\n</suggestions>\n```\n"
	clean3, sugs3 := ExtractSuggestions(fenced)
	if len(sugs3) != 0 || clean3 != fenced {
		t.Fatalf("fenced code block should not be stripped: clean=%q sugs=%#v", clean3, sugs3)
	}

	// Earlier prose mention followed by trailing <suggestions> strips only the trailing block.
	mixed := "I will put follow-ups inside <suggestions> tags.\n\n<suggestions>\n- Run prefix repair\n</suggestions>"
	clean4, sugs4 := ExtractSuggestions(mixed)
	if clean4 != "I will put follow-ups inside <suggestions> tags." || len(sugs4) != 1 || sugs4[0] != "Run prefix repair" {
		t.Fatalf("unexpected mixed result: clean=%q sugs=%#v", clean4, sugs4)
	}
}

func TestCoerceAndValidateArgsStrictAndNested(t *testing.T) {
	var settingsTool, diagnoseTool ToolSpec
	for _, ts := range Tools() {
		switch ts.Name {
		case "hikari_game_settings":
			settingsTool = ts
		case "hikari_diagnose":
			diagnoseTool = ts
		}
	}

	// Strict integer parsing rejects boolean/object strings.
	if _, err := CoerceAndValidateArgs(diagnoseTool, json.RawMessage(`{"tail_lines":"true"}`)); err == nil {
		t.Fatal("expected error coercing 'true' to integer")
	}
	if _, err := CoerceAndValidateArgs(diagnoseTool, json.RawMessage(`{"tail_lines":"{}"}`)); err == nil {
		t.Fatal("expected error coercing '{}' to integer")
	}

	// Nested gamescope enum and unknown-property validation.
	if _, err := CoerceAndValidateArgs(settingsTool, json.RawMessage(`{"changes":{"gamescope":{"upscale_method":"dlss"}}}`)); err == nil {
		t.Fatal("expected error on invalid gamescope upscale_method")
	}
	if _, err := CoerceAndValidateArgs(settingsTool, json.RawMessage(`{"changes":{"gamescope":{"bogus_flag":true}}}`)); err == nil {
		t.Fatal("expected error on unknown nested gamescope field")
	}
	if _, err := CoerceAndValidateArgs(settingsTool, json.RawMessage(`{"changes":{"gamescope":{"upscale_method":"fsr","enable_limiter":"true"}}}`)); err != nil {
		t.Fatalf("expected valid nested gamescope args, got %v", err)
	}
}

func TestStoreDropRefusesRunningPlan(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "jobs"))
	plan := &Plan{
		Tool:    "hikari_game_settings",
		Says:    "Running plan",
		Yes:     "Apply",
		Changes: []Change{{Kind: "game.settings", Label: "FSR", From: "off", To: "on"}},
	}
	if err := store.Create(plan); err != nil {
		t.Fatal(err)
	}
	plan.State = StateRunning
	if err := store.Save(plan); err != nil {
		t.Fatal(err)
	}
	if store.Drop(plan.ID) {
		t.Fatal("expected Store.Drop to refuse dropping a StateRunning plan")
	}
	if _, err := store.Load(plan.ID); err != nil {
		t.Fatalf("running plan should still exist after refused Drop: %v", err)
	}
}

// Regression: Store.Drop and pruneLocked left orphaned <id>.lock files behind.
func TestStoreDropAndPruneRemoveLockFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "jobs")
	store := NewStore(dir)

	p1 := &Plan{Tool: "hikari_game_settings", Says: "Drop me", Yes: "Apply"}
	if err := store.Create(p1); err != nil {
		t.Fatal(err)
	}
	lock, err := store.Lock(p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = lock.Close()
	if !store.Drop(p1.ID) {
		t.Fatal("expected Drop to succeed")
	}
	if _, err := os.Stat(filepath.Join(dir, p1.ID+".lock")); !os.IsNotExist(err) {
		t.Fatalf("expected Drop to remove %s.lock, got err=%v", p1.ID, err)
	}

	p2 := &Plan{Tool: "hikari_game_settings", Says: "Stale plan", Yes: "Apply"}
	if err := store.Create(p2); err != nil {
		t.Fatal(err)
	}
	if lock2, err := store.Lock(p2.ID); err != nil {
		t.Fatal(err)
	} else {
		_ = lock2.Close()
	}
	old := time.Now().Add(-(PlanUnusedTTL + time.Hour))
	if err := os.Chtimes(filepath.Join(dir, p2.ID+".json"), old, old); err != nil {
		t.Fatal(err)
	}
	p3 := &Plan{Tool: "hikari_game_settings", Says: "Trigger prune", Yes: "Apply"}
	if err := store.Create(p3); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, p2.ID+".json")); !os.IsNotExist(err) {
		t.Fatalf("expected pruneLocked to remove stale %s.json", p2.ID)
	}
	if _, err := os.Stat(filepath.Join(dir, p2.ID+".lock")); !os.IsNotExist(err) {
		t.Fatalf("expected pruneLocked to remove stale %s.lock, got err=%v", p2.ID, err)
	}
}
