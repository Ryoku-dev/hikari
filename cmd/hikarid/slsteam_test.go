package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hikari/internal/slsteam"
)

// newSlsteamStub serves a tiny release from httptest and fakes setup.sh so
// bootstrap runs offline.
func newSlsteamStub(t *testing.T) (string, func(context.Context, string, string, func(string)) error) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := map[string][]byte{
		"slsteam-moon-345/setup.sh":        []byte("#!/bin/sh\necho stub\n"),
		"slsteam-moon-345/bin/SLSsteam.so": []byte("\x7fELF\x02stub"),
		"slsteam-moon-345/res/config.yaml": []byte("DisableFamilyShareLock: yes\n"),
	}
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	payload := buf.Bytes()
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"components": map[string]any{
					"slsteam-moon": map[string]any{
						"tag": "v3.45", "url": srv.URL + "/sls.zip", "sha256": sha, "size": len(payload),
					},
				},
			})
		case "/sls.zip":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	runner := func(ctx context.Context, setup, dir string, onLine func(string)) error {
		onLine("stub setup install")
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dataDir := filepath.Join(home, ".local", "share", "SLSsteam")
		if err := os.MkdirAll(filepath.Join(dataDir, "path"), 0o755); err != nil {
			return err
		}
		for name, content := range map[string][]byte{
			"SLSsteam.so": []byte("\x7fELF\x02stub"),
			"version":     []byte("3.45\n"),
			"path/steam":  []byte("#!/bin/sh\nexit 0\n"),
			"config.yaml": []byte("DisableFamilyShareLock: yes\n"),
		} {
			if err := os.WriteFile(filepath.Join(dataDir, name), content, 0o755); err != nil {
				return err
			}
		}
		return nil
	}
	return srv.URL + "/manifest.json", runner
}

// TestSlsteamAutoBootstrap exercises the auto-install over RPC.
func TestSlsteamAutoBootstrap(t *testing.T) {
	keyringMock(t)
	d, client, _ := startDaemonServer(t)
	home, _ := os.UserHomeDir()
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	_ = os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755)
	_ = os.MkdirAll(filepath.Join(steamRoot, "steamrt64"), 0o755)
	_ = os.WriteFile(filepath.Join(steamRoot, "steamrt64", "steamclient.so"), []byte("\x7fELF\x02rest"), 0o644)
	d.slsteamManifestURL, d.slsteamSetupRunner = newSlsteamStub(t)

	var before slsteam.Status
	if err := client.Call("slsteam.status", nil, &before); err != nil {
		t.Fatal(err)
	}
	if before.Installed {
		t.Fatal("expected no slsteam-moon before bootstrap")
	}

	var res map[string]any
	if err := client.Call("slsteam.install", nil, &res); err != nil {
		t.Fatal(err)
	}

	var after slsteam.Status
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		// the setup writes its files one by one, the wrapper may come last
		if err := client.Call("slsteam.status", nil, &after); err == nil && after.Installed && after.Version != "" && after.Wrapper != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !after.Installed || after.Version != "3.45" || after.Wrapper == "" {
		t.Fatalf("slsteam-moon was not installed: %+v", after)
	}
}
