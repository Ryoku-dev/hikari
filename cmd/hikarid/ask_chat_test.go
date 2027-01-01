package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hikari/internal/api"
)

func TestAskChatModelsStreamAndActivity(t *testing.T) {
	d, srv := setupAskTestDaemon(t)

	// Configure fake Oni Helper settings so defaultAskModel picks ryoni/pool/free.
	cfgDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "oni-helper")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"),
		[]byte(`{"helper":{"on":true,"target":{"harness":"ryoni","provider":"pool","model":"free"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Fake ryoku-ryoni-engine script supporting `oni-helper models` and `oni-helper` streaming.
	fakeEngine := filepath.Join(t.TempDir(), "fake-ryoni-engine")
	script := `#!/bin/sh
if [ "$1" = "oni-helper" ] && [ "$2" = "models" ]; then
  echo '[{"harness":"ryoni","provider":"pool","model":"auto","name":"Ryoni Auto"},{"harness":"ryoni","provider":"pool","model":"free","name":"Ryoni Free"}]'
  exit 0
fi
if [ "$1" = "oni-helper" ]; then
  cat >/dev/null
  echo '{"tool":"hikari_diagnose","ok":true}'
  echo '{"from":"Ryoni Free"}'
  echo '{"delta":"Checked the game. "}'
  echo '{"delta":"Ready to apply fix."}'
  echo '{"done":true}'
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeEngine, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", fakeEngine)

	sock := filepath.Join(t.TempDir(), "hikari.sock")
	ln, err := srv.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx, ln) }()
	defer ln.Close()

	client, err := api.Dial(sock)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// 1. ask.models returns models and picks saved default (free).
	var mRes struct {
		Models   []AskModel `json:"models"`
		Selected AskModel   `json:"selected"`
	}
	if err := client.Call("ask.models", map[string]any{}, &mRes); err != nil {
		t.Fatal(err)
	}
	if len(mRes.Models) != 2 || mRes.Selected.Model != "free" || mRes.Selected.Name != "Ryoni Free" {
		t.Fatalf("unexpected ask.models result: %+v", mRes)
	}

	// 2. Subscribe to ask.stream and ask.activity, start ask.chat, and verify frames arrive.
	if err := client.Subscribe("ask.stream", "ask.activity"); err != nil {
		t.Fatal(err)
	}
	var frames []map[string]any
	var activities []map[string]any
	doneCh := make(chan struct{}, 1)
	client.OnEvent = func(method string, params json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(params, &m)
		if method == "ask.stream" {
			frames = append(frames, m)
			if m["done"] == true {
				select {
				case doneCh <- struct{}{}:
				default:
				}
			}
		} else if method == "ask.activity" {
			activities = append(activities, m)
		}
	}

	var chatRes struct {
		Turn  string `json:"turn"`
		Model string `json:"model"`
	}
	if err := client.Call("ask.chat", map[string]any{
		"messages": []AskMessage{{Role: "user", Content: "Why won't my game launch?"}},
	}, &chatRes); err != nil {
		t.Fatal(err)
	}
	if chatRes.Turn == "" || chatRes.Model != "free" {
		t.Fatalf("unexpected ask.chat response: %+v", chatRes)
	}

	// Pump events until done frame arrives.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, _ = client.AwaitEvent("ask.stream", 200*time.Millisecond)
		select {
		case <-doneCh:
			goto gotDone
		default:
		}
	}
	t.Fatalf("timed out waiting for ask.stream done; got frames: %+v", frames)
