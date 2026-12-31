package launch

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"hikari/internal/engine"
)

func TestManagerPreservesHeadAndErrorLinesAndPersistsOnlyCrashes(t *testing.T) {
	crashDir := filepath.Join(t.TempDir(), "crash-logs")
	run := engine.NewRunner(slog.New(slog.DiscardHandler))
	m := NewManager(slog.New(slog.DiscardHandler), run)
	m.SetCrashLogDir(crashDir)

	// 1. Clean run writes NO crash file to disk.
	cleanPlan := &Plan{Argv: []string{"/bin/sh", "-c", "echo hello; exit 0"}}
	if err := m.Launch(context.Background(), "local", "clean-game", cleanPlan, nil); err != nil {
		t.Fatal(err)
	}
	waitForFinish(t, m, "local", "clean-game")
	if _, err := os.Stat(crashLogPath(crashDir, "local", "clean-game")); !os.IsNotExist(err) {
		t.Fatalf("clean run must not write a crash log file")
	}

	// 2. Crashing run that floods 300 noisy lines after an early error still preserves
	//    startup head lines AND the error line, and persists across daemon restarts.
	script := `echo "startup banner line"
echo "err:module:import_dll Library MSVCP140.dll (which is needed by L\"game.exe\") not found" >&2
i=0
while [ $i -lt 300 ]; do
  echo "noisy frame line $i"
  i=$((i+1))
done
exit 5`
	crashPlan := &Plan{Argv: []string{"/bin/sh", "-c", script}}
	if err := m.Launch(context.Background(), "local", "noisy-crash", crashPlan, nil); err != nil {
		t.Fatal(err)
	}
	rec := waitForFinish(t, m, "local", "noisy-crash")
	if rec.DroppedLines == 0 {
		t.Fatalf("expected tail ring to drop noisy lines, got total=%d dropped=%d", rec.TotalLines, rec.DroppedLines)
	}
	if len(rec.HeadLines) == 0 || !strings.Contains(rec.HeadLines[0], "startup banner line") {
		t.Fatalf("expected startup head line preserved, got %+v", rec.HeadLines)
	}
	if !slices.ContainsFunc(rec.ErrorLines, func(s string) bool { return strings.Contains(s, "MSVCP140.dll") }) {
		t.Fatalf("expected early MSVCP140.dll error preserved past 300 noisy lines, got %+v", rec.ErrorLines)
	}
	if strings.Contains(strings.Join(rec.Lines, "\n"), "MSVCP140.dll") {
		t.Fatalf("sanity check: tail ring should have evicted the early error")
	}

	// Fresh Manager simulating daemon restart reloads the persisted crash snapshot.
	m2 := NewManager(slog.New(slog.DiscardHandler), run)
	m2.SetCrashLogDir(crashDir)
	loaded, ok := m2.LastRun("local", "noisy-crash")
	if !ok || !loaded.Persisted || loaded.ExitCode != 5 {
		t.Fatalf("expected persisted crash reloaded after restart, got ok=%v rec=%+v", ok, loaded)
	}
	if !slices.ContainsFunc(loaded.ErrorLines, func(s string) bool { return strings.Contains(s, "MSVCP140.dll") }) {
		t.Fatalf("reloaded crash lost preserved error lines: %+v", loaded.ErrorLines)
	}

	// A subsequent clean exit clears the stale persisted crash snapshot.
	if err := m2.Launch(context.Background(), "local", "noisy-crash", cleanPlan, nil); err != nil {
		t.Fatal(err)
	}
	waitForFinish(t, m2, "local", "noisy-crash")
	if _, err := os.Stat(crashLogPath(crashDir, "local", "noisy-crash")); !os.IsNotExist(err) {
		t.Fatalf("clean exit must remove stale crash snapshot file")
	}
}

