package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hikari/internal/api"
	"hikari/internal/library"
)

func TestWinePrefixInitSetsWineLibEnvForPlainWine(t *testing.T) {
	d, client := startDaemon(t)
	_ = d
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	libDir := filepath.Join(root, "lib")
	lib64Dir := filepath.Join(root, "lib64")
	for _, dir := range []string{binDir, filepath.Join(libDir, "wine"), filepath.Join(lib64Dir, "wine")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	envFile := filepath.Join(root, "env.txt")
	wineBin := filepath.Join(binDir, "wine")
	script := "#!/bin/sh\n" +
		"echo \"LD_LIBRARY_PATH=$LD_LIBRARY_PATH\" > " + envFile + "\n" +
		"echo \"WINEDLLPATH=$WINEDLLPATH\" >> " + envFile + "\n" +
		"mkdir -p \"$WINEPREFIX\"\n" +
		"touch \"$WINEPREFIX/system.reg\" \"$WINEPREFIX/user.reg\"\n"
	if err := os.WriteFile(wineBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	exe := filepath.Join(t.TempDir(), "game.exe")
	if err := os.WriteFile(exe, []byte("MZ"), 0o755); err != nil {
		t.Fatal(err)
	}
	var g library.Game
	if err := client.Call("game.add_local", map[string]any{
		"title": "WineLibTest", "executable": exe, "platform": "Windows",
	}, &g); err != nil {
		t.Fatal(err)
	}
	prefix := t.TempDir()
	if err := client.Call("game.settings.set", map[string]any{
		"store": "local", "id": g.ID,
		"settings": map[string]any{
			"wine_prefix":  prefix,
			"wine_version": map[string]any{"type": "wine", "bin": wineBin},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}

	if err := client.Call("wine.prefix.init", map[string]any{
		"store": "local", "id": g.ID,
	}, nil); err != nil {
		t.Fatalf("wine.prefix.init: %v", err)
	}
	b, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("fake wine did not run: %v", err)
	}
	got := string(b)
	if !strings.Contains(got, lib64Dir) {
		t.Fatalf("wine.prefix.init omitted lib64Dir in LD_LIBRARY_PATH: %q", got)
	}
	if !strings.Contains(got, filepath.Join(lib64Dir, "wine")) {
		t.Fatalf("wine.prefix.init omitted lib64Dir/wine in WINEDLLPATH: %q", got)
	}
}

func TestWinePrefixOverridesRefusesRunningGame(t *testing.T) {
	_, client := startDaemon(t)
	prefix := t.TempDir()
	regPath := filepath.Join(prefix, "user.reg")
	const orig = "WINE REGISTRY Version 2\n"
	if err := os.WriteFile(regPath, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sleep", "30")
	cmd.Env = append(os.Environ(), "WINEPREFIX="+prefix)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	err := client.Call("wine.prefix.overrides", map[string]any{
		"prefix": prefix,
		"set":    map[string]string{"dxgi": "native,builtin"},
	}, nil)
	var apiErr *api.Error
	if !errors.As(err, &apiErr) || apiErr.Code != api.CodeBusy {
		t.Fatalf("expected CodeBusy while game runs in prefix, got %v", err)
	}
	after, _ := os.ReadFile(regPath)
	if string(after) != orig {
		t.Fatalf("user.reg was modified while game was running: %q", after)
	}
}
