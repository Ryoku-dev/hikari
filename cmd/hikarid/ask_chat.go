package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"hikari/internal/api"
	"hikari/internal/ask"
	"hikari/internal/config"
)

var askIDSeq atomic.Uint64

func nextAskID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), askIDSeq.Add(1))
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.limit <= 0 {
		return len(p), nil
	}
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

// safeAgentRoot canonicalizes a directory path for Ryoni's allow_paths and
// rejects sensitive roots (/, $HOME, or ancestors of Hikari's data/config dirs).
func safeAgentRoot(raw string, paths config.Paths) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(raw)
	if err != nil {
		return ""
	}
	clean := filepath.Clean(resolved)
	if !filepath.IsAbs(clean) || clean == "/" {
		return ""
	}
	st, err := os.Stat(clean)
	if err != nil || !st.IsDir() {
		return ""
	}
	protected := []string{"/", "/home", "/etc", "/usr", "/var", "/opt", "/root"}
	for _, p := range []string{paths.Home, paths.DataDir, paths.ConfigDir} {
		if p != "" {
			if rp, rErr := filepath.EvalSymlinks(p); rErr == nil {
				protected = append(protected, filepath.Clean(rp))
			} else {
				protected = append(protected, filepath.Clean(p))
			}
		}
	}
	for _, f := range protected {
		if clean == f || strings.HasPrefix(f, clean+string(filepath.Separator)) {
			return ""
		}
	}
	return clean
}

// AskModel describes one model choice returned by `ryoku-ryoni-engine oni-helper models`,
// preserving all grouping and capability metadata used by Oni Helper's model picker.
type AskModel struct {
	ID       string `json:"id,omitempty"`
	Harness  string `json:"harness"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Name     string `json:"name"`
	Group    string `json:"group,omitempty"`
	Default  bool   `json:"default,omitempty"`
	Vision   bool   `json:"vision,omitempty"`
	Tools    bool   `json:"tools,omitempty"`
	Local    bool   `json:"local,omitempty"`
	Why      string `json:"why,omitempty"`
	Action   string `json:"action,omitempty"`
}

// AskMessage is one user/assistant turn in the Ryoni sidebar conversation.
type AskMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type oniHelperSettingsFile struct {
	Helper struct {
		Target struct {
			Harness  string `json:"harness"`
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"target"`
	} `json:"helper"`
}

// askTurn tracks one live background agent turn so multiple conversations can
// run concurrently without canceling or overwriting one another.
type askTurn struct {
	id        string
	chatID    string
	startedAt int64
	cancel    context.CancelFunc

	saveMu         sync.Mutex // serializes snapshot + disk writes per turn
	mu             sync.Mutex
	deleted        bool
	rec            *ask.ChatRecord
	model          AskModel
	entries        []map[string]any
	assistant      string   // full joined assistant reply across all segments in this turn
	assistantParts []string // sealed text segments emitted before later tool calls/cards
	assistantSeg   string   // text accumulating inside the active trailing segment
	fromLabel      string
	assistantI     int // index inside entries of the active streaming assistant entry, -1 if none
	seq            int
}

func (t *askTurn) sealAssistantLocked(removeIfEmpty bool) {
	if t.assistantI < 0 || t.assistantI >= len(t.entries) {
		t.assistantI = -1
		t.assistantSeg = ""
		return
	}
	if strings.TrimSpace(t.assistantSeg) == "" {
		if removeIfEmpty {
			idx := t.assistantI
			t.entries = append(t.entries[:idx], t.entries[idx+1:]...)
			t.assistantI = -1
			t.assistantSeg = ""
		}
		return
	}
	t.entries[t.assistantI]["streaming"] = false
	t.entries[t.assistantI]["text"] = t.assistantSeg
	t.assistantParts = append(t.assistantParts, t.assistantSeg)
	t.assistantSeg = ""
	t.assistantI = -1
}

func (t *askTurn) fullAssistantTextLocked() string {
	parts := make([]string, 0, len(t.assistantParts)+1)
	for _, p := range t.assistantParts {
		if s := strings.TrimSpace(p); s != "" {
			parts = append(parts, s)
		}
	}
	if s := strings.TrimSpace(t.assistantSeg); s != "" {
		parts = append(parts, s)
	}
	if len(parts) > 0 {
		return strings.Join(parts, "\n\n")
	}
	return t.assistant
}

func (t *askTurn) nextID(prefix string) string {
	t.seq++
	return fmt.Sprintf("%s-bg-%d", prefix, t.seq)
}

func (d *daemon) activeTurnList() []map[string]any {
	d.askChatMu.Lock()
	defer d.askChatMu.Unlock()
	out := make([]map[string]any, 0, len(d.askTurns))
	for _, t := range d.askTurns {
		out = append(out, map[string]any{
			"turn":       t.id,
			"chat_id":    t.chatID,
			"started_at": t.startedAt,
		})
	}
	return out
}

