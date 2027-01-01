package ask

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	StatePlanned = "planned"
	StateRunning = "running"
	StateDone    = "done"
	StateBack    = "back"
)

const (
	PlanApplyWindow = 15 * time.Minute
	PlanUnusedTTL   = 24 * time.Hour
	JobsKept        = 100
	PlanMaxBytes    = 8 << 20
	MaxPlanRows     = 50
	MaxShowItems    = 20
	MaxTargetRunes  = 1024
)

var IDPattern = regexp.MustCompile(`^[A-Z2-7]{12}$`)

// AskButton is the window's Ask button box in window coordinates.
type AskButton struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// AskData carries window state inside Oni Helper's RYOKU_ASK_CONTEXT.
type AskData struct {
	Window   string `json:"window,omitempty"`
	Page     string `json:"page,omitempty"`
	Subpage  string `json:"subpage,omitempty"`
	Game     string `json:"game,omitempty"`      // "store/id" when on a game page
	GameName string `json:"game_name,omitempty"` // human title
	ModsGame string `json:"mods_game,omitempty"` // mod handler id when on mods page
	Draws    bool   `json:"draws,omitempty"`
	Turn     string `json:"turn,omitempty"`    // active sidebar turn id for concurrent routing
	ChatID   string `json:"chat_id,omitempty"` // owning conversation id for concurrent routing
	Agent    bool   `json:"agent,omitempty"`   // true when running inside Hikari's autonomous sidebar agent
}

// AskContext is the exact payload piped to `oni-helper ask hikari` and printed
// by `hikari --ask context`, matching Ryofiles' contract.
type AskContext struct {
	Where    string     `json:"where"`
	About    string     `json:"about,omitempty"`
	Button   *AskButton `json:"button,omitempty"`
	Question string     `json:"question,omitempty"`
	Data     AskData    `json:"data"`
}

// Change is one atomic step in a Plan, carrying both its forward parameters
// and the recorded state needed to reverse it cleanly.
type Change struct {
	Kind   string          `json:"kind"`           // e.g. game.settings, mods.deploy, prefix.overrides, ...
	Label  string          `json:"label"`          // human row label
	From   string          `json:"from,omitempty"` // previous value for display
	To     string          `json:"to,omitempty"`   // target value for display
	Params json.RawMessage `json:"params"`         // action-specific forward payload
	Undo   json.RawMessage `json:"undo,omitempty"` // recorded inverse state populated at plan or apply time
	Done   bool            `json:"done,omitempty"` // step succeeded during apply
	Back   bool            `json:"back,omitempty"` // step was undone
	Failed string          `json:"failed,omitempty"`
}

// Plan is the persisted record of a planned, running, completed, or undone job.
type Plan struct {
	ID      string   `json:"id"`
	Tool    string   `json:"tool"`
	State   string   `json:"state"`
	Says    string   `json:"says"`            // <= 80 chars
	Yes     string   `json:"yes"`             // <= 24 chars
	Notes   []string `json:"notes,omitempty"` // warnings or context sentences
	Warn    bool     `json:"warn,omitempty"`  // destructive or risky action
	Planned int64    `json:"planned"`         // unix seconds
	Applied int64    `json:"applied,omitempty"`
	Changes []Change `json:"changes"`
	Window  string   `json:"window,omitempty"`
	Drawn   bool     `json:"drawn,omitempty"`
	Again   bool     `json:"again,omitempty"`
	Way     *WayView `json:"way,omitempty"` // Ryoni's planBack put-back preview
}

// WayView describes what Undo will revert for Ryoni's `show` / `planBack`.
type WayView struct {
	Rows  []PlanRow `json:"rows"`
	Total int       `json:"total"`
	Note  string    `json:"note,omitempty"`
}

// PlanRow matches Ryoni's app-helpers.ts `readPlan` row schema.
type PlanRow struct {
	Label string `json:"label"`
	From  string `json:"from"`
	To    string `json:"to"`
}

