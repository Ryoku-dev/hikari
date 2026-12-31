package ask

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ChatsKept    = 100
	ChatMaxBytes = 4 << 20
)

// ChatMessage is one user or assistant message passed to the Ryoni engine.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRecord persists a full Ryoni sidebar conversation so it survives
// restarts and can be resumed, switched, or deleted from the sidebar.
type ChatRecord struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	ContextLabel string            `json:"context_label,omitempty"`
	Game         string            `json:"game,omitempty"`
	Model        json.RawMessage   `json:"model,omitempty"`
	Created      int64             `json:"created"`
	Updated      int64             `json:"updated"`
	Messages     []ChatMessage     `json:"messages"`
	Entries      []json.RawMessage `json:"entries"`
}

// ChatSummary is the lightweight row shown in the sidebar chat history list.
type ChatSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	ContextLabel string `json:"context_label,omitempty"`
	Game         string `json:"game,omitempty"`
	Updated      int64  `json:"updated"`
	Count        int    `json:"count"`
	Preview      string `json:"preview,omitempty"`
}

// HistoryStore persists Ryoni conversations privately in
// $XDG_STATE_HOME/hikari/chats (0700/0600).
type HistoryStore struct {
	dir string
	mu  sync.Mutex
}

// NewHistoryStore opens a conversation store in dir (or
// $XDG_STATE_HOME/hikari/chats when empty).
func NewHistoryStore(dir string) *HistoryStore {
	return &HistoryStore{dir: dir}
}

func (s *HistoryStore) Dir() (string, error) {
	dir := s.dir
	if dir == "" {
		state := os.Getenv("XDG_STATE_HOME")
		if !filepath.IsAbs(state) {
			home, err := os.UserHomeDir()
			if err != nil || !filepath.IsAbs(home) {
				return "", errors.New("no home folder")
			}
			state = filepath.Join(home, ".local", "state")
		}
		dir = filepath.Join(state, "hikari", "chats")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

// TitleFromMessages derives a short single-line title from the first user turn.
func TitleFromMessages(messages []ChatMessage) string {
	for _, m := range messages {
		if m.Role == "user" {
			t := strings.Join(strings.Fields(strings.TrimSpace(m.Content)), " ")
			if t != "" {
				return Fit(t, 64)
			}
		}
	}
	return "New chat"
}

func previewFromMessages(messages []ChatMessage) string {
	for i := len(messages) - 1; i >= 0; i-- {
		t := strings.Join(strings.Fields(strings.TrimSpace(messages[i].Content)), " ")
		if t != "" {
			return Fit(t, 96)
		}
	}
	return ""
}

// Save writes a conversation atomically, creating an ID/timestamps/title as
// needed, and prunes old conversations past ChatsKept.
func (s *HistoryStore) Save(rec *ChatRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.ID == "" {
		rec.ID = NewID()
	}
	if !IDPattern.MatchString(rec.ID) {
		return errors.New("invalid chat id")
	}
	now := time.Now().Unix()
	if rec.Created == 0 {
		rec.Created = now
	}
	rec.Updated = now
	if strings.TrimSpace(rec.Title) == "" {
		rec.Title = TitleFromMessages(rec.Messages)
	} else {
		rec.Title = Fit(strings.Join(strings.Fields(rec.Title), " "), 80)
	}
	if rec.Messages == nil {
		rec.Messages = []ChatMessage{}
	}
	if rec.Entries == nil {
		rec.Entries = []json.RawMessage{}
	}
	dir, err := s.Dir()
	if err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if len(data) > ChatMaxBytes {
		return errors.New("chat history entry too large")
	}
	tmp, err := os.CreateTemp(dir, ".chat-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, filepath.Join(dir, rec.ID+".json")); err != nil {
		return err
	}
	s.pruneLocked(dir)
	return nil
}

func readLimitedFile(path string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, errors.New("chat history file exceeds size limit")
	}
	return raw, nil
}

// Load reads one saved conversation by ID.
func (s *HistoryStore) Load(id string) (*ChatRecord, error) {
	if !IDPattern.MatchString(id) {
		return nil, errors.New("invalid chat id")
	}
	dir, err := s.Dir()
	if err != nil {
		return nil, err
	}
	raw, err := readLimitedFile(filepath.Join(dir, id+".json"), ChatMaxBytes)
	if err != nil {
		return nil, err
	}
	var rec ChatRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

// List returns summaries of all saved conversations sorted newest-first.
func (s *HistoryStore) List() ([]ChatSummary, error) {
	dir, err := s.Dir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []ChatSummary
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !IDPattern.MatchString(id) {
			continue
		}
		raw, err := readLimitedFile(filepath.Join(dir, e.Name()), ChatMaxBytes)
		if err != nil {
			continue
		}
		var rec ChatRecord
		if json.Unmarshal(raw, &rec) != nil {
			continue
		}
		out = append(out, ChatSummary{
			ID:           rec.ID,
			Title:        rec.Title,
			ContextLabel: rec.ContextLabel,
			Game:         rec.Game,
			Updated:      rec.Updated,
			Count:        len(rec.Messages),
			Preview:      previewFromMessages(rec.Messages),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Updated != out[j].Updated {
			return out[i].Updated > out[j].Updated
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Delete removes one saved conversation.
func (s *HistoryStore) Delete(id string) bool {
	if !IDPattern.MatchString(id) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dir, err := s.Dir()
	if err != nil {
		return false
	}
	return os.Remove(filepath.Join(dir, id+".json")) == nil
}

func (s *HistoryStore) pruneLocked(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path    string
		updated int64
	}
	var items []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if !IDPattern.MatchString(id) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{path: full, updated: info.ModTime().UnixNano()})
	}
	if len(items) <= ChatsKept {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].updated > items[j].updated })
	for _, old := range items[ChatsKept:] {
		_ = os.Remove(old.path)
	}
}
