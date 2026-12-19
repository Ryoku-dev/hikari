package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hikari/internal/api"
)

// startTestServer runs a real api.Server on a temp socket, the way
// cmd/hikarid tests do. No network, no real user directories.
func startTestServer(t *testing.T) (string, *api.Server) {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "hikari.sock")
	srv := api.NewServer(slog.New(slog.DiscardHandler))
	srv.Register("test.echo", func(c context.Context, params json.RawMessage) (any, error) {
		return params, nil
	})
	srv.Register("test.fail", func(c context.Context, params json.RawMessage) (any, error) {
		return nil, api.Errorf(-32000, "no such game")
	})
	ln, err := srv.Listen(socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go srv.Serve(ctx, ln)
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("test server did not claim its socket")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return socket, srv
}

func TestCallRoundTrip(t *testing.T) {
	socket, _ := startTestServer(t)
	l := &link{socket: socket, emit: func(string, any) {}}
	out, err := l.call("test.echo", json.RawMessage(`{"x":1}`), 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"x":1}` {
		t.Fatalf("got %s", out)
	}
}

func TestCallEmptyParamsAndNullResult(t *testing.T) {
	socket, srv := startTestServer(t)
	srv.Register("test.null", func(c context.Context, params json.RawMessage) (any, error) {
		var p map[string]any
		if err := json.Unmarshal(params, &p); err != nil || len(p) != 0 {
			t.Errorf("empty params should arrive as {}, got %s", params)
		}
		return nil, nil
	})
	l := &link{socket: socket, emit: func(string, any) {}}
	out, err := l.call("test.null", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != "null" {
		t.Fatalf("got %s", out)
	}
}

func TestCallRPCError(t *testing.T) {
	socket, _ := startTestServer(t)
	l := &link{socket: socket, emit: func(string, any) {}}
	_, err := l.call("test.fail", nil, 0)
	if err == nil {
		t.Fatal("expected an error")
	}
	var rpcErr *api.Error
	if !errors.As(err, &rpcErr) || rpcErr.Message != "no such game" {
		t.Fatalf("got %v", err)
	}
}

// A browser login waits for the person, so the bridge must be able to raise
// one call's reply deadline above the 30 s default without touching others.
func TestCallHonorsPerCallTimeout(t *testing.T) {
	socket, srv := startTestServer(t)
	srv.Register("test.slow", func(c context.Context, params json.RawMessage) (any, error) {
		time.Sleep(150 * time.Millisecond)
		return map[string]any{"ok": true}, nil
	})
	l := &link{socket: socket, emit: func(string, any) {}}
	if _, err := l.call("test.slow", nil, 30*time.Millisecond); err == nil {
		t.Fatal("a 30ms deadline should expire before the 150ms reply")
	}
	out, err := l.call("test.slow", nil, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"ok":true}` {
		t.Fatalf("got %s", out)
	}
}

func TestPumpForwardsEvents(t *testing.T) {
	socket, srv := startTestServer(t)
	events := make(chan [2]string, 16)
	l := &link{socket: socket, emit: func(name string, value any) {
		data, _ := json.Marshal(value)
		events <- [2]string{name, string(data)}
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go l.pump(ctx)

	waitFor := func(name string) [2]string {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ev := <-events:
				if ev[0] == name {
					return ev
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s", name)
			}
		}
	}
	state := waitFor("daemon.state")
	if state[1] != `{"state":"live"}` {
		t.Fatalf("got %s", state[1])
	}
	srv.Publish("library.changed", map[string]any{"store": "epic"})
	ev := waitFor("library.changed")
	if ev[1] != `{"store":"epic"}` {
		t.Fatalf("got %s", ev[1])
	}
}

func TestSocketPath(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got := socketPath(); got != "/run/user/1000/hikari.sock" {
		t.Fatalf("got %s", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", "")
	if got := socketPath(); got != filepath.Join(os.TempDir(), "hikari.sock") {
		t.Fatalf("got %s", got)
	}
}