func (d *daemon) publishActiveTurns() {
	if d.askServer == nil {
		return
	}
	d.askServer.Publish("ask.chat.active", map[string]any{"turns": d.activeTurnList()})
}

func (d *daemon) resolveAskTurnID(ctx ask.AskContext) (string, string) {
	if ctx.Data.Turn != "" || ctx.Data.ChatID != "" {
		return ctx.Data.Turn, ctx.Data.ChatID
	}
	d.askChatMu.Lock()
	defer d.askChatMu.Unlock()
	if len(d.askTurns) == 1 {
		for _, t := range d.askTurns {
			return t.id, t.chatID
		}
	}
	return "", ""
}

func (d *daemon) getAskTurn(turnID string) *askTurn {
	if turnID == "" {
		return nil
	}
	d.askChatMu.Lock()
	defer d.askChatMu.Unlock()
	return d.askTurns[turnID]
}

func (d *daemon) snapshotTurnLocked(t *askTurn, done bool) *ask.ChatRecord {
	if d.askHistory == nil || t.chatID == "" {
		return nil
	}
	msgs := make([]ask.ChatMessage, len(t.rec.Messages))
	copy(msgs, t.rec.Messages)
	if done && strings.TrimSpace(t.assistant) != "" {
		msgs = append(msgs, ask.ChatMessage{Role: "assistant", Content: t.assistant})
		t.rec.Messages = msgs
	}
	rawEntries := make([]json.RawMessage, 0, len(t.entries))
	for _, e := range t.entries {
		b, err := json.Marshal(e)
		if err == nil {
			rawEntries = append(rawEntries, b)
		}
	}
	return &ask.ChatRecord{
		ID:           t.chatID,
		Title:        t.rec.Title,
		ContextLabel: t.rec.ContextLabel,
		Game:         t.rec.Game,
		Model:        t.rec.Model,
		Created:      t.rec.Created,
		Messages:     msgs,
		Entries:      rawEntries,
	}
}

func (d *daemon) saveTurnSnapshot(t *askTurn, done bool) {
	if d.askHistory == nil || t == nil || t.chatID == "" {
		return
	}
	t.saveMu.Lock()
	defer t.saveMu.Unlock()

	t.mu.Lock()
	if t.deleted {
		t.mu.Unlock()
		return
	}
	rec := d.snapshotTurnLocked(t, done)
	t.mu.Unlock()

	if rec == nil {
		return
	}
	if err := d.askHistory.Save(rec); err == nil {
		t.mu.Lock()
		if !t.deleted {
			t.rec.Updated = rec.Updated
		}
		t.mu.Unlock()
	}
}

func (d *daemon) recordAskTurnActivityStart(turnID, actID, tool, title string) {
	t := d.getAskTurn(turnID)
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.deleted {
		t.mu.Unlock()
		return
	}
	act := map[string]any{
		"id":     actID,
		"actId":  actID,
		"turn":   turnID,
		"kind":   "action",
		"tool":   tool,
		"title":  title,
		"status": "running",
		"ok":     true,
		"detail": "",
	}
	// keep tool row above an empty placeholder; once the model actually spoke, seal it and put the tool underneath
	if t.assistantI >= 0 && t.assistantI < len(t.entries) && strings.TrimSpace(t.assistantSeg) == "" {
		idx := t.assistantI
		t.entries = append(t.entries[:idx], append([]map[string]any{act}, t.entries[idx:]...)...)
		t.assistantI++
	} else {
		t.sealAssistantLocked(true)
		t.entries = append(t.entries, act)
	}
	t.mu.Unlock()
	d.saveTurnSnapshot(t, false)
}

func (d *daemon) recordAskTurnActivityDone(turnID, actID, tool string, ok bool, detail string) string {
	t := d.getAskTurn(turnID)
	if t == nil {
		return actID
	}
	t.mu.Lock()
	if t.deleted {
		t.mu.Unlock()
		return actID
	}
	matchedID := actID
	found := false
	if actID != "" {
		for _, e := range t.entries {
			if e["kind"] == "action" && e["actId"] == actID {
				e["status"] = "done"
				e["ok"] = ok
				e["detail"] = detail
				found = true
				break
			}
		}
	}
	if !found && tool != "" {
		for i := len(t.entries) - 1; i >= 0; i-- {
			e := t.entries[i]
			if e["kind"] == "action" && e["status"] == "running" && e["tool"] == tool {
				e["status"] = "done"
				e["ok"] = ok
				e["detail"] = detail
				if id, okStr := e["actId"].(string); okStr && id != "" {
					matchedID = id
				}
				break
			}
		}
	}
	t.mu.Unlock()
	d.saveTurnSnapshot(t, false)
	return matchedID
}

