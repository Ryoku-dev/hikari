package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"hikari/internal/api"
	"hikari/internal/secrets"
)

// Regression: a locked Secret Service makes go-keyring park on an unlock
// prompt. Startup used to read the SteamGridDB key (and migrate settings)
// before claiming the socket, so the daemon never came up. The socket must
// answer while the keyring read is parked, a call that needs the key must fail
// with a clear error instead of hanging, and the key must reach the searcher
// once the keyring is unlocked.
func TestSocketAnswersWhileTheKeyringIsLocked(t *testing.T) {
	cfgRoot := t.TempDir()
	runtime := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgRoot)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(cfgRoot, "heroic-absent"))
	t.Setenv("HIKARI_SGDB_KEY", "")

	release := make(chan struct{})
	var once sync.Once
	unlock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unlock)
	restore := secrets.SwapKeyringForTest(
		func(service, user string) (string, error) {
			<-release
			return "sgdb-key", nil
		},
		func(service, user, password string) error {
			<-release
			return nil
		},
		func(service, user string) error {
			<-release
			return keyring.ErrNotFound
		},
	)
	t.Cleanup(restore)

	log := discardLogger()
	d, err := newDaemon(log, true)
	if err != nil {
		t.Fatal(err)
	}
	srv := api.NewServer(log)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	d.register(srv, ctx)
	socket := filepath.Join(runtime, "hikari.sock")
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx, socket) }()
	t.Cleanup(func() { cancel(); <-done })

	var client *api.Client
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client, err = api.Dial(socket); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("the socket never came up while the keyring was locked")
	}
	var status struct {
		Version string `json:"version"`
	}
	if err := client.Call("daemon.status", map[string]any{}, &status); err != nil {
		t.Fatalf("daemon.status blocked on the locked keyring: %v", err)
	}

	// A call that needs the key returns a clear error, not a hang.
	err = client.Call("settings.secretStatus", map[string]any{}, nil)
	if err == nil {
		t.Fatal("secretStatus should fail while the keyring is locked")
	}
	var rpcErr *api.Error
	if !errors.As(err, &rpcErr) || !strings.Contains(rpcErr.Message, "keyring") {
		t.Fatalf("want a clear keyring error, got %v", err)
	}

	// Unlocking lets the parked read finish and hands the key to the searcher.
	unlock()
	select {
	case <-d.secretsLoaded:
	case <-time.After(3 * time.Second):
		t.Fatal("the keyring load never finished after unlock")
	}
	if d.artwork.APIKey != "sgdb-key" {
		t.Fatalf("the searcher did not get the key after unlock: %q", d.artwork.APIKey)
	}
}
