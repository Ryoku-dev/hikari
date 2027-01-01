package launch

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hikari/internal/config"
	"hikari/internal/engine"
)

func waitRunDone(t *testing.T, m *Manager, store, id string) RunLog {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if rec, ok := m.LastRun(store, id); ok && !rec.Running {
			return rec
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the launch never finished")
	return RunLog{}
}

// Wine and Proton write warnings to stderr on almost every run, so a clean exit
// has to stay a clean exit: the first stderr line is only the error message
// when the run actually failed (non-zero exit).
func TestCleanExitWithStderrIsNotACrash(t *testing.T) {
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	plan := &Plan{Argv: []string{"/bin/sh", "-c", "echo 'fixme: harmless warning' >&2; exit 0"}}
	if err := m.Launch(context.Background(), "local", "clean", plan, nil); err != nil {
		t.Fatal(err)
	}
	rec := waitRunDone(t, m, "local", "clean")
	if rec.ExitCode != 0 {
		t.Fatalf("exit code = %d, want 0", rec.ExitCode)
	}
	if rec.State != StateStopped {
		t.Fatalf("state = %q, want %q (error %q)", rec.State, StateStopped, rec.Error)
	}
	if rec.Error != "" {
		t.Fatalf("error = %q, want empty on a clean exit", rec.Error)
	}
}

// A stop that lands while the prefix is being prepared must not start the game
// and then tell the UI it is playing.
func TestStopDuringPrepareDoesNotStartTheGame(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "started")
	prepared := make(chan struct{})
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	plan := &Plan{
		Argv: []string{"/bin/sh", "-c", "echo started > " + marker},
		Prepare: func(ctx context.Context) error {
			close(prepared)
			<-ctx.Done()
			return nil
		},
	}
	states := make(chan string, 16)
	if err := m.Launch(context.Background(), "local", "late", plan, func(state string, pid int) {
		states <- state
	}); err != nil {
		t.Fatal(err)
	}
	<-prepared
	if err := m.Stop("local/late"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	close(states)
	for state := range states {
		if state == StatePlaying {
			t.Fatal("the game was started after the stop request")
		}
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("the game process ran after the stop request")
	}
	rec, ok := m.LastRun("local", "late")
	if !ok || rec.State != StateStopped || rec.Running {
		t.Fatalf("last run = %+v, want a stopped session", rec)
	}
}

func TestLaunchWithoutAnExecutableFailsCleanly(t *testing.T) {
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	if err := m.Launch(context.Background(), "local", "x", &Plan{}, nil); err == nil {
		t.Fatal("an empty launch plan must fail instead of panicking")
	}
	if err := m.Launch(context.Background(), "local", "x", nil, nil); err == nil {
		t.Fatal("a nil launch plan must fail instead of panicking")
	}
}

func TestRunInPrefixReportsCanceled(t *testing.T) {
	dir := t.TempDir()
	wine := filepath.Join(dir, "wine")
	if err := os.WriteFile(wine, []byte("#!/bin/sh\nsleep 10\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := FactorySettings(config.DefaultsSettings{})
	s.WinePrefix = t.TempDir()
	s.WineVersion = config.WineVersion{Type: "wine", Bin: wine}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := engine.NewRunner(slog.New(slog.DiscardHandler))
	eng := engine.NewManager(config.EnginesSettings{}, r)
	err := RunInPrefix(ctx, r, s, eng, []string{"setup.exe"}, dir)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want wrapped context.Canceled", err)
	}
}

func TestCrashedLaunchDoesNotAdoptPrefix(t *testing.T) {
	// Even with a prefix set, a non-zero exit must report StateCrashed and
	// must not invoke adoptPrefix (which would mask the crash as StatePlaying).
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	plan := &Plan{
		Argv:   []string{"/bin/sh", "-c", "echo 'boom' >&2; exit 2"},
		Prefix: t.TempDir(),
	}
	states := make(chan string, 8)
	if err := m.Launch(context.Background(), "epic", "crash", plan, func(state string, pid int) {
		states <- state
	}); err != nil {
		t.Fatal(err)
	}
	rec := waitRunDone(t, m, "epic", "crash")
	if rec.State != StateCrashed || rec.ExitCode != 2 {
		t.Fatalf("last run = %+v, want crashed with exit 2", rec)
	}
	if !strings.Contains(rec.Error, "boom") {
		t.Fatalf("error = %q, want boom", rec.Error)
	}
}

func TestBeforeAndAfterScriptsExecute(t *testing.T) {
	dir := t.TempDir()
	orderFile := filepath.Join(dir, "order.txt")
	plan := &Plan{
		Argv:         []string{"/bin/sh", "-c", "echo game:$HOOK_ENV >> " + orderFile},
		Env:          map[string]string{"HOOK_ENV": "ok"},
		Cwd:          dir,
		BeforeScript: "echo before:$HOOK_ENV >> " + orderFile,
		AfterScript:  "echo after:$HOOK_ENV >> " + orderFile,
	}
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	if err := m.Launch(context.Background(), "local", "hooks", plan, nil); err != nil {
		t.Fatal(err)
	}
	rec := waitRunDone(t, m, "local", "hooks")
	if rec.State != StateStopped {
		t.Fatalf("state = %q (err=%q), want stopped", rec.State, rec.Error)
	}
	b, err := os.ReadFile(orderFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "before:ok\ngame:ok\nafter:ok\n"
	if string(b) != want {
		t.Fatalf("execution order = %q, want %q", string(b), want)
	}
}

func TestBeforeScriptFailureAbortsLaunch(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "game-ran")
	plan := &Plan{
		Argv:         []string{"/bin/sh", "-c", "touch " + marker},
		BeforeScript: "echo 'preflight denied' >&2; exit 3",
	}
	m := NewManager(slog.New(slog.DiscardHandler), engine.NewRunner(slog.New(slog.DiscardHandler)))
	if err := m.Launch(context.Background(), "local", "abort", plan, nil); err != nil {
		t.Fatal(err)
	}
	rec := waitRunDone(t, m, "local", "abort")
	if rec.State != StateCrashed {
		t.Fatalf("state = %q, want crashed", rec.State)
	}
	if !strings.Contains(rec.Error, "preflight denied") {
		t.Fatalf("error = %q, want preflight denied", rec.Error)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("game ran despite before_script failure")
	}
}