// PlanView matches Ryoni's app-helpers.ts `readPlan` schema and the window UI.
type PlanView struct {
	ID    string    `json:"id"`
	State string    `json:"state,omitempty"`
	Tool  string    `json:"tool,omitempty"`
	Title string    `json:"title"`
	Yes   string    `json:"yes"`
	Rows  []PlanRow `json:"rows"`
	Total int       `json:"total"`
	Note  string    `json:"note"`
	Warn  bool      `json:"warn,omitempty"`
	Drawn bool      `json:"drawn"`
	Back  string    `json:"back,omitempty"`
	Undo  string    `json:"undo,omitempty"`
	Said  string    `json:"said,omitempty"`
}

// ShowItem matches Ryoni's app-helpers.ts `readShow` item schema.
type ShowItem struct {
	Label  string `json:"label"`
	Detail string `json:"detail"`
	Target string `json:"target"` // passed back to `hikari --ask open TARGET`
}

// Show matches Ryoni's app-helpers.ts `readShow` schema.
type Show struct {
	Title string     `json:"title"`
	Items []ShowItem `json:"items"`
	Note  string     `json:"note,omitempty"`
}

// ToolAnswer is the result of invoking one MCP tool.
type ToolAnswer struct {
	Text string    `json:"text"`
	Plan *PlanView `json:"plan,omitempty"`
	Show *Show     `json:"show,omitempty"`
}

// ApplyResult is the final JSON line printed by `apply` and `undo`.
type ApplyResult struct {
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Said  string `json:"said"`
	Undo  string `json:"undo,omitempty"`
	ID    string `json:"id,omitempty"` // for ask.again
	Again bool   `json:"again,omitempty"`
}

// Store persists plans privately in $XDG_STATE_HOME/hikari/jobs (0700/0600).
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore opens a plan store in dir (or $XDG_STATE_HOME/hikari/jobs when empty).
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

func (s *Store) Dir() (string, error) {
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
		dir = filepath.Join(state, "hikari", "jobs")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

// NewID generates a 12-character base32-like token matching IDPattern.
func NewID() string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	var b [12]byte
	_, _ = rand.Read(b[:])
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b[:])
}

// Create assigns an ID and Planned timestamp, saves the plan, and prunes old ones.
func (s *Store) Create(p *Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.ID == "" {
		p.ID = NewID()
	}
	if p.State == "" {
		p.State = StatePlanned
	}
	if p.Planned == 0 {
		p.Planned = time.Now().Unix()
	}
	if err := s.saveLocked(p); err != nil {
		return err
	}
	s.pruneLocked()
	return nil
}

// Save writes an updated plan atomically.
func (s *Store) Save(p *Plan) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(p)
}

