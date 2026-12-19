package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

// auth.login.auto waits for a person in a browser, so its caller must be
// able to raise the reply deadline above the 30 s default.
func TestCallTimeoutHonorsDeadline(t *testing.T) {
	s, path := startServer(t)
	s.Register("test.slow", func(c context.Context, params json.RawMessage) (any, error) {
		time.Sleep(150 * time.Millisecond)
		return map[string]any{"ok": true}, nil
	})
	var out map[string]any
	c := dial(t, path)
	err := c.CallTimeout("test.slow", nil, &out, 30*time.Millisecond)
	var netErr net.Error
	if err == nil || !errors.As(err, &netErr) || !netErr.Timeout() {
		t.Fatalf("short deadline: got %v, want a net timeout", err)
	}
	c2 := dial(t, path)
	if err := c2.CallTimeout("test.slow", nil, &out, 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true {
		t.Fatalf("got %v", out)
	}
}
