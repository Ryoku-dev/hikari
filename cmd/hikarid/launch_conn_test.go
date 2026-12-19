package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The window dials the unix socket per call, so the connection that asked for
// a launch closes right after the reply. The launch used to inherit the
// request context, and a transport that cancels it on close killed the
// running game a moment later. Only game.stop ends a session.
func TestClosingTheWindowDoesNotKillTheGame(t *testing.T) {
	d, _, _ := startDaemonServer(t)
	socket := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "hikari.sock")

	conn, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatalf("dial %s: %v", socket, err)
	}
	req, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "game.launch",
		"params": map[string]any{"store": "epic", "id": "nativegame"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(req, '\n')); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error != nil {
		t.Fatalf("launch: %s", resp.Error.Message)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !d.games.IsRunning("epic/nativegame") {
		time.Sleep(10 * time.Millisecond)
	}
	if !d.games.IsRunning("epic/nativegame") {
		t.Fatal("the game never started")
	}

	// The window goes away. A canceled launch context kills the process group
	// within milliseconds, so a short watch is enough to catch the regression.
	_ = conn.Close()
	for i := 0; i < 50; i++ {
		if !d.games.IsRunning("epic/nativegame") {
			t.Fatal("closing the window killed the running game")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := d.games.Stop("epic/nativegame"); err != nil {
		t.Logf("stop: %v", err)
	}
}
