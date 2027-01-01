package mods

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateStateMovesConfigAndRepointsStaging(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeFile(t, filepath.Join(home, ".config", "AmethystModManager", "games", "Skyrim", "paths.json"),
		`{"game_path":"/games/Skyrim","staging_path":"`+home+`/Games/Amethyst/Skyrim","deploy_mode":"hardlink"}`)
	writeFile(t, filepath.Join(home, "Games", "Amethyst", "Skyrim", "profiles", "default", "modlist.txt"), "SkyUI\n")

	root := t.TempDir()
	migrateState(root, home, nil)

	env := stateEnv(root)
	staging := filepath.Join(env["MOD_MANAGER_PROFILES_DIR"], "Skyrim")
	if _, err := os.Stat(filepath.Join(staging, "profiles", "default", "modlist.txt")); err != nil {
		t.Fatalf("staged mods were not carried over: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(env["XDG_CONFIG_HOME"], "AmethystModManager", "games", "Skyrim", "paths.json"))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data["staging_path"] != staging {
		t.Fatalf("staging_path = %v, want %s", data["staging_path"], staging)
	}
	if data["game_path"] != "/games/Skyrim" {
		t.Fatalf("game_path was rewritten: %v", data["game_path"])
	}
}

func TestMigrateStateLeavesTheOriginalInPlace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	original := filepath.Join(home, "Games", "Amethyst", "Skyrim", "mods", "SkyUI.esp")
	writeFile(t, original, "plugin")

	root := t.TempDir()
	migrateState(root, home, nil)
	migrateState(root, home, nil)

	if content, err := os.ReadFile(original); err != nil || string(content) != "plugin" {
		t.Fatalf("the Amethyst copy was disturbed: %v", err)
	}
	staging := filepath.Join(stateEnv(root)["MOD_MANAGER_PROFILES_DIR"], "Skyrim", "mods", "SkyUI.esp")
	if content, err := os.ReadFile(staging); err != nil || string(content) != "plugin" {
		t.Fatalf("the migrated copy is wrong: %v", err)
	}
}

// The migration must not mutate the old Amethyst install. It rewrites
// paths.json and deploy_state.json after linking them into the new tree, so
// those two files must be real copies rather than shared inodes.
func TestMigrateStateDoesNotRewriteTheOriginalConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldGame := filepath.Join(home, ".config", "AmethystModManager", "games", "Skyrim")
	oldStaging := filepath.Join(home, "Games", "Amethyst", "Skyrim")
	paths := `{"game_path":"/games/Skyrim","staging_path":"` + oldStaging + `"}`
	deploy := `{"deploy_active":true,"recovery_context":{"staging_root":{"path":"` + oldStaging + `","identity":{"device":54,"inode":1}}}}`
	writeFile(t, filepath.Join(oldGame, "paths.json"), paths)
	writeFile(t, filepath.Join(oldGame, "deploy_state.json"), deploy)

	root := t.TempDir()
	migrateState(root, home, nil)

	for name, want := range map[string]string{"paths.json": paths, "deploy_state.json": deploy} {
		got, err := os.ReadFile(filepath.Join(oldGame, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("original %s was modified:\n got: %s\nwant: %s", name, got, want)
		}
	}
}