gotDone:
	var joined strings.Builder
	sawTool := false
	for _, f := range frames {
		if f["tool"] == "hikari_diagnose" {
			sawTool = true
		}
		if s, ok := f["delta"].(string); ok {
			joined.WriteString(s)
		}
	}
	if !sawTool || joined.String() != "Checked the game. Ready to apply fix." {
		t.Fatalf("unexpected streamed frames: sawTool=%v text=%q frames=%+v", sawTool, joined.String(), frames)
	}

	// 3. Direct ask.tool emits live ask.activity start + done events with readable title.
	var toolOut json.RawMessage
	if err := client.Call("ask.tool", map[string]any{
		"name":      "hikari_inspect",
		"arguments": map[string]any{"scope": "overview"},
	}, &toolOut); err != nil {
		t.Fatal(err)
	}
	_, _ = client.AwaitEvent("ask.activity", 500*time.Millisecond)
	_, _ = client.AwaitEvent("ask.activity", 500*time.Millisecond)
	if len(activities) < 2 {
		t.Fatalf("expected start and done ask.activity events, got %+v", activities)
	}
	if activities[0]["phase"] != "start" || activities[0]["title"] != "Inspecting Hikari overview" {
		t.Fatalf("unexpected start activity: %+v", activities[0])
	}
	if activities[1]["phase"] != "done" || activities[1]["ok"] != true {
		t.Fatalf("unexpected done activity: %+v", activities[1])
	}
	_ = d
}

