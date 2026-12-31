package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"hikari/internal/api"
	"hikari/internal/ask"
)

func TestCLIAskVerbsOverSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "hikari.sock")
	srv := api.NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)))
	planID := "ABCDEF234567"
	applied := false
	undone := false

	srv.Register("ask.context.get", func(c context.Context, p json.RawMessage) (any, error) {
		return ask.AskContext{Where: "Library", Data: ask.AskData{Page: "library", Draws: true}}, nil
	})
	srv.Register("ask.instructions", func(c context.Context, p json.RawMessage) (any, error) {
		return map[string]any{"instructions": "live hikari instructions"}, nil
	})
	srv.Register("ask.tool", func(c context.Context, p json.RawMessage) (any, error) {
		return ask.ToolAnswer{
			Text: "Plan " + planID + ": Enable FPS",
			Plan: &ask.PlanView{
				ID: planID, Title: "Enable FPS", Yes: "Apply",
				Rows: []ask.PlanRow{{Label: "FPS counter", From: "off", To: "on"}}, Total: 1,
			},
		}, nil
	})
	srv.Register("ask.show", func(c context.Context, p json.RawMessage) (any, error) {
		return &ask.Plan{ID: planID, Tool: "hikari_game_settings", State: ask.StatePlanned, Says: "Enable FPS", Yes: "Apply"}, nil
	})
	srv.Register("ask.apply", func(c context.Context, p json.RawMessage) (any, error) {
		applied = true
		return ask.ApplyResult{OK: true, Said: "Updated settings", Undo: planID}, nil
	})
	srv.Register("ask.undo", func(c context.Context, p json.RawMessage) (any, error) {
		undone = true
		return ask.ApplyResult{OK: true, Said: "Restored settings"}, nil
	})
	srv.Register("ask.drop", func(c context.Context, p json.RawMessage) (any, error) {
		return map[string]any{"dropped": true}, nil
	})

	ln, err := srv.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = srv.Serve(ctx, ln) }()
	defer ln.Close()

	// 1. context
	var out, errs bytes.Buffer
	if code := runAsk([]string{"--socket", sock, "context"}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("context failed (%d): %s", code, errs.String())
	}
	if !strings.Contains(out.String(), `"where":"Library"`) {
		t.Fatalf("unexpected context output: %s", out.String())
	}

	// 2. mcp initialize + tools/list + tools/call
	out.Reset()
	errs.Reset()
	mcpIn := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"hikari_game_settings","arguments":{"game":"demo/1","changes":{"show_fps":true}}}}`,
	}, "\n") + "\n"
	if code := runAsk([]string{"--socket", sock, "mcp"}, strings.NewReader(mcpIn), &out, &errs); code != 0 {
		t.Fatalf("mcp failed (%d): %s", code, errs.String())
	}
	if !strings.Contains(out.String(), "live hikari instructions") || !strings.Contains(out.String(), planID) {
		t.Fatalf("unexpected mcp output:\n%s", out.String())
	}

	// 3. call --json
	out.Reset()
	errs.Reset()
	if code := runAsk([]string{"--socket", sock, "call", "hikari_game_settings", `{"game":"demo/1"}`, "--json"}, strings.NewReader(""), &out, &errs); code != 0 {
		t.Fatalf("call failed (%d): %s", code, errs.String())
	}
	if !strings.Contains(out.String(), `"structuredContent"`) {
		t.Fatalf("expected structuredContent from call --json, got %s", out.String())
	}

	// 4. show, apply, undo, drop
	for _, tc := range []struct {
		verb string
		want string
	}{
		{"show", planID},
		{"apply", `"ok":true`},
		{"undo", `"ok":true`},
		{"drop", ""},
	} {
		out.Reset()
		errs.Reset()
		if code := runAsk([]string{"--socket", sock, tc.verb, planID}, strings.NewReader(""), &out, &errs); code != 0 {
			t.Fatalf("%s failed (%d): %s", tc.verb, code, errs.String())
		}
		if tc.want != "" && !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%s output missing %q: %s", tc.verb, tc.want, out.String())
		}
	}
	if !applied || !undone {
		t.Fatalf("expected apply=%v undo=%v both true", applied, undone)
	}
}