func TestStateEnvKeepsTheBackendOutOfAmethystFolders(t *testing.T) {
	root := t.TempDir()
	env := stateEnv(root)
	for name, path := range env {
		if !underDir(path, root) {
			t.Fatalf("%s = %q, want it under %q", name, path, root)
		}
	}
	if env["XDG_CONFIG_HOME"] == "" || env["MOD_MANAGER_PROFILES_DIR"] == "" {
		t.Fatalf("stateEnv left a path unset: %v", env)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRepairDeployStateFollowsTheMovedStagingRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	oldRoot := filepath.Join(home, "Games", "Amethyst")
	game := "Cyberpunk 2077"
	writeFile(t, filepath.Join(home, ".config", "AmethystModManager", "games", game, "deploy_state.json"), `{
  "deploy_active": true,
  "last_deployed": "default",
  "recovery_context": {
    "profile_dir": "`+oldRoot+`/`+game+`/profiles/default",
    "filemap_path": "`+oldRoot+`/`+game+`/filemap.txt",
    "staging_root": {"path": "`+oldRoot+`/`+game+`", "identity": {"device": 54, "inode": 1}},
    "game_root": {"path": "/games/Cyberpunk 2077"}
  }
}`)

	root := t.TempDir()
	migrateState(root, home, nil)

	newGameRoot := filepath.Join(stateEnv(root)["MOD_MANAGER_PROFILES_DIR"], game)
	journal := filepath.Join(stateEnv(root)["XDG_CONFIG_HOME"], "AmethystModManager", "games", game, "deploy_state.json")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	context := data["recovery_context"].(map[string]any)
	if got := context["staging_root"].(map[string]any)["path"]; got != newGameRoot {
		t.Fatalf("staging_root = %v, want %s", got, newGameRoot)
	}
	if _, stale := context["staging_root"].(map[string]any)["identity"]; stale {
		t.Fatal("the moved folder kept the old identity")
	}
	if got := context["profile_dir"]; got != filepath.Join(newGameRoot, "profiles", "default") {
		t.Fatalf("profile_dir = %v", got)
	}
	if got := context["filemap_path"]; got != filepath.Join(newGameRoot, "filemap.txt") {
		t.Fatalf("filemap_path = %v", got)
	}
	if data["deploy_active"] != true {
		t.Fatal("the deployment was switched off")
	}
}

func TestFilegraphDirsCoverTheDaemonPrefix(t *testing.T) {
	root := t.TempDir()
	dirs := filegraphDirs(root, "")
	want := []string{root, filepath.Dir(root)}
	for _, dir := range want {
		found := false
		for _, got := range dirs {
			if got == dir {
				found = true
			}
		}
		if !found {
			t.Fatalf("filegraphDirs lost %s", dir)
		}
	}
	// An AppImage keeps the extension beside the daemon's prefix, not at /usr.
	t.Setenv("HIKARI_APPIMAGE_DIR", "/tmp/.mount_hikari")
	var appdir string
	for _, dir := range filegraphDirs(root, "") {
		if dir == "/tmp/.mount_hikari/usr/share/hikari" {
			appdir = dir
		}
	}
	if appdir == "" {
		t.Fatalf("filegraphDirs missed the AppImage tree: %v", dirs)
	}
}

func TestRewriteRootHandlesExactAndNestedPaths(t *testing.T) {
	home := t.TempDir()
	oldRoot := filepath.Join(home, "Games", "Amethyst")
	newRoot := filepath.Join(home, "data", "games")
	gamesDir := filepath.Join(home, "config", "games")

	// Exact root match must map to newRoot, never newRoot + oldRoot.
	writeFile(t, filepath.Join(gamesDir, "Exact", "paths.json"),
		`{"staging_path":"`+oldRoot+`"}`)
	writeFile(t, filepath.Join(gamesDir, "Trailing", "paths.json"),
		`{"staging_path":"`+oldRoot+`/"}`)
	writeFile(t, filepath.Join(gamesDir, "Sibling", "paths.json"),
		`{"staging_path":"`+oldRoot+`-other/Game"}`)
	if err := rewriteStaging(gamesDir, oldRoot, newRoot); err != nil {
		t.Fatalf("rewriteStaging: %v", err)
	}
	for game, want := range map[string]string{
		"Exact":    newRoot,
		"Trailing": newRoot,
		"Sibling":  oldRoot + "-other/Game",
	} {
		raw, err := os.ReadFile(filepath.Join(gamesDir, game, "paths.json"))
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		if got := data["staging_path"]; got != want {
			t.Fatalf("%s staging_path = %q, want %q", game, got, want)
		}
	}

	// Subdirectory under staging_root must be preserved, not collapsed.
	oldGameRoot := filepath.Join(oldRoot, "Skyrim")
	newGameRoot := filepath.Join(newRoot, "Skyrim")
	writeFile(t, filepath.Join(gamesDir, "Skyrim", "deploy_state.json"), `{
  "recovery_context": {
    "staging_root": {"path": "`+filepath.Join(oldGameRoot, "profiles", "alt")+`", "identity": {"inode": 9}},
    "profile_dir": "`+oldGameRoot+`",
    "filemap_path": "`+filepath.Join(oldGameRoot, "profiles", "alt", "filemap.txt")+`"
  }
}`)
	repaired, err := repairDeployState(gamesDir, newRoot, oldRoot)
	if err != nil || repaired != 1 {
		t.Fatalf("repairDeployState = (%d, %v), want (1, nil)", repaired, err)
	}
	raw, err := os.ReadFile(filepath.Join(gamesDir, "Skyrim", "deploy_state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	ctx := data["recovery_context"].(map[string]any)
	wantSub := filepath.Join(newGameRoot, "profiles", "alt")
	if got := ctx["staging_root"].(map[string]any)["path"]; got != wantSub {
		t.Fatalf("staging_root.path = %q, want %q", got, wantSub)
	}
	if _, hasID := ctx["staging_root"].(map[string]any)["identity"]; hasID {
		t.Fatal("staging_root kept stale identity")
	}
	if got := ctx["profile_dir"]; got != newGameRoot {
		t.Fatalf("profile_dir = %q, want %q", got, newGameRoot)
	}
	if got := ctx["filemap_path"]; got != filepath.Join(wantSub, "filemap.txt") {
		t.Fatalf("filemap_path = %q, want %q", got, filepath.Join(wantSub, "filemap.txt"))
	}
}

func TestCopyTreeRewritesAbsoluteInternalSymlinks(t *testing.T) {
	home := t.TempDir()
	oldStaging := filepath.Join(home, "Games", "Amethyst")
	realMod := filepath.Join(oldStaging, "Skyrim", "profiles", "default", "mods", "SkyUI")
	writeFile(t, filepath.Join(realMod, "SkyUI.esp"), "plugin")

	altMods := filepath.Join(oldStaging, "Skyrim", "profiles", "alt", "mods")
	if err := os.MkdirAll(altMods, 0o755); err != nil {
		t.Fatal(err)
	}
	// Absolute symlink pointing inside oldStaging must be rewritten.
	absLink := filepath.Join(altMods, "SkyUI")
	if err := os.Symlink(realMod, absLink); err != nil {
		t.Fatal(err)
	}
	// Relative symlink and external absolute symlink must stay untouched.
	relLink := filepath.Join(altMods, "RelMod")
	if err := os.Symlink("../../default/mods/SkyUI", relLink); err != nil {
		t.Fatal(err)
	}
	extLink := filepath.Join(altMods, "ExtMod")
	if err := os.Symlink("/usr/share/foo", extLink); err != nil {
		t.Fatal(err)
	}

	root := t.TempDir()
	migrateState(root, home, nil)

	newStaging := stateEnv(root)["MOD_MANAGER_PROFILES_DIR"]
	newAltMods := filepath.Join(newStaging, "Skyrim", "profiles", "alt", "mods")

	wantAbs := filepath.Join(newStaging, "Skyrim", "profiles", "default", "mods", "SkyUI")
	if got, err := os.Readlink(filepath.Join(newAltMods, "SkyUI")); err != nil || got != wantAbs {
		t.Fatalf("internal abs symlink = %q (err=%v), want %q", got, err, wantAbs)
	}
	if got, err := os.Readlink(filepath.Join(newAltMods, "RelMod")); err != nil || got != "../../default/mods/SkyUI" {
		t.Fatalf("relative symlink = %q (err=%v), want untouched", got, err)
	}
	if got, err := os.Readlink(filepath.Join(newAltMods, "ExtMod")); err != nil || got != "/usr/share/foo" {
		t.Fatalf("external symlink = %q (err=%v), want untouched", got, err)
	}
}