func (s *Store) saveLocked(p *Plan) error {
	if !IDPattern.MatchString(p.ID) {
		return errors.New("invalid plan id")
	}
	dir, err := s.Dir()
	if err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if len(data) > PlanMaxBytes {
		return errors.New("plan too large")
	}
	tmp, err := os.CreateTemp(dir, ".plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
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
	return os.Rename(tmp.Name(), filepath.Join(dir, p.ID+".json"))
}

// Load reads a plan by ID.
func (s *Store) Load(id string) (*Plan, error) {
	if !IDPattern.MatchString(id) {
		return nil, os.ErrNotExist
	}
	dir, err := s.Dir()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(filepath.Join(dir, id+".json"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var p Plan
	if err := json.NewDecoder(io.LimitReader(f, PlanMaxBytes)).Decode(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Drop deletes an unapplied plan file while respecting active execution locks.
func (s *Store) Drop(id string) bool {
	if !IDPattern.MatchString(id) {
		return false
	}
	lock, err := s.Lock(id)
	if err != nil {
		return false
	}
	defer lock.Close()
	if p, loadErr := s.Load(id); loadErr == nil && p.State == StateRunning {
		return false
	}
	dir, err := s.Dir()
	if err != nil {
		return false
	}
	err = os.Remove(filepath.Join(dir, id+".json"))
	if err == nil {
		_ = os.Remove(filepath.Join(dir, id+".lock"))
	}
	return err == nil
}

// Lock takes a non-blocking exclusive advisory flock on a plan so concurrent
// apply/undo calls never collide.
func (s *Store) Lock(id string) (*os.File, error) {
	if !IDPattern.MatchString(id) {
		return nil, errors.New("invalid plan id")
	}
	dir, err := s.Dir()
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, id+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, errors.New("this plan is already running")
	}
	return f, nil
}

func (s *Store) pruneLocked() {
	dir, err := s.Dir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var kept []item
	cutoff := time.Now().Add(-PlanUnusedTTL)
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if info.ModTime().Before(cutoff) {
			if p, loadErr := s.Load(id); loadErr == nil && p.State == StatePlanned {
				if lock, lockErr := s.Lock(id); lockErr == nil {
					_ = os.Remove(filepath.Join(dir, name))
					_ = os.Remove(filepath.Join(dir, id+".lock"))
					_ = lock.Close()
					continue
				}
			}
		}
		kept = append(kept, item{name: name, mod: info.ModTime()})
	}
	if len(kept) <= JobsKept {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].mod.Before(kept[j].mod) })
	for _, old := range kept[:len(kept)-JobsKept] {
		id := strings.TrimSuffix(old.name, ".json")
		if p, loadErr := s.Load(id); loadErr == nil && p.State == StateRunning {
			continue
		}
		if lock, lockErr := s.Lock(id); lockErr == nil {
			_ = os.Remove(filepath.Join(dir, old.name))
			_ = os.Remove(filepath.Join(dir, id+".lock"))
			_ = lock.Close()
		}
	}
}

// ── View formatting (matching Ryoni's app-helpers.ts exact limits) ──

// Fit trims words to one line of at most n runes with no control characters.
func Fit(words string, n int) string {
	words = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, strings.TrimSpace(words))
	all := []rune(words)
	if len(all) <= n {
		return words
	}
	if n <= 1 {
		return string(all[:n])
	}
	head := (n - 1) / 2
	return string(all[:head]) + "…" + string(all[len(all)-(n-1-head):])
}

// FormatPlanView builds a PlanView guaranteed to satisfy Ryoni's `readPlan`.
func FormatPlanView(p *Plan) PlanView {
	rows := make([]PlanRow, 0, min(len(p.Changes), MaxPlanRows))
	for _, c := range p.Changes[:min(len(p.Changes), MaxPlanRows)] {
		lbl := Fit(c.Label, 200)
		if lbl == "" {
			lbl = Fit(c.Kind, 200)
		}
		rows = append(rows, PlanRow{
			Label: lbl,
			From:  Fit(c.From, 200),
			To:    Fit(c.To, 200),
		})
	}
	note := ""
	for _, one := range p.Notes {
		one = strings.TrimRight(strings.TrimSpace(one), ".")
		if one == "" {
			continue
		}
		next := strings.TrimSpace(note + " " + Fit(one, 299) + ".")
		if utf8.RuneCountInString(next) <= 300 {
			note = next
		}
	}
	yes := Fit(p.Yes, 24)
	if yes == "" {
		yes = "Apply"
	}
	title := Fit(p.Says, 80)
	if title == "" {
		title = "Hikari plan"
	}
	return PlanView{
		ID:    p.ID,
		State: p.State,
		Tool:  p.Tool,
		Title: title,
		Yes:   yes,
		Rows:  rows,
		Total: len(p.Changes),
		Note:  note,
		Warn:  p.Warn,
		Drawn: p.Drawn,
	}
}

