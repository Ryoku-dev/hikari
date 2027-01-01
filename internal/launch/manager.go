package launch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"hikari/internal/atomicfile"
	"hikari/internal/config"
	"hikari/internal/engine"
	"hikari/internal/providers/common"
)

const (
	StateLaunching = "launching"
	StatePlaying   = "playing"
	StateStopped   = "stopped"
	StateCrashed   = "crashed"

	PhasePrepare = "prepare"
	PhaseLaunch  = "launch"
	PhaseRuntime = "runtime"
)

type Manager struct {
	log      *slog.Logger
	runner   *engine.Runner
	crashDir string

	mu        sync.Mutex
	running   map[string]*runningGame
	last      map[string]*RunLog
	errorSeen map[string]map[string]struct{}
}

func (m *Manager) SetCrashLogDir(dir string) {
	m.mu.Lock()
	m.crashDir = dir
	m.mu.Unlock()
}

type RunLog struct {
	Store        string    `json:"store"`
	ID           string    `json:"id"`
	Running      bool      `json:"running"`
	State        string    `json:"state"`
	Phase        string    `json:"phase,omitempty"`
	Diagnostic   bool      `json:"diagnostic,omitempty"`
	Persisted    bool      `json:"persisted,omitempty"`
	ExitCode     int       `json:"exit_code"`
	Canceled     bool      `json:"canceled,omitempty"`
	Error        string    `json:"error,omitempty"`
	StartedAt    time.Time `json:"started_at"`
	EndedAt      time.Time `json:"ended_at,omitempty"`
	DurationMs   int64     `json:"duration_ms,omitempty"`
	TotalLines   int       `json:"total_lines,omitempty"`
	DroppedLines int       `json:"dropped_lines,omitempty"`
	HeadLines    []string  `json:"head_lines,omitempty"`
	ErrorLines   []string  `json:"error_lines,omitempty"`
	Lines        []string  `json:"lines"`
}

const (
	maxRunLines   = 200
	maxHeadLines  = 40
	maxErrorLines = 60
	maxLineChars  = 400
)