func (d *daemon) registerAskChat(srv *api.Server) {
	srv.Register("ask.models", func(c context.Context, params json.RawMessage) (any, error) {
		models, selected, err := d.listAskModels(c)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{
			"models":   models,
			"selected": selected,
		}, nil
	})

	srv.Register("ask.chats.active", func(c context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"turns": d.activeTurnList()}, nil
	})

	srv.Register("ask.chats.list", func(c context.Context, params json.RawMessage) (any, error) {
		list, err := d.askHistory.List()
		if err != nil {
			return nil, api.Errorf(api.CodeInternal, "could not read chat history: %s", err)
		}
		if list == nil {
			list = []ask.ChatSummary{}
		}
		return map[string]any{"chats": list, "active": d.activeTurnList()}, nil
	})

	srv.Register("ask.chats.get", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		rec, err := d.askHistory.Load(p.ID)
		if err != nil {
			return nil, api.Errorf(api.CodeNotFound, "chat %s was not found", p.ID)
		}
		return rec, nil
	})

	srv.Register("ask.chats.save", func(c context.Context, params json.RawMessage) (any, error) {
		var rec ask.ChatRecord
		if err := json.Unmarshal(params, &rec); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "invalid chat payload: %s", err)
		}
		if err := d.askHistory.Save(&rec); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "could not save chat: %s", err)
		}
		return rec, nil
	})

	srv.Register("ask.chats.delete", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.ID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {id}")
		}
		// Mark any running turns attached to the deleted chat as deleted under
		// saveMu so in-flight or final snapshots cannot resurrect the file.
		d.askChatMu.Lock()
		var toCancel []*askTurn
		for _, t := range d.askTurns {
			if t.chatID == p.ID {
				toCancel = append(toCancel, t)
			}
		}
		d.askChatMu.Unlock()
		for _, t := range toCancel {
			t.saveMu.Lock()
			t.mu.Lock()
			t.deleted = true
			t.mu.Unlock()
			t.saveMu.Unlock()
			t.cancel()
		}
		return map[string]any{"deleted": d.askHistory.Delete(p.ID)}, nil
	})

	srv.Register("ask.chat", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			ChatID       string            `json:"chat_id"`
			Title        string            `json:"title"`
			ContextLabel string            `json:"context_label"`
			Messages     []AskMessage      `json:"messages"`
			Entries      []json.RawMessage `json:"entries"`
			Context      *ask.AskContext   `json:"context"`
			Harness      string            `json:"harness"`
			Provider     string            `json:"provider"`
			Model        string            `json:"model"`
			ModelName    string            `json:"model_name"`
		}
		if err := json.Unmarshal(params, &p); err != nil || len(p.Messages) == 0 {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {messages: [{role, content}], ...}")
		}
		if p.Messages[len(p.Messages)-1].Role != "user" {
			return nil, api.Errorf(api.CodeInvalidParams, "last message must have role user")
		}
		engineBin, err := findRyoniEngine()
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		harness, provider, model := p.Harness, p.Provider, p.Model
		if harness == "" || provider == "" || model == "" {
			sel := d.defaultAskModel()
			if harness == "" {
				harness = sel.Harness
			}
			if provider == "" {
				provider = sel.Provider
			}
			if model == "" {
				model = sel.Model
			}
		}
		modelName := p.ModelName
		if modelName == "" {
			modelName = model
		}

		chatID := strings.TrimSpace(p.ChatID)
		if chatID == "" || !ask.IDPattern.MatchString(chatID) {
			chatID = ask.NewID()
		}

		askCtx := d.mergeAskContext(p.Context)
		if p.Context != nil {
			d.askCtxMu.Lock()
			d.askCtx = askCtx
			d.askCtxMu.Unlock()
		}

		d.askChatMu.Lock()
		if d.askTurns == nil {
			d.askTurns = map[string]*askTurn{}
		}
		// Only prevent two overlapping turns inside the EXACT same chat.
		// Users can freely start new chats or run several chats concurrently.
		for _, existing := range d.askTurns {
			if existing.chatID == chatID {
				d.askChatMu.Unlock()
				return nil, api.Errorf(api.CodeBusy, "This chat is already waiting for Ryoni")
			}
		}
		base := d.baseCtx
		if base == nil {
			base = context.Background()
		}
		turnCtx, cancel := context.WithTimeout(base, 10*time.Minute)
		turnID := nextAskID("turn")

		askCtx.Data.Turn = turnID
		askCtx.Data.ChatID = chatID
		askCtx.Data.Agent = true

		chatMsgs := make([]ask.ChatMessage, len(p.Messages))
		for i, m := range p.Messages {
			chatMsgs[i] = ask.ChatMessage{Role: m.Role, Content: m.Content}
		}
		var priorEntries []map[string]any
		if len(p.Entries) > 0 {
			for _, raw := range p.Entries {
				var m map[string]any
				if json.Unmarshal(raw, &m) == nil {
					priorEntries = append(priorEntries, m)
				}
			}
		}
		// Append user entry unless the very last prior entry is already this prompt.
		userText := p.Messages[len(p.Messages)-1].Content
		hasLastUser := len(priorEntries) > 0 &&
			priorEntries[len(priorEntries)-1]["kind"] == "user" &&
			priorEntries[len(priorEntries)-1]["text"] == userText
		if !hasLastUser {
			priorEntries = append(priorEntries, map[string]any{
				"id":   nextAskID("u"),
				"kind": "user",
				"text": userText,
			})
		}
		assistantIdx := len(priorEntries)
		priorEntries = append(priorEntries, map[string]any{
			"id":        nextAskID("a"),
			"kind":      "assistant",
			"turn":      turnID,
			"text":      "",
			"from":      modelName,
			"streaming": true,
		})

		ctxLabel := p.ContextLabel
		if ctxLabel == "" {
			ctxLabel = askCtx.About
		}
		if ctxLabel == "" {
			ctxLabel = askCtx.Where
		}
		modelObj := AskModel{
			ID:       harness + "/" + provider + "/" + model,
			Harness:  harness,
			Provider: provider,
			Model:    model,
			Name:     modelName,
			Group:    harness,
		}
		modelJSON, _ := json.Marshal(modelObj)
		title := p.Title
		if strings.TrimSpace(title) == "" {
			title = ask.TitleFromMessages(chatMsgs)
		}
		created := time.Now().Unix()
		if prev, err := d.askHistory.Load(chatID); err == nil && prev.Created > 0 {
			created = prev.Created
			if p.Title == "" && prev.Title != "" {
				title = prev.Title
			}
		}
		rec := &ask.ChatRecord{
			ID:           chatID,
			Title:        title,
			ContextLabel: ctxLabel,
			Game:         askCtx.Data.Game,
			Model:        modelJSON,
			Created:      created,
			Messages:     chatMsgs,
		}
		turn := &askTurn{
			id:         turnID,
			chatID:     chatID,
			startedAt:  time.Now().Unix(),
			cancel:     cancel,
			rec:        rec,
			model:      modelObj,
			entries:    priorEntries,
			fromLabel:  modelName,
			assistantI: assistantIdx,
		}
		d.askTurns[turnID] = turn
		d.askChatMu.Unlock()

		d.saveTurnSnapshot(turn, false)
		d.publishActiveTurns()

		go d.runAskChatTurn(turnCtx, turn, srv, engineBin, p.Messages, askCtx)
		return map[string]any{
			"turn":     turnID,
			"chat_id":  chatID,
			"title":    title,
			"harness":  harness,
			"provider": provider,
			"model":    model,
		}, nil
	})

	srv.Register("ask.cancel", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Turn   string `json:"turn"`
			ChatID string `json:"chat_id"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &p)
		}
		d.askChatMu.Lock()
		var target *askTurn
		if p.Turn != "" {
			target = d.askTurns[p.Turn]
		} else if p.ChatID != "" {
			for _, t := range d.askTurns {
				if t.chatID == p.ChatID {
					target = t
					break
				}
			}
		} else if len(d.askTurns) == 1 {
			for _, t := range d.askTurns {
				target = t
			}
		}
		d.askChatMu.Unlock()
		if target == nil {
			return map[string]any{"canceled": false}, nil
		}
		target.cancel()
		return map[string]any{"canceled": true, "turn": target.id, "chat_id": target.chatID}, nil
	})
}

func (d *daemon) runAskChatTurn(
	ctx context.Context,
	turn *askTurn,
	srv *api.Server,
	engineBin string,
	messages []AskMessage,
	askCtx ask.AskContext,
) {
	turnID := turn.id
	chatID := turn.chatID
	defer func() {
		turn.cancel()
		d.askChatMu.Lock()
		delete(d.askTurns, turnID)
		d.askChatMu.Unlock()
		d.publishActiveTurns()
	}()

	// Resolve active game install dir and prefix so Ryoni's real file tools
	// stay strictly scoped to the active game directory and its Wine prefix
	// (never exposing Hikari's DataDir/secrets/state).
	workDir := ""
	var allowPaths []string
	if askCtx.Data.Game != "" {
		if g, err := d.resolveAskGame(ctx, askCtx, askCtx.Data.Game); err == nil {
			if root := safeAgentRoot(g.InstallPath, d.paths); root != "" {
				workDir = root
				allowPaths = append(allowPaths, root)
			}
			s := d.settingsFor(g)
			if pfx := safeAgentRoot(s.WinePrefix, d.paths); pfx != "" {
				allowPaths = append(allowPaths, pfx)
				if workDir == "" {
					workDir = pfx
				}
			}
		}
	}

	reqPayload := map[string]any{
		"harness":  turn.model.Harness,
		"provider": turn.model.Provider,
		"model":    turn.model.Model,
		"names":    true,
		"messages": messages,
		"tools": map[string]any{
			"kind":        "app",
			"app":         "hikari",
			"agent":       true,
			"cwd":         workDir,
			"allow_paths": allowPaths,
			"context":     askCtx,
		},
	}
	reqBytes, err := json.Marshal(reqPayload)
	if err != nil {
		d.finalizeTurn(turn, srv, err.Error(), false)
		return
	}

	cmd := exec.CommandContext(ctx, engineBin, "oni-helper")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = d.ryoniEngineEnv()
	cmd.Stdin = bytes.NewReader(reqBytes)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		d.finalizeTurn(turn, srv, err.Error(), false)
		return
	}
	stderr := &limitedBuffer{limit: 64 * 1024}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		d.finalizeTurn(turn, srv, "Could not start Ryoni engine: "+err.Error(), false)
		return
	}

	sawDone := false
	sawError := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var frame map[string]any
		if json.Unmarshal(line, &frame) != nil {
			continue
		}
		frame["turn"] = turnID
		frame["chat_id"] = chatID

		// Built-in Ryoni tool events (web_search, web_read, read, edit, write, bash, ls)
		// arrive as tool_event frames and bridge straight into ask.activity.
		if phase, ok := frame["tool_event"].(string); ok && (phase == "start" || phase == "done") {
			actID, _ := frame["id"].(string)
			toolName, _ := frame["tool"].(string)
			title, _ := frame["title"].(string)
			if title == "" {
				title = describeAskTool(toolName, nil)
			}
			detail, _ := frame["detail"].(string)
			if phase == "start" {
				if actID == "" {
					actID = nextAskID("ryo")
				}
				d.recordAskTurnActivityStart(turnID, actID, toolName, title)
				srv.Publish("ask.activity", map[string]any{
					"id": actID, "turn": turnID, "chat_id": chatID,
					"phase": "start", "tool": toolName, "title": title,
				})
			} else {
				okFlag := frame["ok"] != false
				actID = d.recordAskTurnActivityDone(turnID, actID, toolName, okFlag, detail)
				if actID == "" {
					actID = nextAskID("ryo")
				}
				srv.Publish("ask.activity", map[string]any{
					"id": actID, "turn": turnID, "chat_id": chatID,
					"phase": "done", "tool": toolName, "title": title,
					"ok": okFlag, "detail": detail,
				})
			}
			continue
		}

		turn.mu.Lock()
		if turn.deleted {
			turn.mu.Unlock()
			continue
		}
		dirty := false
		if from, ok := frame["from"].(string); ok && from != "" {
			turn.fromLabel = from
			if turn.assistantI >= 0 && turn.assistantI < len(turn.entries) {
				turn.entries[turn.assistantI]["from"] = from
			}
		}
		if delta, ok := frame["delta"].(string); ok && delta != "" {
			// if a tool/plan/card landed after the last text, start a fresh bubble below it
			if turn.assistantI < 0 || turn.assistantI != len(turn.entries)-1 {
				if turn.assistantI >= 0 && turn.assistantI < len(turn.entries) {
					turn.sealAssistantLocked(true)
				}
				newEntry := map[string]any{
					"id":        turn.nextID("a"),
					"kind":      "assistant",
					"turn":      turnID,
					"text":      "",
					"from":      turn.fromLabel,
					"streaming": true,
				}
				turn.entries = append(turn.entries, newEntry)
				turn.assistantI = len(turn.entries) - 1
				turn.assistantSeg = ""
			}
			turn.assistantSeg += delta
			turn.entries[turn.assistantI]["text"] = turn.assistantSeg
			turn.entries[turn.assistantI]["streaming"] = true
			turn.assistant = turn.fullAssistantTextLocked()
		}
		if show, ok := frame["show"].(map[string]any); ok {
			turn.sealAssistantLocked(true)
			turn.entries = append(turn.entries, map[string]any{
				"id":   turn.nextID("show"),
				"kind": "show",
				"turn": turnID,
				"show": show,
			})
			dirty = true
		}
		if plan, ok := frame["plan"].(map[string]any); ok && plan["id"] != nil {
			turn.sealAssistantLocked(true)
			planCopy := map[string]any{"state": "planned"}
			for k, v := range plan {
				planCopy[k] = v
			}
			undoID, _ := planCopy["undo"].(string)
			said, _ := planCopy["said"].(string)
			turn.entries = append(turn.entries, map[string]any{
				"id":     turn.nextID("plan"),
				"kind":   "plan",
				"turn":   turnID,
				"plan":   planCopy,
				"undoId": undoID,
				"said":   said,
			})
			dirty = true
		}
		if errMsg, hasErr := frame["error"].(string); hasErr && errMsg != "" {
			sawError = true
			turn.sealAssistantLocked(true)
			turn.entries = append(turn.entries, map[string]any{
				"id":   turn.nextID("err"),
				"kind": "error",
				"turn": turnID,
				"text": errMsg,
			})
			dirty = true
		}
		if frame["done"] == true {
			sawDone = true
			sugs := d.closeTurnEntriesLocked(turn, frame["canceled"] == true)
			if len(sugs) > 0 {
				frame["suggestions"] = sugs
			}
			dirty = true
		}
		turn.mu.Unlock()

		srv.Publish("ask.stream", frame)
		if dirty {
			d.saveTurnSnapshot(turn, sawDone)
		}
	}
	scanErr := sc.Err()
	if scanErr != nil {
		_ = stdout.Close()
	}
	waitErr := cmd.Wait()
	if !sawDone {
		canceled := ctx.Err() != nil && !sawError
		errText := ""
		if !sawError && !canceled {
			if scanErr != nil {
				errText = ask.Fit("Ryoni output stream interrupted: "+scanErr.Error(), 240)
			} else if waitErr != nil {
				msg := strings.TrimSpace(stderr.String())
				if first, _, ok := strings.Cut(msg, "\n"); ok {
					msg = first
				}
				if msg == "" {
					msg = "Ryoni could not finish this request"
				}
				errText = ask.Fit(msg, 240)
			}
		}
		d.finalizeTurn(turn, srv, errText, canceled)
	}
}

func (d *daemon) closeTurnEntriesLocked(turn *askTurn, canceled bool) []string {
	var suggestions []string
	// Seal every still-streaming assistant segment and drop any empty trailing placeholder.
	for i := len(turn.entries) - 1; i >= 0; i-- {
		e := turn.entries[i]
		if e["kind"] == "assistant" && e["streaming"] == true {
			txt, _ := e["text"].(string)
			clean, sugs := ask.ExtractSuggestions(txt)
			if len(suggestions) == 0 && len(sugs) > 0 {
				suggestions = sugs
			}
			if strings.TrimSpace(clean) == "" {
				turn.entries = append(turn.entries[:i], turn.entries[i+1:]...)
				continue
			}
			e["streaming"] = false
			e["text"] = clean
			if len(sugs) > 0 {
				e["suggestions"] = sugs
			}
		}
	}
	turn.assistantI = -1
	turn.assistantSeg = ""
	// Rebuild full joined assistant reply across all segments of this turn for history.
	var parts []string
	for i := 0; i < len(turn.entries); i++ {
		e := turn.entries[i]
		if e["kind"] == "assistant" && e["turn"] == turn.id {
			if txt, _ := e["text"].(string); strings.TrimSpace(txt) != "" {
				parts = append(parts, strings.TrimSpace(txt))
			}
		}
	}
	turn.assistantParts = nil
	turn.assistant = strings.Join(parts, "\n\n")
	for _, e := range turn.entries {
		if e["kind"] == "action" && e["status"] == "running" {
			e["status"] = "done"
			e["ok"] = !canceled
		}
	}
	return suggestions
}

func (d *daemon) finalizeTurn(turn *askTurn, srv *api.Server, errMsg string, canceled bool) {
	turn.mu.Lock()
	if turn.deleted {
		turn.mu.Unlock()
		return
	}
	if errMsg != "" {
		turn.entries = append(turn.entries, map[string]any{
			"id":   turn.nextID("err"),
			"kind": "error",
			"turn": turn.id,
			"text": errMsg,
		})
	}
	sugs := d.closeTurnEntriesLocked(turn, canceled)
	turn.mu.Unlock()
	d.saveTurnSnapshot(turn, true)

	ev := map[string]any{"turn": turn.id, "chat_id": turn.chatID, "done": true}
	if canceled {
		ev["canceled"] = true
	}
	if errMsg != "" {
		ev["error"] = errMsg
	}
	if len(sugs) > 0 {
		ev["suggestions"] = sugs
	}
	srv.Publish("ask.stream", ev)
}

func (d *daemon) listAskModels(ctx context.Context) ([]AskModel, AskModel, error) {
	selected := d.defaultAskModel()
	engineBin, err := findRyoniEngine()
	if err != nil {
		return []AskModel{selected}, selected, err
	}
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, engineBin, "oni-helper", "models")
	cmd.Env = d.ryoniEngineEnv()
	out, err := cmd.Output()
	if err != nil {
		return []AskModel{selected}, selected, fmt.Errorf("could not read Ryoni models")
	}
	var all []AskModel
	if err := json.Unmarshal(bytes.TrimSpace(out), &all); err != nil {
		return []AskModel{selected}, selected, fmt.Errorf("unreadable Ryoni models list")
	}
	filtered := make([]AskModel, 0, len(all))
	matchedSelected := false
	for _, m := range all {
		if m.Harness != "ryoni" && m.Harness != "pi" && m.Harness != "omp" && m.Harness != "opencode" {
			continue
		}
		if m.ID == "" {
			m.ID = m.Harness + "/" + m.Provider + "/" + m.Model
		}
		if m.Group == "" {
			m.Group = m.Harness
		}
		// All tool-capable harnesses listed here support Hikari's MCP tools.
		m.Tools = true
		filtered = append(filtered, m)
		if m.Harness == selected.Harness && m.Provider == selected.Provider && m.Model == selected.Model {
			selected = m
			matchedSelected = true
		}
	}
	if len(filtered) == 0 {
		filtered = append(filtered, selected)
	} else if !matchedSelected {
		// oni-helper/settings.json might have claude/codex selected, which we don't expose here.
		// Prefer a default available model, then any available model (Why == "").
		selected = filtered[0]
		foundAvail := false
		for _, m := range filtered {
			if m.Default && m.Why == "" {
				selected = m
				foundAvail = true
				break
			}
		}
		if !foundAvail {
			for _, m := range filtered {
				if m.Why == "" {
					selected = m
					break
				}
			}
		}
	}
	return filtered, selected, nil
}

func (d *daemon) defaultAskModel() AskModel {
	fallback := AskModel{
		ID: "ryoni/pool/auto", Harness: "ryoni", Provider: "pool", Model: "auto",
		Name: "Ryoni Auto", Group: "ryoni", Default: true, Tools: true,
	}
	cfgDir := os.Getenv("XDG_CONFIG_HOME")
	if cfgDir == "" {
		cfgDir = filepath.Join(d.paths.Home, ".config")
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, "oni-helper", "settings.json"))
	if err != nil {
		return fallback
	}
	var cfg oniHelperSettingsFile
	if json.Unmarshal(raw, &cfg) != nil {
		return fallback
	}
	t := cfg.Helper.Target
	if t.Harness != "" && t.Provider != "" && t.Model != "" {
		return AskModel{
			ID:       t.Harness + "/" + t.Provider + "/" + t.Model,
			Harness:  t.Harness,
			Provider: t.Provider,
			Model:    t.Model,
			Name:     t.Model,
			Group:    t.Harness,
			Tools:    true,
		}
	}
	return fallback
}

// findRyoniEngine locates ryoku-ryoni-engine, preferring the local test override
// when present, then PATH, then /opt/ryoni/bin/ryoku-ryoni-engine.
func findRyoniEngine() (string, error) {
	if override := os.Getenv("HIKARI_RYONI_ENGINE"); override != "" {
		if st, err := os.Stat(override); err == nil && !st.IsDir() {
			return override, nil
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		localTest := filepath.Join(home, ".local", "share", "hikari-ryoni-test", "bin", "ryoku-ryoni-engine")
		if st, err := os.Stat(localTest); err == nil && !st.IsDir() {
			return localTest, nil
		}
	}
	if p, err := exec.LookPath("ryoku-ryoni-engine"); err == nil {
		return p, nil
	}
	if st, err := os.Stat("/opt/ryoni/bin/ryoku-ryoni-engine"); err == nil && !st.IsDir() {
		return "/opt/ryoni/bin/ryoku-ryoni-engine", nil
	}
	return "", fmt.Errorf("Ryoni engine (ryoku-ryoni-engine) is not installed")
}

// ryoniEngineEnv builds the environment for spawning ryoku-ryoni-engine so that
// its `hikari --ask mcp` child always finds the matching hikari CLI binary first.
func (d *daemon) ryoniEngineEnv() []string {
	var extraDirs []string
	if self, err := os.Executable(); err == nil {
		dir := filepath.Dir(self)
		if st, err := os.Stat(filepath.Join(dir, "hikari")); err == nil && !st.IsDir() {
			extraDirs = append(extraDirs, dir)
		}
	}
	if appDir := os.Getenv("HIKARI_APPIMAGE_DIR"); appDir != "" {
		binDir := filepath.Join(appDir, "usr", "bin")
		if st, err := os.Stat(filepath.Join(binDir, "hikari")); err == nil && !st.IsDir() {
			extraDirs = append(extraDirs, binDir)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		localTest := filepath.Join(home, ".local", "share", "hikari-ryoni-test", "bin")
		if st, err := os.Stat(localTest); err == nil && st.IsDir() {
			extraDirs = append(extraDirs, localTest)
		}
	}

	env := os.Environ()
	if len(extraDirs) == 0 {
		return env
	}
	prefix := strings.Join(extraDirs, string(os.PathListSeparator))
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out = append(out, "PATH="+prefix+string(os.PathListSeparator)+strings.TrimPrefix(kv, "PATH="))
			replaced = true
		} else {
			out = append(out, kv)
		}
	}
	if !replaced {
		out = append(out, "PATH="+prefix)
	}
	return out
}

// describeAskTool turns a tool call + raw arguments into a crisp human-readable
// action title for the Ryoni sidebar live action log.
func describeAskTool(name string, raw json.RawMessage) string {
	var p map[string]any
	_ = json.Unmarshal(raw, &p)
	strField := func(k string) string {
		if v, ok := p[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	game := strField("game")
	suffix := ""
	if game != "" {
		suffix = " for " + game
	}
	switch name {
	case "hikari_inspect":
		switch strField("scope") {
		case "overview":
			return "Inspecting Hikari overview"
		case "library":
			return "Checking game library"
		case "game":
			return "Inspecting game details" + suffix
		case "deps":
			return "Analyzing PE & Wine dependencies" + suffix
		case "hardware":
			return "Profiling system hardware"
		case "engines":
			return "Checking store engines"
		case "wines":
			return "Listing Wine and Proton builds"
		case "wine_releases":
			return "Checking downloadable Proton releases"
		case "prefixes":
			return "Inspecting Wine prefixes"
		case "running":
			return "Checking running games"
		case "sources":
			return "Inspecting game sources"
		case "logs", "report":
			return "Reading Hikari diagnostics"
		default:
			return "Inspecting Hikari"
		}
	case "hikari_diagnose":
		focus := strField("focus")
		if focus != "" && focus != "all" {
			return fmt.Sprintf("Diagnosing %s%s", focus, suffix)
		}
		return "Diagnosing game" + suffix
	case "hikari_mods_look":
		switch strField("action") {
		case "status":
			return "Checking mods backend status"
		case "games":
			return "Listing moddable games"
		case "installed":
			return "Reading installed mods" + suffix
		case "health":
			return "Checking mod health" + suffix
		case "overrides":
			return "Reading mod DLL overrides" + suffix
		case "missing":
			return "Checking missing mod requirements" + suffix
		case "updates":
			return "Checking mod updates" + suffix
		case "browse":
			if q := strField("query"); q != "" {
				return fmt.Sprintf("Browsing Nexus mods for %q", q)
			}
			return "Browsing Nexus mods" + suffix
		case "files":
			return "Listing Nexus mod files" + suffix
		case "downloads":
			return "Checking downloaded mod archives" + suffix
		case "account":
			return "Checking Nexus account"
		default:
			return "Inspecting mods" + suffix
		}
	case "hikari_game_settings":
		return "Updating settings" + suffix
	case "hikari_mods_plan":
		if act := strField("action"); act != "" {
			return fmt.Sprintf("Updating mods (%s)%s", act, suffix)
		}
		return "Updating mods" + suffix
	case "hikari_prefix_plan":
		switch act := strField("action"); act {
		case "winetricks":
			if vs, ok := p["verbs"].([]any); ok && len(vs) > 0 {
				var names []string
				for _, v := range vs {
					if s, ok := v.(string); ok && s != "" {
						names = append(names, s)
					}
				}
				if len(names) > 0 {
					return fmt.Sprintf("Installing winetricks (%s)%s", strings.Join(names, ", "), suffix)
				}
			}
			return "Running winetricks" + suffix
		case "font_substitutes":
			return "Mapping Japanese fonts" + suffix
		case "locale":
			if loc := strField("locale"); loc != "" {
				return fmt.Sprintf("Setting game-only locale (%s)%s", loc, suffix)
			}
			return "Setting game-only locale" + suffix
		case "win_version":
			if v := strField("win_version"); v != "" {
				return fmt.Sprintf("Setting Windows version (%s)%s", v, suffix)
			}
			return "Setting Windows version" + suffix
		case "virtual_desktop":
			if r := strField("resolution"); r != "" {
				return fmt.Sprintf("Setting virtual desktop (%s)%s", r, suffix)
			}
			return "Configuring virtual desktop" + suffix
		case "registry":
			return "Updating Wine registry" + suffix
		case "":
			return "Configuring Wine prefix" + suffix
		default:
			return fmt.Sprintf("Configuring prefix (%s)%s", strings.ReplaceAll(act, "_", " "), suffix)
		}
	case "hikari_game_action":
		if act := strField("action"); act != "" {
			return fmt.Sprintf("Running %s%s", strings.ReplaceAll(act, "_", " "), suffix)
		}
		return "Running game action" + suffix
	case "hikari_app_action":
		if act := strField("action"); act != "" {
			return fmt.Sprintf("Updating Hikari (%s)", strings.ReplaceAll(act, "_", " "))
		}
		return "Updating Hikari"
	default:
		return "Running " + name
	}
}