func waitForFinish(t *testing.T, m *Manager, store, id string) RunLog {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if rec, ok := m.LastRun(store, id); ok && !rec.Running {
			return rec
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("launch %s/%s never finished", store, id)
	return RunLog{}
}

func TestAnalyzeRunLogAndDiagnosticEnv(t *testing.T) {
	rec := RunLog{
		State:    StateCrashed,
		ExitCode: 1,
		ErrorLines: []string{
			`err:module:import_dll Library d3dcompiler_47.dll not found`,
			`error while loading shared libraries: libSDL2-2.0.so.0: cannot open shared object file`,
			`X Error of failed request: BadRRCrtc`,
			`err:vkd3d:vkCreateComputePipelines failed`,
			`wmvcore.dll stub failed to decode opening movie`,
			`vm.max_map_count limit hit (ENOMEM)`,
			`FATAL:sandbox_linux.cc gpu process isn't usable`,
		},
	}
	diag := AnalyzeRunLog(rec, nil)
	cats := map[string]bool{}
	for _, f := range diag.Findings {
		cats[f.Category] = true
	}
	for _, want := range []string{"missing_dll", "native_lib", "wayland", "dx12", "media", "memory", "nwjs"} {
		if !cats[want] {
			t.Fatalf("expected crash category %q, got findings: %+v", want, diag.Findings)
		}
	}
	if !slices.Contains(diag.RecommendedVerbs, "d3dcompiler_47") {
		t.Fatalf("expected d3dcompiler_47 verb matched from crash log, got %+v", diag.RecommendedVerbs)
	}

	// Silent early exit suggests a one-shot diagnostic launch.
	silent := AnalyzeRunLog(RunLog{
		State:      StateCrashed,
		ExitCode:   1,
		DurationMs: 420,
	}, nil)
	if !silent.SuggestedDiagnosticLaunch {
		t.Fatalf("expected SuggestedDiagnosticLaunch=true for silent early exit, got %+v", silent)
	}

	// DiagnosticEnv must stay targeted (err+all, warn+loaddll/module — never trace+all / fixme+all).
	env := DiagnosticEnv(WineProtonUmu)
	if env["WINEDEBUG"] != "err+all,warn+loaddll,warn+module" {
		t.Fatalf("unexpected diagnostic WINEDEBUG: %q", env["WINEDEBUG"])
	}
	if env["DXVK_LOG_LEVEL"] != "warn" || env["VKD3D_DEBUG"] != "warn" {
		t.Fatalf("unexpected diagnostic DXVK/VKD3D levels: %+v", env)
	}
}

func TestCollectExternalLogsDiscoverRecentOnly(t *testing.T) {
	gameDir := t.TempDir()
	prefixDir := t.TempDir()
	since := time.Now()

	bepLog := filepath.Join(gameDir, "BepInEx", "LogOutput.log")
	unityLog := filepath.Join(prefixDir, "drive_c", "users", "steamuser", "AppData", "LocalLow", "Studio", "MyGame", "Player.log")
	staleLog := filepath.Join(gameDir, "old_d3d11.log")

	writeFakeFile(t, bepLog, "[Info] BepInEx loaded\n[Error] Failed to load plugin.dll\n")
	writeFakeFile(t, unityLog, "d3d11: failed to create factory\n")
	writeFakeFile(t, staleLog, "err: old crash from last week\n")
	oldTime := since.Add(-48 * time.Hour)
	_ = os.Chtimes(staleLog, oldTime, oldTime)

	logs := CollectExternalLogs(gameDir, prefixDir, WinePlain, since)
	if len(logs) != 2 {
		t.Fatalf("expected 2 recent external logs (ignoring stale), got %d: %+v", len(logs), logs)
	}
	diag := AnalyzeRunLog(RunLog{}, logs)
	if !slices.ContainsFunc(diag.Findings, func(f CrashFinding) bool { return f.Category == "vulkan" }) {
		t.Fatalf("expected external Unity Player.log to trigger vulkan finding, got %+v", diag.Findings)
	}

	// readLogTailNotable drops the partial first line when seeking mid-file.
	bigLog := filepath.Join(gameDir, "big.log")
	content := strings.Repeat("A", 100) + "\nfirst complete line\nerr: real boom\n"
	writeFakeFile(t, bigLog, content)
	tailLines := readLogTailNotable(bigLog, 60, 10)
	if len(tailLines) != 1 || tailLines[0] != "err: real boom" {
		t.Fatalf("expected only complete error line after mid-file seek, got %+v", tailLines)
	}
	plainBig := filepath.Join(gameDir, "plain_big.log")
	writeFakeFile(t, plainBig, strings.Repeat("Z", 100)+"\ncomplete tail line\n")
	plainTail := readLogTailNotable(plainBig, 40, 10)
	if len(plainTail) != 1 || plainTail[0] != "complete tail line" {
		t.Fatalf("expected partial seek line dropped, got %+v", plainTail)
	}

	// Locale finding recommends hikari_prefix_plan(action='locale').
	locDiag := AnalyzeRunLog(RunLog{ErrorLines: []string{"SHIFT_JIS encoding error"}}, nil)
	if len(locDiag.Findings) == 0 || !strings.Contains(locDiag.Findings[0].FixHint, "action='locale'") {
		t.Fatalf("expected isolated locale fix hint, got %+v", locDiag.Findings)
	}
}