type RunningGame struct {
	Store     string    `json:"store"`
	ID        string    `json:"id"`
	State     string    `json:"state"`
	Pid       int       `json:"pid,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

type runningGame struct {
	store   string
	id      string
	state   string
	pid     int
	started time.Time
	cancel  context.CancelFunc
	stopped chan struct{}

	sidecars []*exec.Cmd
}

func NewManager(log *slog.Logger, runner *engine.Runner) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		log:       log,
		runner:    runner,
		running:   map[string]*runningGame{},
		last:      map[string]*RunLog{},
		errorSeen: map[string]map[string]struct{}{},
	}
}

func (m *Manager) Launch(ctx context.Context, store, id string, plan *Plan, onState func(state string, pid int)) error {
	key := store + "/" + id
	if plan == nil || len(plan.Argv) == 0 {
		return fmt.Errorf("no executable to launch for %s", key)
	}
	m.mu.Lock()
	if _, busy := m.running[key]; busy {
		m.mu.Unlock()
		return fmt.Errorf("%s is already running", key)
	}
	runCtx, cancel := context.WithCancel(ctx)
	rg := &runningGame{
		store: store, id: id, state: StateLaunching,
		started: time.Now(), cancel: cancel, stopped: make(chan struct{}),
	}
	rec := &RunLog{
		Store:      store,
		ID:         id,
		Running:    true,
		State:      StateLaunching,
		Phase:      PhasePrepare,
		Diagnostic: plan.Diagnostic,
		StartedAt:  time.Now(),
	}
	m.last[key] = rec
	m.errorSeen[key] = map[string]struct{}{}
	m.running[key] = rg
	m.mu.Unlock()

	if onState != nil {
		onState(StateLaunching, 0)
	}
	go func() {
		defer close(rg.stopped)

		if plan.Prepare != nil {
			if err := plan.Prepare(runCtx); err != nil {
				m.log.Error("launch preparation failed", "game", key, "err", err)
				m.finish(key, StateCrashed, 0, false, err)
				if onState != nil {
					onState(StateCrashed, 0)
				}
				return
			}
		}
		// A stop can land while the prefix is being prepared. Starting the game
		// after that would make the UI report it as playing, only for the
		// watchdog to kill it a moment later.
		if runCtx.Err() != nil {
			m.finish(key, StateStopped, 0, true, nil)
			if onState != nil {
				onState(StateStopped, 0)
			}
			return
		}
		if plan.BeforeScript != "" {
			if err := m.runHookScript(runCtx, plan.BeforeScript, plan, func(line string) {
				m.recordLine(key, line)
			}); err != nil {
				if runCtx.Err() != nil {
					m.finish(key, StateStopped, 0, true, nil)
					if onState != nil {
						onState(StateStopped, 0)
					}
					return
				}
				m.log.Error("before-launch script failed", "game", key, "err", err)
				m.finish(key, StateCrashed, 1, false, fmt.Errorf("before_script failed: %w", err))
				if onState != nil {
					onState(StateCrashed, 0)
				}
				return
			}
		}
		m.mu.Lock()
		if rec := m.last[key]; rec != nil {
			rec.Phase = PhaseLaunch
		}
		m.mu.Unlock()
		for _, sc := range plan.Sidecars {
			if len(sc.Argv) == 0 {
				continue
			}
			cmd := exec.Command(sc.Argv[0], sc.Argv[1:]...)
			cmd.Env = os.Environ()
			for k, v := range sc.Env {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			if err := cmd.Start(); err != nil {
				m.log.Warn("sidecar failed to start", "name", sc.Name, "err", err)
				continue
			}
			m.mu.Lock()
			rg.sidecars = append(rg.sidecars, cmd)
			m.mu.Unlock()
		}
		res := m.runner.Run(runCtx, plan.Argv[0], plan.Argv[1:], engine.RunOptions{
			Env: plan.Env,
			Dir: plan.Cwd,
			OnLine: func(line string) {
				m.recordLine(key, line)
			},
			OnStart: func(pid int) {
				m.mu.Lock()
				rg.pid = pid
				rg.state = StatePlaying
				if rec := m.last[key]; rec != nil {
					rec.Phase = PhaseRuntime
				}
				m.mu.Unlock()
				if onState != nil {
					onState(StatePlaying, pid)
				}
			},
		})
		if !res.Canceled && res.Err == nil && plan.Prefix != "" {
			m.adoptPrefix(runCtx, plan.Prefix, plan.Exe, rg.started, func(pid int) {
				m.log.Debug("game outlived the engine", "game", key, "pid", pid)
				m.mu.Lock()
				rg.pid = pid
				rg.state = StatePlaying
				m.mu.Unlock()
				if onState != nil {
					onState(StatePlaying, pid)
				}
			})
		}
		for _, sc := range rg.sidecars {
			if sc.Process != nil {
				_ = sc.Process.Kill()
				_ = sc.Wait()
			}
		}
		if plan.AfterScript != "" {
			afterCtx, afterCancel := context.WithTimeout(context.Background(), 60*time.Second)
			if afterErr := m.runHookScript(afterCtx, plan.AfterScript, plan, func(line string) {
				m.recordLine(key, line)
			}); afterErr != nil {
				m.log.Warn("after-launch script failed", "game", key, "err", afterErr)
			}
			afterCancel()
		}
		err := res.Err
		if res.Canceled {
			err = nil
		} else if err != nil {
			// Prefer the engine's own message over the bare exit status. A clean
			// exit stays clean: wine and proton chatter on stderr on every run, so
			// any stderr output is not by itself a crash.
			if msg := common.FirstLines(res.Stderr, 1); msg != "" {
				err = errors.New(msg)
			}
		}
		state := StateStopped
		if err != nil {
			state = StateCrashed
			m.log.Error("game exited with error", "game", key, "err", err)
		}
		m.finish(key, state, res.ExitCode, res.Canceled, err)
		if onState != nil {
			onState(state, 0)
		}
	}()
	return nil
}

func (m *Manager) recordLine(key, raw string) {
	line := raw
	if len(line) > maxLineChars {
		line = line[:maxLineChars-1] + "…"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec := m.last[key]
	if rec == nil {
		return
	}
	rec.TotalLines++
	if len(rec.HeadLines) < maxHeadLines {
		rec.HeadLines = append(rec.HeadLines, line)
	}
	// stop scanning once we hit the cap or noisy games burn CPU for nothing
	if len(rec.ErrorLines) < maxErrorLines && IsNotableLine(line) {
		seen := m.errorSeen[key]
		if seen == nil {
			seen = map[string]struct{}{}
			m.errorSeen[key] = seen
		}
		if _, dup := seen[line]; !dup {
			seen[line] = struct{}{}
			rec.ErrorLines = append(rec.ErrorLines, line)
		}
	}
	if len(rec.Lines) < maxRunLines {
		rec.Lines = append(rec.Lines, line)
	} else {
		// Shift in place to avoid retaining an ever-growing backing array.
		copy(rec.Lines, rec.Lines[1:])
		rec.Lines[maxRunLines-1] = line
		rec.DroppedLines++
	}
}

func (m *Manager) finish(key, state string, code int, canceled bool, err error) {
	m.mu.Lock()
	delete(m.running, key)
	delete(m.errorSeen, key)
	rec := m.last[key]
	if rec == nil {
		m.mu.Unlock()
		return
	}
	rec.Running = false
	rec.State = state
	rec.ExitCode = code
	rec.Canceled = canceled
	rec.EndedAt = time.Now()
	if !rec.StartedAt.IsZero() {
		rec.DurationMs = rec.EndedAt.Sub(rec.StartedAt).Milliseconds()
	}
	if err != nil {
		rec.Error = err.Error()
	}
	var persistSnap *RunLog
	var removeCrashPath string
	crashDir := m.crashDir
	if crashDir != "" && !canceled {
		if state == StateCrashed || code != 0 {
			cp := cloneRunLog(*rec)
			cp.Persisted = true
			persistSnap = &cp
		} else if state == StateStopped && code == 0 {
			removeCrashPath = crashLogPath(crashDir, rec.Store, rec.ID)
		}
	}
	m.mu.Unlock()

	// don't leave a stale crash file behind after a clean run
	if persistSnap != nil {
		if path := crashLogPath(crashDir, persistSnap.Store, persistSnap.ID); path != "" {
			if raw, mErr := json.Marshal(persistSnap); mErr == nil {
				_ = atomicfile.Write(path, raw)
			}
		}
	} else if removeCrashPath != "" {
		_ = os.Remove(removeCrashPath)
	}
}

func cloneRunLog(rec RunLog) RunLog {
	cp := rec
	cp.Lines = append([]string(nil), rec.Lines...)
	cp.HeadLines = append([]string(nil), rec.HeadLines...)
	cp.ErrorLines = append([]string(nil), rec.ErrorLines...)
	return cp
}

var safeCrashIDRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func crashLogPath(dir, store, id string) string {
	if dir == "" || store == "" || id == "" {
		return ""
	}
	s := safeCrashIDRe.ReplaceAllString(store, "_")
	i := safeCrashIDRe.ReplaceAllString(id, "_")
	return filepath.Join(dir, s+"__"+i+".json")
}

func (m *Manager) LastRun(store, id string) (RunLog, bool) {
	m.mu.Lock()
	rec, ok := m.last[store+"/"+id]
	crashDir := m.crashDir
	if ok {
		cp := cloneRunLog(*rec)
		m.mu.Unlock()
		return cp, true
	}
	m.mu.Unlock()

	// Fall back to the last persisted crash log from a prior daemon session.
	if crashDir != "" {
		if path := crashLogPath(crashDir, store, id); path != "" {
			if raw, err := os.ReadFile(path); err == nil && len(raw) <= 256*1024 {
				var loaded RunLog
				if json.Unmarshal(raw, &loaded) == nil {
					loaded.Running = false
					loaded.Persisted = true
					return loaded, true
				}
			}
		}
	}
	return RunLog{}, false
}

const prefixPollInterval = 2 * time.Second

// prefixStartSlack forgives /proc start-time rounding when a launch polls for
// its own process a moment after spawning it.
const prefixStartSlack = 2 * time.Second

func (m *Manager) adoptPrefix(ctx context.Context, prefix, exe string, since time.Time, onPlay func(pid int)) {
	pid, ok := launchPID(prefix, exe, since)
	if !ok {
		select {
		case <-ctx.Done():
			return
		case <-time.After(prefixPollInterval):
		}
		if pid, ok = launchPID(prefix, exe, since); !ok {
			return
		}
	}
	onPlay(pid)
	t := time.NewTicker(prefixPollInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			terminatePID(pid, 2*time.Second)
			return
		case <-t.C:
			if _, alive := launchPID(prefix, exe, since); !alive {
				m.log.Debug("game left the prefix", "prefix", prefix)
				return
			}
		}
	}
}

func terminatePID(pid int, grace time.Duration) {
	if pid <= 0 {
		return
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

var wineInfraDaemons = map[string]bool{
	"wineserver":     true,
	"services.exe":   true,
	"winedevice.exe": true,
	"plugplay.exe":   true,
	"rpcss.exe":      true,
	"svchost.exe":    true,
	"explorer.exe":   true,
	"conhost.exe":    true,
	"tabtip.exe":     true,
	"start.exe":      true,
}

// IsWineInfraProcess reports whether pid belongs to a background Wine
// infrastructure daemon rather than a game executable.
func IsWineInfraProcess(pid int) bool {
	if comm, err := os.ReadFile(filepath.Join("/proc", fmt.Sprintf("%d", pid), "comm")); err == nil {
		name := strings.ToLower(strings.TrimSpace(string(comm)))
		if wineInfraDaemons[name] {
			return true
		}
	}
	cmd := PrefixCmdline(pid)
	if cmd == "" {
		return false
	}
	first := strings.Fields(cmd)
	if len(first) == 0 {
		return false
	}
	exe := strings.ToLower(first[0])
	if i := strings.LastIndexAny(exe, `/\`); i >= 0 {
		exe = exe[i+1:]
	}
	return wineInfraDaemons[exe]
}

// launchPID picks a process that this launch started, never a leftover from an
// earlier session: the game's own executable when it is still there, otherwise
// anything non-infrastructure that appeared in the prefix after the launch began.
func launchPID(prefix, exe string, since time.Time) (int, bool) {
	// filepath.Base("") is ".", which would match every process whose command
	// line has a dot in it (wineserver, services.exe, ...). With no executable
	// to look for, fall through to the newest non-daemon process in the prefix.
	game := ""
	if strings.TrimSpace(exe) != "" {
		game = strings.ToLower(filepath.Base(exe))
	}
	best, bestStart, found := 0, time.Time{}, false
	for _, pid := range PrefixProcesses(prefix) {
		start := PrefixStart(pid)
		if !start.IsZero() && start.Before(since.Add(-prefixStartSlack)) {
			continue
		}
		if game != "" && strings.Contains(strings.ToLower(PrefixCmdline(pid)), game) {
			return pid, true
		}
		if IsWineInfraProcess(pid) {
			continue
		}
		// Equal start times mean the same clock tick, where the higher pid is
		// the later process.
		if !found || start.After(bestStart) || (start.Equal(bestStart) && pid > best) {
			best, bestStart, found = pid, start, true
		}
	}
	return best, found
}

func (m *Manager) Stop(key string) error {
	m.mu.Lock()
	rg := m.running[key]
	m.mu.Unlock()
	if rg == nil {
		return fmt.Errorf("%s is not running", key)
	}
	rg.cancel()
	select {
	case <-rg.stopped:
		return nil
	case <-time.After(5 * time.Second):
		return fmt.Errorf("%s did not stop within 5s; it may need SIGKILL", key)
	}
}

func (m *Manager) LaunchFake(ctx context.Context, store, id string, life time.Duration, onState func(state string, pid int)) error {
	key := store + "/" + id
	m.mu.Lock()
	if _, busy := m.running[key]; busy {
		m.mu.Unlock()
		return fmt.Errorf("%s is already running", key)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	rg := &runningGame{
		store: store, id: id, state: StatePlaying, pid: 4200 + len(key)%1000,
		started: time.Now(), cancel: cancel, stopped: make(chan struct{}),
	}
	rec := &RunLog{Store: store, ID: id, Running: true, State: StatePlaying, StartedAt: time.Now()}
	m.last[key] = rec
	m.running[key] = rg
	m.mu.Unlock()

	if onState != nil {
		onState(StateLaunching, 0)
		onState(StatePlaying, rg.pid)
	}
	go func() {
		defer close(rg.stopped)
		select {
		case <-runCtx.Done():
		case <-ctx.Done():
			cancel()
		case <-time.After(life):
			cancel()
		}
		m.finish(key, StateStopped, 0, false, nil)
		if onState != nil {
			onState(StateStopped, 0)
		}
	}()
	return nil
}

func (m *Manager) Running() []RunningGame {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RunningGame, 0, len(m.running))
	for _, rg := range m.running {
		out = append(out, RunningGame{
			Store: rg.store, ID: rg.id, State: rg.state,
			Pid: rg.pid, StartedAt: rg.started,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Store != out[j].Store {
			return out[i].Store < out[j].Store
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (m *Manager) IsRunning(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.running[key]
	return ok
}

func (m *Manager) runHookScript(ctx context.Context, script string, plan *Plan, onLine func(string)) error {
	script = strings.TrimSpace(script)
	if script == "" {
		return nil
	}
	var bin string
	var args []string
	if info, err := os.Stat(script); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		bin = script
	} else {
		bin = "/bin/sh"
		args = []string{"-c", script}
	}
	res := m.runner.Run(ctx, bin, args, engine.RunOptions{
		Env:    plan.Env,
		Dir:    plan.Cwd,
		OnLine: onLine,
	})
	if res.Canceled {
		if err := ctx.Err(); err != nil {
			return err
		}
		return context.Canceled
	}
	if res.Err != nil {
		if msg := common.FirstLines(res.Stderr, 1); msg != "" {
			return errors.New(msg)
		}
		return res.Err
	}
	return nil
}

func RunInPrefix(ctx context.Context, runner *engine.Runner, settings config.GameSettings, eng *engine.Manager, argv []string, cwd string) error {
	wt, err := selectWine(settings, eng)
	if err != nil {
		return err
	}
	env, err := SetupWineEnvVars(settings, wt, "run-in-prefix", userHomeDir())
	if err != nil {
		return err
	}
	if settings.WinePrefix != "" {
		env["WINEPREFIX"] = settings.WinePrefix
	}
	var full []string
	switch wt {
	case WinePlain:
		bin := settings.WineVersion.Bin
		if bin == "" {
			var err error
			bin, err = eng.Require(engine.Wine)
			if err != nil {
				return err
			}
		}
		SetupWineLibEnv(settings, wt, bin, env)
		full = append([]string{bin}, argv...)
	case WineProtonUmu:
		umu, err := eng.Require(engine.Umu)
		if err != nil {
			return err
		}
		full = append([]string{umu}, argv...)
	case WineProtonDirect:
		full = append([]string{settings.WineVersion.Bin, "run"}, argv...)
	default:
		return fmt.Errorf("cannot run in prefix for wine type %q", wt)
	}
	res := runner.Run(ctx, full[0], full[1:], engine.RunOptions{Env: env, Dir: cwd})
	if res.Canceled {
		err := ctx.Err()
		if err == nil {
			err = context.Canceled
		}
		return fmt.Errorf("command in prefix canceled: %w", err)
	}
	if res.Err != nil {
		return fmt.Errorf("command in prefix failed: %s", res.Stderr)
	}
	return nil
}
