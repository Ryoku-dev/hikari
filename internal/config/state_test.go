package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStateEntryReturnsASnapshot(t *testing.T) {
	st, err := LoadState(testPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateEntry("epic", "baka", func(e *GameEntry) {
		e.PlayCount = 1
		e.Favorite = true
		e.Settings.WinePrefix = "/pfx/before"
	}); err != nil {
		t.Fatal(err)
	}

	snapshot := st.Entry("epic", "baka")
	if snapshot == nil {
		t.Fatal("entry missing")
	}

	if err := st.UpdateEntry("epic", "baka", func(e *GameEntry) {
		e.PlayCount = 5
		e.Favorite = false
		e.Settings.WinePrefix = "/pfx/after"
	}); err != nil {
		t.Fatal(err)
	}

	if snapshot.PlayCount != 1 || !snapshot.Favorite || snapshot.Settings.WinePrefix != "/pfx/before" {
		t.Fatalf("snapshot changed with the stored entry: %+v", snapshot)
	}
	fresh := st.Entry("epic", "baka")
	if fresh == snapshot {
		t.Fatal("Entry handed back the stored pointer")
	}
	if fresh.PlayCount != 5 || fresh.Favorite || fresh.Settings.WinePrefix != "/pfx/after" {
		t.Fatalf("stored entry not updated: %+v", fresh)
	}
}

func TestStateEntrySnapshotCopiesSettings(t *testing.T) {
	st, err := LoadState(testPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateEntry("epic", "baka", func(e *GameEntry) {
		e.Settings.Environment = []EnvVar{{Key: "DXVK_HUD", Value: "fps"}}
		e.Settings.Wrappers = []Wrapper{{Exe: "/usr/bin/gamemoderun"}}
		e.Settings.Gamescope = &GamescopeSettings{GameWidth: "1920", GameHeight: "1080"}
	}); err != nil {
		t.Fatal(err)
	}

	snapshot := st.Entry("epic", "baka")
	if snapshot == nil {
		t.Fatal("entry missing")
	}
	snapshot.Settings.Environment[0].Value = "mutated"
	snapshot.Settings.Wrappers = append(snapshot.Settings.Wrappers, Wrapper{Exe: "/usr/bin/mangohud"})
	snapshot.Settings.Gamescope.GameWidth = "9999"

	fresh := st.Entry("epic", "baka")
	if got := fresh.Settings.Environment; len(got) != 1 || got[0].Value != "fps" {
		t.Fatalf("snapshot shares the Environment slice with the store: %+v", got)
	}
	if got := fresh.Settings.Wrappers; len(got) != 1 || got[0].Exe != "/usr/bin/gamemoderun" {
		t.Fatalf("snapshot shares the Wrappers slice with the store: %+v", got)
	}
	if fresh.Settings.Gamescope == nil || fresh.Settings.Gamescope.GameWidth != "1920" {
		t.Fatalf("snapshot shares the Gamescope pointer with the store: %+v", fresh.Settings.Gamescope)
	}
}

// Regression: callers need ErrCorruptState to distinguish invalid JSON from
// non-JSON read failures (such as permission errors or a directory path) so
// they do not quarantine valid state files on transient I/O errors.
func TestLoadStateDistinguishesCorruptFromReadError(t *testing.T) {
	paths := testPaths(t)
	if err := os.MkdirAll(filepath.Dir(paths.State), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.State, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadState(paths); !errors.Is(err, ErrCorruptState) {
		t.Fatalf("corrupt JSON error = %v, want ErrCorruptState", err)
	}

	readErrPaths := testPaths(t)
	if err := os.MkdirAll(readErrPaths.State, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := LoadState(readErrPaths)
	if err == nil {
		t.Fatal("expected read error for directory state path")
	}
	if errors.Is(err, ErrCorruptState) {
		t.Fatalf("non-JSON read error must not match ErrCorruptState: %v", err)
	}
}

func TestStateSnapshotReturnsValues(t *testing.T) {
	st, err := LoadState(testPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateEntry("epic", "one", func(e *GameEntry) {
		e.Favorite = true
		e.PlayCount = 3
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutEntry("epic", "nilentry", nil); err != nil {
		t.Fatal(err)
	}
	snap := st.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("Snapshot len = %d, want 1 (nil entries omitted)", len(snap))
	}
	got, ok := snap[GameKey("epic", "one")]
	if !ok || !got.Favorite || got.PlayCount != 3 {
		t.Fatalf("Snapshot entry = %+v (ok=%v)", got, ok)
	}
	got.PlayCount = 99
	if fresh := st.Entry("epic", "one"); fresh.PlayCount != 3 {
		t.Fatalf("mutating Snapshot value affected store: %+v", fresh)
	}
}