func TestAskChatCancel(t *testing.T) {
	_, srv := setupAskTestDaemon(t)

	slowEngine := filepath.Join(t.TempDir(), "slow-ryoni-engine")
	if err := os.WriteFile(slowEngine, []byte("#!/bin/sh\ncat >/dev/null\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", slowEngine)

	raw, _ := json.Marshal(map[string]any{
		"harness": "ryoni", "provider": "pool", "model": "free",
		"messages": []AskMessage{{Role: "user", Content: "check mods"}},
	})
	if _, err := srv.Invoke(context.Background(), "ask.chat", raw); err != nil {
		t.Fatal(err)
	}
	res, err := srv.Invoke(context.Background(), "ask.cancel", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	m := res.(map[string]any)
	if m["canceled"] != true {
		t.Fatalf("expected canceled=true, got %+v", m)
	}
}

func TestAskChatsRPCs(t *testing.T) {
	_, srv := setupAskTestDaemon(t)
	ctx := context.Background()

	// Save a conversation and read it back via list/get/delete.
	savePayload, _ := json.Marshal(map[string]any{
		"context_label": "Cyberpunk 2077",
		"game":          "epic/cyberpunk",
		"messages": []map[string]string{
			{"role": "user", "content": "Check my mod load order"},
			{"role": "assistant", "content": "No conflicts found."},
		},
		"entries": []map[string]any{
			{"id": "u-1", "kind": "user", "text": "Check my mod load order"},
			{"id": "a-1", "kind": "assistant", "text": "No conflicts found.", "streaming": false},
		},
	})
	savedAny, err := srv.Invoke(ctx, "ask.chats.save", savePayload)
	if err != nil {
		t.Fatal(err)
	}
	savedBytes, _ := json.Marshal(savedAny)
	var saved struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(savedBytes, &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ID == "" || saved.Title != "Check my mod load order" {
		t.Fatalf("unexpected saved chat: %+v", saved)
	}

	listedAny, err := srv.Invoke(ctx, "ask.chats.list", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	listedBytes, _ := json.Marshal(listedAny)
	if !strings.Contains(string(listedBytes), saved.ID) {
		t.Fatalf("expected saved chat in list, got %s", string(listedBytes))
	}

	getPayload, _ := json.Marshal(map[string]any{"id": saved.ID})
	if _, err := srv.Invoke(ctx, "ask.chats.get", getPayload); err != nil {
		t.Fatalf("expected get to succeed, got %v", err)
	}
	if _, err := srv.Invoke(ctx, "ask.chats.delete", getPayload); err != nil {
		t.Fatalf("expected delete to succeed, got %v", err)
	}
	if _, err := srv.Invoke(ctx, "ask.chats.get", getPayload); err == nil {
		t.Fatal("expected deleted chat get to fail")
	}
}

func TestDiagnoseLogHelpers(t *testing.T) {
	lines := []string{
		"info: Vulkan initialized",
		"err: AudioEndpointBuilder assertion failed in wineaudio",
		"warn: OpenXR: Unable to get required Vulkan instance extensions size",
		"info: D3D9: VK_FORMAT_D24_UNORM_S8_UINT -> VK_FORMAT_D32_SFLOAT_S8_UINT",
		"info: D3D9: VK_FORMAT_D24_UNORM_S8_UINT -> VK_FORMAT_D32_SFLOAT_S8_UINT",
		"info: D3D9: VK_FORMAT_D24_UNORM_S8_UINT -> VK_FORMAT_D32_SFLOAT_S8_UINT",
		"info: Process set as DPI aware",
	}
	notable := findNotableLogLines(lines, 10)
	if len(notable) != 1 || !strings.Contains(notable[0], "AudioEndpointBuilder") {
		t.Fatalf("expected only AudioEndpointBuilder error, got %+v", notable)
	}
	deduped := dedupeConsecutiveLines(lines)
	joined := strings.Join(deduped, "\n")
	if !strings.Contains(joined, "(x3)") {
		t.Fatalf("expected collapsed repeat marker, got:\n%s", joined)
	}
}

func TestAskConcurrentChatsDoNotKillEachOther(t *testing.T) {
	d, srv := setupAskTestDaemon(t)

	slowEngine := filepath.Join(t.TempDir(), "slow-concurrent-engine")
	script := `#!/bin/sh
cat >/dev/null
sleep 0.35
echo '{"delta":"Finished background reply."}'
echo '{"done":true}'
`
	if err := os.WriteFile(slowEngine, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", slowEngine)

	raw1, _ := json.Marshal(map[string]any{
		"harness": "ryoni", "provider": "pool", "model": "free",
		"messages": []AskMessage{{Role: "user", Content: "First chat prompt"}},
	})
	raw2, _ := json.Marshal(map[string]any{
		"harness": "ryoni", "provider": "pool", "model": "free",
		"messages": []AskMessage{{Role: "user", Content: "Second chat prompt"}},
	})
	r1Any, err := srv.Invoke(context.Background(), "ask.chat", raw1)
	if err != nil {
		t.Fatalf("chat 1 failed to start: %v", err)
	}
	r2Any, err := srv.Invoke(context.Background(), "ask.chat", raw2)
	if err != nil {
		t.Fatalf("chat 2 should run concurrently with chat 1, got: %v", err)
	}
	r1 := r1Any.(map[string]any)
	r2 := r2Any.(map[string]any)
	c1, c2 := r1["chat_id"].(string), r2["chat_id"].(string)
	if c1 == "" || c2 == "" || c1 == c2 {
		t.Fatalf("expected distinct assigned chat IDs, got %q and %q", c1, c2)
	}

	// Both turns must be listed as active simultaneously.
	if len(d.activeTurnList()) != 2 {
		t.Fatalf("expected 2 concurrent active turns, got %d", len(d.activeTurnList()))
	}

	// Wait for both to finish and verify both saved their assistant reply.
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && len(d.activeTurnList()) > 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if len(d.activeTurnList()) != 0 {
		t.Fatalf("expected turns to finish, still active: %+v", d.activeTurnList())
	}
	for _, cid := range []string{c1, c2} {
		rec, err := d.askHistory.Load(cid)
		if err != nil {
			t.Fatalf("load chat %s failed: %v", cid, err)
		}
		if len(rec.Messages) < 2 || rec.Messages[len(rec.Messages)-1].Content != "Finished background reply." {
			t.Fatalf("expected saved assistant reply for %s, got %+v", cid, rec.Messages)
		}
	}
}

func TestAskChatAllowPathsExcludesDataDirAndDeleteDoesNotResurrect(t *testing.T) {
	d, srv := setupAskTestDaemon(t)

	// 1. Capture stdin payload passed to ryoku-ryoni-engine to verify allow_paths never exposes DataDir.
	captured := filepath.Join(t.TempDir(), "req.json")
	engineBin := filepath.Join(t.TempDir(), "capture-engine")
	script := "#!/bin/sh\ncat > " + captured + "\nsleep 1\necho '{\"delta\":\"late\"}'\necho '{\"done\":true}'\n"
	if err := os.WriteFile(engineBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", engineBin)

	raw, _ := json.Marshal(map[string]any{
		"harness": "ryoni", "provider": "pool", "model": "free",
		"messages": []AskMessage{{Role: "user", Content: "Delete me while running"}},
	})
	resAny, err := srv.Invoke(context.Background(), "ask.chat", raw)
	if err != nil {
		t.Fatal(err)
	}
	cid := resAny.(map[string]any)["chat_id"].(string)

	// Wait briefly for the engine subprocess to receive stdin.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := os.Stat(captured); err == nil && st.Size() > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	reqBytes, err := os.ReadFile(captured)
	if err != nil {
		t.Fatalf("failed reading captured engine request: %v", err)
	}
	if d.paths.DataDir != "" && strings.Contains(string(reqBytes), d.paths.DataDir) {
		t.Fatalf("engine allow_paths/payload must NOT expose Hikari DataDir %q:\n%s", d.paths.DataDir, string(reqBytes))
	}

	// 2. Delete the chat while the turn is running; it must stay deleted after teardown.
	delRaw, _ := json.Marshal(map[string]any{"id": cid})
	if _, err := srv.Invoke(context.Background(), "ask.chats.delete", delRaw); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && len(d.activeTurnList()) > 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := d.askHistory.Load(cid); err == nil {
		t.Fatalf("deleted chat %s was resurrected by turn teardown", cid)
	}
}

func TestAskChatChronologicalInterleaving(t *testing.T) {
	d, srv := setupAskTestDaemon(t)

	// Stream text -> emit tool_event start/done (Ryoni's wire protocol) -> stream follow-up text.
	// Expect entries ordered [user, assistant("Step 1."), action, assistant("Step 2.")]
	// and saved assistant message joined as "Step 1.\n\nStep 2.".
	engineBin := filepath.Join(t.TempDir(), "interleave-engine")
	script := `#!/bin/sh
cat >/dev/null
echo '{"delta":"Step 1."}'
sleep 0.05
echo '{"tool_event":"start","id":"t1","tool":"hikari_diagnose","title":"Diagnosing game"}'
sleep 0.05
echo '{"tool_event":"done","id":"t1","tool":"hikari_diagnose","ok":true}'
sleep 0.05
echo '{"delta":"Step 2."}'
echo '{"done":true}'
`
	if err := os.WriteFile(engineBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", engineBin)

	raw, _ := json.Marshal(map[string]any{
		"harness": "ryoni", "provider": "pool", "model": "free",
		"messages": []AskMessage{{Role: "user", Content: "Fix my game"}},
	})
	resAny, err := srv.Invoke(context.Background(), "ask.chat", raw)
	if err != nil {
		t.Fatal(err)
	}
	cid := resAny.(map[string]any)["chat_id"].(string)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) && len(d.activeTurnList()) > 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if len(d.activeTurnList()) != 0 {
		t.Fatalf("turn did not finish in time")
	}
	rec, err := d.askHistory.Load(cid)
	if err != nil {
		t.Fatalf("load chat %s failed: %v", cid, err)
	}
	var kinds []string
	var texts []string
	for _, rawEntry := range rec.Entries {
		var m map[string]any
		if err := json.Unmarshal(rawEntry, &m); err != nil {
			t.Fatal(err)
		}
		k, _ := m["kind"].(string)
		kinds = append(kinds, k)
		if k == "assistant" {
			s, _ := m["text"].(string)
			texts = append(texts, s)
		}
	}
	wantKinds := "user,assistant,action,assistant"
	if strings.Join(kinds, ",") != wantKinds {
		t.Fatalf("expected chronological entry order %s, got %s (entries=%s)", wantKinds, strings.Join(kinds, ","), string(mustJSON(rec.Entries)))
	}
	if len(texts) != 2 || texts[0] != "Step 1." || texts[1] != "Step 2." {
		t.Fatalf("unexpected assistant segment texts: %+v", texts)
	}
	if len(rec.Messages) < 2 || rec.Messages[len(rec.Messages)-1].Content != "Step 1.\n\nStep 2." {
		t.Fatalf("expected joined assistant history message, got %+v", rec.Messages)
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestAskModelsIncludesOpenCode(t *testing.T) {
	_, srv := setupAskTestDaemon(t)

	fakeEngine := filepath.Join(t.TempDir(), "fake-opencode-engine")
	script := `#!/bin/sh
if [ "$1" = "oni-helper" ] && [ "$2" = "models" ]; then
  echo '[{"harness":"ryoni","provider":"pool","model":"auto","name":"Ryoni Auto","group":"ryoni","default":true},{"harness":"opencode","provider":"opencode","model":"hy4-flash-free","name":"Hy4.1 flash Free","group":"opencode","default":true},{"harness":"opencode","provider":"lmstudio","model":"openai/gpt-oss-20b","name":"GPT OSS 20B","group":"opencode"},{"harness":"acp","provider":"opencode","model":"ignored","name":"Ignored","group":"acp"}]'
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeEngine, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", fakeEngine)

	raw, err := srv.Invoke(context.Background(), "ask.models", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(raw)
	var res struct {
		Models []AskModel `json:"models"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Models) != 3 {
		t.Fatalf("expected 3 models (ryoni + 2 opencode, acp filtered), got %+v", res.Models)
	}
	if res.Models[1].ID != "opencode/opencode/hy4-flash-free" || !res.Models[1].Tools {
		t.Fatalf("unexpected opencode model entry: %+v", res.Models[1])
	}
	if res.Models[2].ID != "opencode/lmstudio/openai/gpt-oss-20b" {
		t.Fatalf("expected slash-preserving opencode model id, got %+v", res.Models[2])
	}

	// Unsupported saved harness (claude) must fall back to a supported model in filtered.
	cfgDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "oni-helper")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "settings.json"),
		[]byte(`{"helper":{"on":true,"target":{"harness":"claude","provider":"anthropic","model":"default"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	raw2, err := srv.Invoke(context.Background(), "ask.models", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := json.Marshal(raw2)
	var res2 struct {
		Selected AskModel `json:"selected"`
	}
	if err := json.Unmarshal(b2, &res2); err != nil {
		t.Fatal(err)
	}
	if res2.Selected.Harness != "ryoni" || res2.Selected.Model != "auto" {
		t.Fatalf("expected unsupported saved harness to fall back to ryoni/pool/auto, got %+v", res2.Selected)
	}
}

// Regression: listAskModels fell back to filtered[0] even when it had a
// non-empty Why (unavailable).
func TestAskModelsSkipsUnavailableFirstModel(t *testing.T) {
	_, srv := setupAskTestDaemon(t)

	fakeEngine := filepath.Join(t.TempDir(), "fake-avail-engine")
	script := `#!/bin/sh
if [ "$1" = "oni-helper" ] && [ "$2" = "models" ]; then
  echo '[{"harness":"ryoni","provider":"pool","model":"locked","name":"Locked","why":"No API key"},{"harness":"opencode","provider":"opencode","model":"ready","name":"Ready Model"}]'
  exit 0
fi
exit 2
`
	if err := os.WriteFile(fakeEngine, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_RYONI_ENGINE", fakeEngine)

	raw, err := srv.Invoke(context.Background(), "ask.models", json.RawMessage("{}"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(raw)
	var res struct {
		Selected AskModel `json:"selected"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	if res.Selected.Model != "ready" || res.Selected.Why != "" {
		t.Fatalf("expected available model 'ready' to be selected, got %+v", res.Selected)
	}
}