// FormatShow builds a Show guaranteed to satisfy Ryoni's `readShow`.
func FormatShow(s *Show) *Show {
	if s == nil {
		return nil
	}
	out := &Show{
		Title: Fit(s.Title, 80),
		Items: make([]ShowItem, 0, min(len(s.Items), MaxShowItems)),
	}
	if s.Note != "" {
		out.Note = Fit(s.Note, 200)
	}
	for _, it := range s.Items {
		if len(out.Items) >= MaxShowItems {
			break
		}
		if !utf8.ValidString(it.Target) || utf8.RuneCountInString(it.Target) == 0 ||
			utf8.RuneCountInString(it.Target) > MaxTargetRunes || Fit(it.Target, MaxTargetRunes) != it.Target {
			continue
		}
		label := Fit(it.Label, 200)
		if label == "" {
			continue
		}
		out.Items = append(out.Items, ShowItem{
			Label:  label,
			Detail: Fit(it.Detail, 200),
			Target: it.Target,
		})
	}
	return out
}

// FormatPlanText builds the concise summary returned to the LLM.
func FormatPlanText(p *Plan) string {
	lines := []string{fmt.Sprintf("Plan %s: %s", p.ID, p.Says)}
	for _, n := range p.Notes {
		lines = append(lines, "Note: "+SanitizeText(n))
	}
	limit := min(8, len(p.Changes))
	for _, c := range p.Changes[:limit] {
		line := SanitizeText(c.Label)
		if c.From != "" && c.To != "" {
			line += fmt.Sprintf(": %s -> %s", SanitizeText(c.From), SanitizeText(c.To))
		} else if c.To != "" {
			line += " -> " + SanitizeText(c.To)
		}
		lines = append(lines, "- "+line)
	}
	if more := len(p.Changes) - limit; more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	lines = append(lines, "Nothing has changed yet. The person sees this plan and decides.")
	return strings.Join(lines, "\n")
}

// BuildWayView constructs the Ryoni `planBack` put-back preview for an applied plan.
func BuildWayView(p *Plan) *WayView {
	rows := make([]PlanRow, 0, min(len(p.Changes), MaxPlanRows))
	for i := len(p.Changes) - 1; i >= 0 && len(rows) < MaxPlanRows; i-- {
		c := p.Changes[i]
		if !c.Done || c.Back {
			continue
		}
		rows = append(rows, PlanRow{
			Label: Fit(c.Label, 200),
			From:  Fit(c.To, 200),
			To:    Fit(c.From, 200),
		})
	}
	return &WayView{
		Rows:  rows,
		Total: len(rows),
		Note:  "Reverts the changes applied by this plan.",
	}
}

// ── Privacy: strip the OS account name from paths/errors shown to models ──

// PlaceName converts a path under the user's home directory into ~/... so the
// OS account name is never disclosed to a model.
func PlaceName(path string) string {
	if path == "" {
		return ""
	}
	clean := filepath.Clean(path)
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		home = filepath.Clean(home)
		if clean == home {
			return "~"
		}
		if strings.HasPrefix(clean, home+string(filepath.Separator)) {
			return "~" + clean[len(home):]
		}
	}
	return SanitizeText(clean)
}

// SanitizeText replaces occurrences of $HOME and /home/<user> with ~.
func SanitizeText(text string) string {
	if text == "" {
		return ""
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		clean := filepath.Clean(home)
		text = strings.ReplaceAll(text, clean, "~")
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		re := regexp.MustCompile(`(?i)(/(?:home|media|mnt|users)/)` + regexp.QuoteMeta(u.Username) + `((?:[^\w.-]|$))`)
		text = re.ReplaceAllString(text, "${1}~${2}")
	}
	return text
}

// Nameless sanitizes an error before returning it to a model.
func Nameless(err error) error {
	if err == nil {
		return nil
	}
	clean := SanitizeText(err.Error())
	if clean == err.Error() {
		return err
	}
	return errors.New(clean)
}
