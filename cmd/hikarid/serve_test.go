package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"hikari/internal/api"
)

// Regression: a losing second start must fail at the socket bind and leave
// the running daemon alone. It used to publish its own websocket endpoint
// before checking the socket, stranding every window of the running daemon;
// the endpoint is gone, but the claim order still protects the socket.
func TestSecondStartFailsWhileTheSocketIsOwned(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(t.TempDir(), "heroic-absent"))
	socket := filepath.Join(runtime, "hikari.sock")
	log := discardLogger()

	d1, err := newDaemon(log, true)
	if err != nil {
		t.Fatal(err)
	}
	srv1 := api.NewServer(log)
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	d1.register(srv1, ctx1)
	done1 := make(chan error, 1)
	go func() { done1 <- serve(ctx1, log, d1, srv1, socket) }()

	var client *api.Client
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if client, err = api.Dial(socket); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client == nil {
		t.Fatal("the first daemon never came up")
	}

	d2, err := newDaemon(log, true)
	if err != nil {
		t.Fatal(err)
	}
	srv2 := api.NewServer(log)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	if err := serve(ctx2, log, d2, srv2, socket); err == nil {
		t.Fatal("a second daemon must not start while the socket is owned")
	}

	// The running daemon still answers after the losing start.
	var status struct {
		Version string `json:"version"`
	}
	if err := client.Call("daemon.status", map[string]any{}, &status); err != nil {
		t.Fatalf("the losing start disturbed the running daemon: %v", err)
	}

	cancel1()
	if err := <-done1; err != nil {
		t.Fatalf("first daemon stopped with %v", err)
	}
}
