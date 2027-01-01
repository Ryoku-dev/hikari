package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hikari/internal/api"
	"hikari/internal/hubcap"
	"hikari/internal/library"
	"hikari/internal/secrets"
	"hikari/internal/slsteam"
)

// Full hubcapDB flow over RPC: key, search, contents, install, library,
// uninstall. offline.
func TestHubcapEndToEnd(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("1091500.lua")
	_, _ = w.Write([]byte(`addappid(1091500, 1, "aabbcc")
setManifestid(1091501, "8257246828900712620", 100)
`))
	w, _ = zw.Create("1091501_8257246828900712620.manifest")
	_, _ = w.Write([]byte("manifest-data"))
	_ = zw.Close()
	payload := zipBuf.Bytes()

	slsDir := filepath.Join(t.TempDir(), "SLSsteam")
	t.Setenv("SLSSTEAM_CONFIG_HOME", slsDir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer smm_testkey" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.URL.Path == "/api/v1/library":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success", "total_count": 1, "limit": 30,
				"games": []map[string]any{
					{"game_id": "1091500", "game_name": "Cyberpunk 2077", "header_image": "https://cdn.test/1091500.jpg", "manifest_available": true, "app_type": "game"},
				},
			})
		case r.URL.Path == "/api/v1/manifest/1091500/contents":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"app_id": "1091500", "zip_exists": true, "manifest_count": 1, "file_size": len(payload),
				"manifests": []map[string]string{
					{"depot_id": "1091501", "manifest_id": "8257246828900712620", "filename": "1091501_8257246828900712620.manifest"},
				},
			})
		case r.URL.Path == "/api/v1/manifest/1091500":
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	keyringMock(t)
	// library.list fetches covers in the background; with no cache folder to
	// make, a late fetch cannot write while the test clears its home.
	t.Setenv("XDG_CACHE_HOME", os.DevNull)
	d, client, _ := startDaemonServer(t)
	d.hubcapBaseURL = srv.URL
	home, _ := os.UserHomeDir()
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamrt64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(steamRoot, "steamrt64", "steamclient.so"), []byte("\x7fELF\x02rest"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedHubcapAppInfo(t, steamRoot, slsDir, "1091500")
	d.slsteamManifestURL, d.slsteamSetupRunner = newSlsteamStub(t)
	d.hubcapPollInterval = 5 * time.Millisecond
	commandSeen := make(chan string, 1)
	var steamMu sync.Mutex
	steamRunning, steamInjected := true, true
	steamRestarted := false
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			steamMu.Lock()
			defer steamMu.Unlock()
			return steamRunning, steamInjected
		},
		Stop: func(context.Context) error {
			steamMu.Lock()
			steamRunning, steamInjected = false, false
			steamRestarted = true
			steamMu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			steamMu.Lock()
			steamRunning, steamInjected = true, true
			steamMu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			path, err := slsteam.ContractPath()
			if err != nil {
				return err
			}
			cmd, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			select {
			case commandSeen <- string(cmd):
			default:
			}
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	var status map[string]any
	if err := client.Call("hubcap.status", nil, &status); err != nil {
		t.Fatal(err)
	}
	if status["configured"] != false {
		t.Fatalf("expected no key initially, got %+v", status)
	}

	var secretRes map[string]any
	if err := client.Call("settings.setSecret", map[string]any{"name": secrets.HubcapDB, "value": "smm_testkey"}, &secretRes); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("hubcap.status", nil, &status); err != nil {
		t.Fatal(err)
	}
	if status["configured"] != true {
		t.Fatalf("expected configured key, got %+v", status)
	}

	var search struct {
		Games []struct {
			GameID string `json:"game_id"`
			Name   string `json:"game_name"`
		} `json:"games"`
		Total int `json:"total"`
	}
	if err := client.Call("hubcap.search", map[string]any{"query": "Cyberpunk"}, &search); err != nil {
		t.Fatal(err)
	}
	if search.Total != 1 || len(search.Games) != 1 || search.Games[0].GameID != "1091500" {
		t.Fatalf("unexpected search: %+v", search)
	}

	var contents map[string]any
	if err := client.Call("hubcap.contents", map[string]any{"app_id": "1091500"}, &contents); err != nil {
		t.Fatal(err)
	}
	if contents["zip_exists"] != true {
		t.Fatalf("unexpected contents: %+v", contents)
	}

	progress := make(chan map[string]any, 16)
	changed := make(chan string, 8)
	client.OnEvent = func(method string, params json.RawMessage) {
		switch method {
		case "hubcap.progress":
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			progress <- ev
		case "library.changed":
			var ev struct {
				Store string `json:"store"`
			}
			_ = json.Unmarshal(params, &ev)
			changed <- ev.Store
		}
	}
	if err := client.Subscribe("hubcap.progress", "library.changed"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077",
		"header_image": "https://cdn.test/1091500.jpg", "manifest_size": len(payload),
	}, &install); err != nil {
		t.Fatal(err)
	}
	done := false
	libraryChanged := false
	timeout := time.After(5 * time.Second)
	for timeout != nil && !(done && libraryChanged) {
		// pump the queue into OnEvent
		_, _ = client.AwaitEvent("hubcap.progress", 100*time.Millisecond)
		select {
		case ev := <-progress:
			switch ev["state"] {
			case "done":
				done = true
			case "error":
				t.Fatalf("install failed: %+v", ev)
			}
		case store := <-changed:
			if store == library.StoreHubcap {
				libraryChanged = true
			}
		case <-timeout:
			timeout = nil
		default: // only AwaitEvent reads the socket, so go back to it
		}
	}
	if !done || !libraryChanged {
		t.Fatalf("never saw done=%v changed=%v", done, libraryChanged)
	}

	select {
	case cmd := <-commandSeen:
		if cmd != "install|1091500|0\n" {
			t.Fatalf("API contract command = %q, want install|1091500|0", cmd)
		}
	default:
		t.Fatal("slsteam API contract command was never written")
	}
	steamMu.Lock()
	restarted := steamRestarted
	steamMu.Unlock()
	if !restarted {
		t.Fatal("running injected Steam was not restarted to load the published manifest")
	}
	contractPath, err := slsteam.ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(contractPath); err != nil {
		t.Fatal(err)
	} else if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("contract not cleared after install: %q", b)
	}
	cfg, err := os.ReadFile(filepath.Join(slsDir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "\nAPI: yes\n") {
		t.Fatalf("slsteam config did not enable API:\n%s", cfg)
	}

	luaPath := filepath.Join(steamRoot, "config", "stplug-in", "1091500.lua")
	if _, err := os.Stat(luaPath); err != nil {
		t.Fatalf("manifest lua not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(slsDir, "manifests", "1091501_8257246828900712620.manifest")); err != nil {
		t.Fatalf("depot manifest not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(steamRoot, "steamapps", "common", "Cyberpunk 2077")); err != nil {
		t.Fatalf("Steam content directory missing: %v", err)
	}

	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 || list.Games[0].ID != "1091500" || list.Games[0].Runner != library.RunnerSteam {
		t.Fatalf("hubcap game missing from library: %+v", list.Games)
	}

	var uninstall map[string]any
	if err := client.Call("hubcap.uninstall", map[string]any{"app_id": "1091500"}, &uninstall); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(luaPath); !os.IsNotExist(err) {
		t.Fatal("lua still present after uninstall")
	}
}

func newHubcapInstallServer(t *testing.T) *httptest.Server {
	t.Helper()
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("1091500.lua")
	_, _ = w.Write([]byte(`addappid(1091500, 1, "aabbcc")
setManifestid(1091501, "8257246828900712620", 100)
`))
	w, _ = zw.Create("1091501_8257246828900712620.manifest")
	_, _ = w.Write([]byte("manifest-data"))
	_ = zw.Close()
	payload := zipBuf.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer smm_testkey" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/manifest/1091500/contents":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"app_id": "1091500", "zip_exists": true, "manifest_count": 1, "file_size": len(payload),
				"manifests": []map[string]string{
					{"depot_id": "1091501", "manifest_id": "8257246828900712620", "filename": "1091501_8257246828900712620.manifest"},
				},
			})
		case "/api/v1/manifest/1091500":
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeHubcapAppInfoCache(t *testing.T, slsDir, appID string) {
	t.Helper()
	cacheDir := filepath.Join(slsDir, "cache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	wire := []byte(`"appinfo"
{
	"appid"		"` + appID + `"
	"common"
	{
		"name"		"Cyberpunk 2077"
		"type"		"Game"
		"releasestate"		"released"
	}
	"depots"
	{
		"1091501"
		{
			"manifests"
			{
				"public"
				{
					"gid"		"8257246828900712620"
					"size"		"100"
				}
			}
		}
	}
}
`)
	digest := sha1.Sum(wire)
	meta := fmt.Sprintf("appid: %s\nchange_number: 42000000\nwire_size: %d\nsha_b64: %s\nnormalized: true\nsynthetic: false\n",
		appID, len(wire), base64.StdEncoding.EncodeToString(digest[:]))
	if err := os.WriteFile(filepath.Join(cacheDir, "picsbuffer_"+appID+".bin"), wire, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "picsbuffer_"+appID+".yaml"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedHubcapAppInfo(t *testing.T, steamRoot, slsDir, appID string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(steamRoot, "appcache", "appinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeHubcapAppInfoCache(t, slsDir, appID)
}

func newHubcapInstallEnv(t *testing.T) (*daemon, *api.Client, string, string) {
	t.Helper()
	keyringMock(t)
	slsDir := filepath.Join(t.TempDir(), "SLSsteam")
	t.Setenv("SLSSTEAM_CONFIG_HOME", slsDir)
	d, client, _ := startDaemonServer(t)
	home, _ := os.UserHomeDir()
	steamRoot := filepath.Join(home, ".local", "share", "Steam")
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamapps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(steamRoot, "steamrt64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(steamRoot, "steamrt64", "steamclient.so"), []byte("\x7fELF\x02rest"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedHubcapAppInfo(t, steamRoot, slsDir, "1091500")
	d.slsteamManifestURL, d.slsteamSetupRunner = newSlsteamStub(t)
	d.hubcapPollInterval = 2 * time.Millisecond
	d.hubcapSteamTimeout = 2 * time.Second
	d.hubcapCommandRetry = 2 * time.Millisecond
	d.hubcapContentTimeout = 2 * time.Second
	var secretRes map[string]any
	if err := client.Call("settings.setSecret", map[string]any{"name": secrets.HubcapDB, "value": "smm_testkey"}, &secretRes); err != nil {
		t.Fatal(err)
	}
	return d, client, steamRoot, slsDir
}

func writeHubcapAppManifest(steamRoot, appID string) error {
	installDir := filepath.Join(steamRoot, "steamapps", "common", "Cyberpunk 2077")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(installDir, "game.bin"), []byte("content"), 0o644); err != nil {
		return err
	}
	manifest := `"AppState"
{
	"appid"		"` + appID + `"
	"name"		"Cyberpunk 2077"
	"StateFlags"		"4"
	"installdir"		"Cyberpunk 2077"
	"BytesToDownload"		"100"
	"BytesDownloaded"		"100"
	"BytesToStage"		"100"
	"BytesStaged"		"100"
	"SizeOnDisk"		"100"
	"InstalledDepots"
	{
		"1091501"
		{
			"manifest"		"8257246828900712620"
			"size"		"100"
		}
	}
}
`
	return os.WriteFile(filepath.Join(steamRoot, "steamapps", "appmanifest_"+appID+".acf"), []byte(manifest), 0o644)
}

func waitHubcapProgress(t *testing.T, client *api.Client, ch <-chan map[string]any, want string) map[string]any {
	t.Helper()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		_, _ = client.AwaitEvent("hubcap.progress", 25*time.Millisecond)
		for draining := true; draining; {
			select {
			case ev := <-ch:
				state, _ := ev["state"].(string)
				if state == want {
					return ev
				}
				if want != "error" && (state == "error" || state == "done" || state == "canceled") {
					t.Fatalf("hubcap progress %s while waiting for %s: %+v", state, want, ev)
				}
				if want == "error" && state == "done" {
					t.Fatalf("install succeeded while waiting for error: %+v", ev)
				}
			default:
				draining = false
			}
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for hubcap.progress state %q", want)
		default:
		}
	}
}

// already-running un-injected Steam must be restarted through the wrapper
// first, or the API watcher never notices the install.
func TestHubcapInstallRestartsUninjectedSteam(t *testing.T) {
	d, client, steamRoot, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL

	var mu sync.Mutex
	running, injected := true, false
	stopped := make(chan struct{}, 1)
	started := make(chan struct{}, 1)
	commandSeen := make(chan string, 1)
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			select {
			case stopped <- struct{}{}:
			default:
			}
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			select {
			case started <- struct{}{}:
			default:
			}
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			path, err := slsteam.ContractPath()
			if err != nil {
				return err
			}
			cmd, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			select {
			case commandSeen <- string(cmd):
			default:
			}
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.progress" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		progress <- ev
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077", "manifest_size": 100,
	}, &install); err != nil {
		t.Fatal(err)
	}
	waitHubcapProgress(t, client, progress, "done")

	select {
	case <-stopped:
	default:
		t.Fatal("un-injected Steam was not stopped before restart")
	}
	select {
	case <-started:
	default:
		t.Fatal("Steam was not started through slsteam-moon")
	}
	select {
	case cmd := <-commandSeen:
		if cmd != "install|1091500|0\n" {
			t.Fatalf("API contract command = %q, want install|1091500|0", cmd)
		}
	default:
		t.Fatal("install command was never written after restart")
	}

	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 || list.Games[0].ID != "1091500" {
		t.Fatalf("hubcap game missing after restart install: %+v", list.Games)
	}
}

// stalled download: times out, clears the contract (no replay), and leaves the
// game out of the registry.
func TestHubcapInstallTimeoutClearsContractAndSkipsRegistry(t *testing.T) {
	d, client, _, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL
	d.hubcapContentTimeout = 80 * time.Millisecond
	var mu sync.Mutex
	running, injected := true, true
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(string) error { return nil },
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.progress" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		progress <- ev
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077",
	}, &install); err != nil {
		t.Fatal(err)
	}
	ev := waitHubcapProgress(t, client, progress, "error")
	msg, _ := ev["message"].(string)
	if !strings.Contains(msg, "timed out") {
		t.Fatalf("timeout error message = %q", msg)
	}
	contractPath, err := slsteam.ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(contractPath); err != nil {
		t.Fatal(err)
	} else if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("contract not cleared after timeout: %q", b)
	}
	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 0 {
		t.Fatalf("timed-out install was registered: %+v", list.Games)
	}
}

// hubcap.sync reinstalls games with changed depots, updates pins, and emits
// library.changed so the page reloads.
func TestHubcapSyncReinstallsChangedManifest(t *testing.T) {
	d, client, steamRoot, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL
	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID: "1091500", Name: "Cyberpunk 2077",
		HeaderImage: "https://cdn.test/1091500.jpg",
		Pins:        map[string]string{"1091501": "old-gid"},
	}); err != nil {
		t.Fatal(err)
	}
	commandRan := make(chan struct{}, 1)
	var mu sync.Mutex
	running, injected := true, true
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			select {
			case commandRan <- struct{}{}:
			default:
			}
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	type changedEvent struct {
		Store   string   `json:"store"`
		Updated []string `json:"updated"`
	}
	syncedCh := make(chan map[string]any, 4)
	changedCh := make(chan changedEvent, 8)
	client.OnEvent = func(method string, params json.RawMessage) {
		switch method {
		case "hubcap.synced":
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			syncedCh <- ev
		case "library.changed":
			var ev changedEvent
			_ = json.Unmarshal(params, &ev)
			changedCh <- ev
		}
	}
	if err := client.Subscribe("hubcap.synced", "library.changed", "hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var syncRes map[string]any
	if err := client.Call("hubcap.sync", nil, &syncRes); err != nil {
		t.Fatal(err)
	}

	gotSynced := false
	gotChanged := false
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for !gotSynced || !gotChanged {
		if !gotSynced {
			_, _ = client.AwaitEvent("hubcap.synced", 25*time.Millisecond)
		} else {
			_, _ = client.AwaitEvent("library.changed", 25*time.Millisecond)
		}
		for draining := true; draining; {
			select {
			case ev := <-syncedCh:
				if ev["checked"] == float64(1) && ev["updated"] == float64(1) {
					gotSynced = true
				}
			case ev := <-changedCh:
				if ev.Store == library.StoreHubcap {
					for _, id := range ev.Updated {
						if id == "1091500" {
							gotChanged = true
						}
					}
				}
			default:
				draining = false
			}
		}
		select {
		case <-deadline.C:
			t.Fatalf("sync events not seen: synced=%v changed=%v", gotSynced, gotChanged)
		default:
		}
	}
	select {
	case <-commandRan:
	default:
		t.Fatal("sync did not issue a Steam install command")
	}
	g, ok := d.hubcapRegistry.Get("1091500")
	if !ok {
		t.Fatal("synced game missing from registry")
	}
	if g.Pins["1091501"] != "8257246828900712620" {
		t.Fatalf("registry pins not updated: %+v", g.Pins)
	}
	if g.ManifestSize == 0 {
		t.Fatalf("registry manifest size not updated: %+v", g)
	}
}

// cold v42 cache: the first command makes slsteam-moon fetch PICS, Hikari
// writes it into the shard, restarts Steam, then installs for real.
func TestHubcapInstallColdCacheProvisionsShardedAppInfo(t *testing.T) {
	d, client, steamRoot, slsDir := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL

	// nuke the seeded cache pair + shard so the app is truly new
	_ = os.Remove(filepath.Join(slsDir, "cache", "picsbuffer_1091500.bin"))
	_ = os.Remove(filepath.Join(slsDir, "cache", "picsbuffer_1091500.yaml"))
	_ = os.RemoveAll(filepath.Join(steamRoot, "appcache", "appinfo"))

	var mu sync.Mutex
	running, injected := true, true
	var commands []string
	stops := 0
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			stops++
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			path, err := slsteam.ContractPath()
			if err != nil {
				return err
			}
			cmd, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			mu.Lock()
			commands = append(commands, string(cmd))
			n := len(commands)
			mu.Unlock()
			if n == 1 {
				// fake the provisioning pass: slsteam-moon drops the cache pair
				// after the first command.
				writeHubcapAppInfoCache(t, slsDir, appID)
				return nil
			}
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	progress := make(chan map[string]any, 32)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.progress" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		progress <- ev
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077", "manifest_size": 100,
	}, &install); err != nil {
		t.Fatal(err)
	}
	waitHubcapProgress(t, client, progress, "done")

	mu.Lock()
	gotCommands := append([]string(nil), commands...)
	gotStops := stops
	mu.Unlock()
	if len(gotCommands) != 2 || gotCommands[0] != "install|1091500|0\n" || gotCommands[1] != "install|1091500|0\n" {
		t.Fatalf("commands = %q, want two install commands", gotCommands)
	}
	if gotStops < 2 {
		t.Fatalf("Steam was restarted %d times, want at least 2 (provision pass + content pass)", gotStops)
	}
	has, err := slsteam.HasShardedAppInfo("1091500")
	if err != nil || !has {
		t.Fatalf("HasShardedAppInfo = %v, %v", has, err)
	}
	// 1091500's bucket comes from slsteam.AppInfoShardIndex
	shardPath := filepath.Join(steamRoot, "appcache", "appinfo",
		fmt.Sprintf("appinfo_%02x.vdf", slsteam.AppInfoShardIndex(1091500)))
	if _, err := os.Stat(shardPath); err != nil {
		t.Fatalf("appinfo shard for 1091500 was not written: %v", err)
	}
	contractPath, err := slsteam.ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(contractPath); err != nil {
		t.Fatal(err)
	} else if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("contract not cleared after install: %q", b)
	}
	if _, err := os.Stat(filepath.Join(steamRoot, "steamapps", "common", "Cyberpunk 2077", "game.bin")); err != nil {
		t.Fatalf("installed content missing: %v", err)
	}
	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 || list.Games[0].ID != "1091500" {
		t.Fatalf("hubcap game missing after cold-cache install: %+v", list.Games)
	}
}

// no cache pair ever: the bounded provision wait fails, clears the contract,
// skips the library.
func TestHubcapInstallProvisionTimeoutClearsContractAndSkipsRegistry(t *testing.T) {
	d, client, steamRoot, slsDir := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL
	d.hubcapProvisionWait = 60 * time.Millisecond

	_ = os.Remove(filepath.Join(slsDir, "cache", "picsbuffer_1091500.bin"))
	_ = os.Remove(filepath.Join(slsDir, "cache", "picsbuffer_1091500.yaml"))
	_ = os.RemoveAll(filepath.Join(steamRoot, "appcache", "appinfo"))

	var mu sync.Mutex
	running, injected := true, true
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(string) error { return nil },
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.progress" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		progress <- ev
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077",
	}, &install); err != nil {
		t.Fatal(err)
	}
	ev := waitHubcapProgress(t, client, progress, "error")
	msg, _ := ev["message"].(string)
	if !strings.Contains(msg, "timed out") || !strings.Contains(msg, "appinfo") {
		t.Fatalf("provision timeout error message = %q", msg)
	}
	contractPath, err := slsteam.ContractPath()
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(contractPath); err != nil {
		t.Fatal(err)
	} else if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("contract not cleared after provision timeout: %q", b)
	}
	has, err := slsteam.HasShardedAppInfo("1091500")
	if err != nil || has {
		t.Fatalf("provision timeout still wrote shard: %v, %v", has, err)
	}
	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 0 {
		t.Fatalf("provision-timed-out install was registered: %+v", list.Games)
	}
}

// appmanifest with no depots/bytes must fail on the stall guard instead of
// sitting on the 6 hour timeout; contract cleared, registry untouched.
func TestHubcapInstallContentStallClearsContractAndSkipsRegistry(t *testing.T) {
	for _, tc := range []struct {
		name          string
		writeManifest bool
	}{
		{"missing manifest", false},
		{"empty manifest", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, client, steamRoot, _ := newHubcapInstallEnv(t)
			srv := newHubcapInstallServer(t)
			d.hubcapBaseURL = srv.URL
			d.hubcapContentTimeout = 5 * time.Second
			d.hubcapStallTimeout = 80 * time.Millisecond

			var mu sync.Mutex
			running, injected := true, true
			d.hubcapSteam = hubcapSteamHooks{
				ContractTarget: slsteam.HostContractTarget,
				State: func() (bool, bool) {
					mu.Lock()
					defer mu.Unlock()
					return running, injected
				},
				Stop: func(context.Context) error {
					mu.Lock()
					running, injected = false, false
					mu.Unlock()
					return nil
				},
				Start: func(context.Context) error {
					mu.Lock()
					running, injected = true, true
					mu.Unlock()
					return nil
				},
				AfterInstallCommand: func(appID string) error {
					if !tc.writeManifest {
						return nil
					}
					manifest := `"AppState"
{
	"appid"		"` + appID + `"
	"name"		"Cyberpunk 2077"
	"StateFlags"		"4"
	"installdir"		"Cyberpunk 2077"
}
`
					return os.WriteFile(filepath.Join(steamRoot, "steamapps", "appmanifest_"+appID+".acf"), []byte(manifest), 0o644)
				},
			}

			progress := make(chan map[string]any, 16)
			client.OnEvent = func(method string, params json.RawMessage) {
				if method != "hubcap.progress" {
					return
				}
				var ev map[string]any
				_ = json.Unmarshal(params, &ev)
				progress <- ev
			}
			if err := client.Subscribe("hubcap.progress"); err != nil {
				t.Fatal(err)
			}
			var install map[string]any
			if err := client.Call("hubcap.install", map[string]any{
				"app_id": "1091500", "name": "Cyberpunk 2077",
			}, &install); err != nil {
				t.Fatal(err)
			}
			ev := waitHubcapProgress(t, client, progress, "error")
			msg, _ := ev["message"].(string)
			if !strings.Contains(msg, "did not start installing") {
				t.Fatalf("stall error message = %q", msg)
			}
			contractPath, err := slsteam.ContractPath()
			if err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(contractPath); err != nil {
				t.Fatal(err)
			} else if strings.TrimSpace(string(b)) != "" {
				t.Fatalf("contract not cleared after stall: %q", b)
			}
			var list struct {
				Games []library.Game `json:"games"`
			}
			if err := client.Call("library.list", map[string]any{"store": library.StoreHubcap}, &list); err != nil {
				t.Fatal(err)
			}
			if len(list.Games) != 0 {
				t.Fatalf("stalled install was registered: %+v", list.Games)
			}
		})
	}
}

// legacy v41 appinfo.vdf keeps the single-pass path and never creates the
// shard dir.
func TestHubcapInstallLegacyAppInfoSinglePass(t *testing.T) {
	d, client, steamRoot, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL

	if err := os.RemoveAll(filepath.Join(steamRoot, "appcache", "appinfo")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(steamRoot, "appcache", "appinfo.vdf"), []byte("legacy-appinfo"), 0o644); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	running, injected := true, true
	var commands []string
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			path, err := slsteam.ContractPath()
			if err != nil {
				return err
			}
			cmd, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			mu.Lock()
			commands = append(commands, string(cmd))
			mu.Unlock()
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.progress" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		progress <- ev
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	var install map[string]any
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "Cyberpunk 2077", "manifest_size": 100,
	}, &install); err != nil {
		t.Fatal(err)
	}
	waitHubcapProgress(t, client, progress, "done")

	mu.Lock()
	gotCommands := append([]string(nil), commands...)
	mu.Unlock()
	if len(gotCommands) != 1 || gotCommands[0] != "install|1091500|0\n" {
		t.Fatalf("legacy install commands = %q, want one install command", gotCommands)
	}
	if _, err := os.Stat(filepath.Join(steamRoot, "appcache", "appinfo")); !os.IsNotExist(err) {
		t.Fatalf("legacy install created sharded appinfo directory: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(steamRoot, "appcache", "appinfo.vdf")); err != nil || string(b) != "legacy-appinfo" {
		t.Fatalf("legacy appinfo.vdf changed: %q, %v", b, err)
	}
}

func TestHubcapRPCRejectsInvalidAppID(t *testing.T) {
	_, client, _, _ := newHubcapInstallEnv(t)
	var out map[string]any
	for _, method := range []string{"hubcap.contents", "hubcap.install", "hubcap.uninstall"} {
		err := client.Call(method, map[string]any{"app_id": "../../etc/passwd"}, &out)
		if err == nil {
			t.Errorf("%s accepted traversal app_id", method)
		}
	}
}

func TestHubcapSyncSkipsActiveInstall(t *testing.T) {
	d, client, _, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL
	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID: "1091500", Name: "Cyberpunk 2077",
		Pins: map[string]string{"1091501": "old-gid"},
	}); err != nil {
		t.Fatal(err)
	}
	// pretend an install is already running for 1091500
	if !d.beginJob("hubcap/1091500") {
		t.Fatal("failed to hold hubcap/1091500 job slot")
	}
	defer d.endJob("hubcap/1091500")

	syncedCh := make(chan map[string]any, 4)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method != "hubcap.synced" {
			return
		}
		var ev map[string]any
		_ = json.Unmarshal(params, &ev)
		syncedCh <- ev
	}
	if err := client.Subscribe("hubcap.synced"); err != nil {
		t.Fatal(err)
	}
	var syncRes map[string]any
	if err := client.Call("hubcap.sync", nil, &syncRes); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		_, _ = client.AwaitEvent("hubcap.synced", 25*time.Millisecond)
		select {
		case ev := <-syncedCh:
			if ev["checked"] != float64(1) || ev["updated"] != float64(0) {
				t.Fatalf("sync should have skipped active app: %+v", ev)
			}
			// the pre-existing job lock must still be intact
			if d.beginJob("hubcap/1091500") {
				t.Fatal("sync released another caller's hubcap/1091500 job slot")
			}
			return
		case <-deadline.C:
			t.Fatal("timed out waiting for hubcap.synced")
		default:
		}
	}
}

func TestHubcapUninstallRejectsBusyJob(t *testing.T) {
	d, client, _, _ := newHubcapInstallEnv(t)
	if !d.beginJob("hubcap/1091500") {
		t.Fatal("failed to hold hubcap/1091500")
	}
	defer d.endJob("hubcap/1091500")

	err := client.Call("hubcap.uninstall", map[string]any{"app_id": "1091500"}, &map[string]any{})
	var rpcErr *api.Error
	if err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("expected busy error, got %v", err)
	}
	_ = rpcErr
}

func TestHubcapInstallDLCMergesPinsAndPreservesBaseMetadata(t *testing.T) {
	d, client, steamRoot, _ := newHubcapInstallEnv(t)
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("1091500.lua")
	_, _ = w.Write([]byte(`setManifestid(1091502, "999999", 100)`))
	w, _ = zw.Create("1091502_999999.manifest")
	_, _ = w.Write([]byte("dlc-manifest"))
	_ = zw.Close()
	payload := zipBuf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/manifest/1091500" {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	d.hubcapBaseURL = srv.URL

	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID:        "1091500",
		Name:         "Cyberpunk 2077",
		HeaderImage:  "https://cdn.test/base.jpg",
		ManifestSize: 55555,
		Pins:         map[string]string{"1091501": "8257246828900712620"},
	}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	running, injected := true, true
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method == "hubcap.progress" {
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			progress <- ev
		}
	}
	if err := client.Subscribe("hubcap.progress"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("hubcap.install", map[string]any{
		"app_id": "1091500", "name": "DLC Override Attempt", "content": "dlc",
		"header_image": "https://cdn.test/dlc.jpg", "manifest_size": 10,
	}, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	waitHubcapProgress(t, client, progress, "done")

	got, ok := d.hubcapRegistry.Get("1091500")
	if !ok {
		t.Fatal("entry missing from registry")
	}
	if got.Name != "Cyberpunk 2077" || got.HeaderImage != "https://cdn.test/base.jpg" || got.ManifestSize != 55555 {
		t.Fatalf("DLC install overwrote base metadata: %+v", got)
	}
	if got.Pins["1091501"] != "8257246828900712620" || got.Pins["1091502"] != "999999" {
		t.Fatalf("DLC install did not merge pins: %+v", got.Pins)
	}
}

func TestHubcapSyncRegistersCancelFuncAndEmitsErrorEvent(t *testing.T) {
	d, client, _, _ := newHubcapInstallEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/manifest/1091500/contents" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"app_id": "1091500", "zip_exists": true, "manifest_count": 1, "file_size": 123,
				"manifests": []map[string]string{
					{"depot_id": "1091501", "manifest_id": "new-gid", "filename": "1091501_new-gid.manifest"},
				},
			})
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()
	d.hubcapBaseURL = srv.URL

	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID: "1091500", Name: "Cyberpunk 2077",
		Pins: map[string]string{"1091501": "old-gid"},
	}); err != nil {
		t.Fatal(err)
	}

	progress := make(chan map[string]any, 16)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method == "hubcap.progress" {
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			progress <- ev
		}
	}
	if err := client.Subscribe("hubcap.progress", "hubcap.synced"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("hubcap.sync", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	ev := waitHubcapProgress(t, client, progress, "error")
	if ev["phase"] != "sync" || ev["app_id"] != "1091500" {
		t.Fatalf("unexpected sync error event: %+v", ev)
	}

	// Verify sync registers a non-nil cancel func on hubcap/<appID>.
	started := make(chan struct{})
	release := make(chan struct{})
	d.hubcapSteam = hubcapSteamHooks{
		State: func() (bool, bool) { return true, true },
		Stop: func(ctx context.Context) error {
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-release:
				return nil
			}
		},
		Start: func(context.Context) error { return nil },
	}
	srv2 := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv2.URL
	if err := client.Call("hubcap.sync", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("sync never reached Stop hook")
	}
	defer close(release)
	d.jobsMu.Lock()
	job := d.jobs["hubcap/1091500"]
	hasCancel := job != nil && job.cancel != nil
	d.jobsMu.Unlock()
	if !hasCancel {
		t.Fatal("hubcap.sync did not register a cancel func on hubcap/1091500")
	}
	if err := client.Call("game.install.cancel", map[string]any{"store": "hubcap", "id": "1091500"}, &map[string]any{}); err != nil {
		t.Fatalf("could not cancel synced app job: %v", err)
	}
	waitHubcapProgress(t, client, progress, "canceled")
}

func TestHubcapCancelRPCAndSyncedEventOnCancel(t *testing.T) {
	d, client, _, _ := newHubcapInstallEnv(t)
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
		default:
			close(started)
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	d.hubcapBaseURL = srv.URL

	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID: "1091500", Name: "Cyberpunk 2077",
		Pins: map[string]string{"1091501": "old-gid"},
	}); err != nil {
		t.Fatal(err)
	}

	syncedCh := make(chan map[string]any, 4)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method == "hubcap.synced" {
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			syncedCh <- ev
		}
	}
	if err := client.Subscribe("hubcap.synced"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("hubcap.sync", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("sync never contacted server")
	}
	if err := client.Call("hubcap.cancel", nil, &map[string]any{}); err != nil {
		t.Fatalf("hubcap.cancel failed: %v", err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		_, _ = client.AwaitEvent("hubcap.synced", 25*time.Millisecond)
		select {
		case ev := <-syncedCh:
			if ev["canceled"] != true {
				t.Fatalf("expected canceled:true on hubcap.synced, got %+v", ev)
			}
			return
		case <-deadline.C:
			t.Fatal("timed out waiting for hubcap.synced after cancel")
		default:
		}
	}
}

func TestHubcapSyncPreservesDLCPins(t *testing.T) {
	d, client, steamRoot, _ := newHubcapInstallEnv(t)
	srv := newHubcapInstallServer(t)
	d.hubcapBaseURL = srv.URL

	if err := d.hubcapRegistry.Add(hubcap.InstalledGame{
		AppID: "1091500", Name: "Cyberpunk 2077",
		Pins:    map[string]string{"1091501": "old-gid", "1091599": "dlc-gid"},
		DLCPins: map[string]string{"1091599": "dlc-gid"},
	}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	running, injected := true, true
	d.hubcapSteam = hubcapSteamHooks{
		ContractTarget: slsteam.HostContractTarget,
		State: func() (bool, bool) {
			mu.Lock()
			defer mu.Unlock()
			return running, injected
		},
		Stop: func(context.Context) error {
			mu.Lock()
			running, injected = false, false
			mu.Unlock()
			return nil
		},
		Start: func(context.Context) error {
			mu.Lock()
			running, injected = true, true
			mu.Unlock()
			return nil
		},
		AfterInstallCommand: func(appID string) error {
			return writeHubcapAppManifest(steamRoot, appID)
		},
	}

	syncedCh := make(chan map[string]any, 4)
	client.OnEvent = func(method string, params json.RawMessage) {
		if method == "hubcap.synced" {
			var ev map[string]any
			_ = json.Unmarshal(params, &ev)
			syncedCh <- ev
		}
	}
	if err := client.Subscribe("hubcap.synced"); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("hubcap.sync", nil, &map[string]any{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		_, _ = client.AwaitEvent("hubcap.synced", 25*time.Millisecond)
		select {
		case ev := <-syncedCh:
			if ev["updated"] != float64(1) {
				t.Fatalf("expected updated=1, got %+v", ev)
			}
			g, ok := d.hubcapRegistry.Get("1091500")
			if !ok {
				t.Fatal("entry missing")
			}
			if g.Pins["1091501"] != "8257246828900712620" || g.Pins["1091599"] != "dlc-gid" {
				t.Fatalf("sync wiped DLC pins: %+v", g.Pins)
			}
			return
		case <-deadline.C:
			t.Fatal("timed out waiting for hubcap.synced")
		default:
		}
	}
}

func TestWaitForSteamContentIgnoresStallWhilePausedOrQueued(t *testing.T) {
	d, _, steamRoot, _ := newHubcapInstallEnv(t)
	d.hubcapStallTimeout = 40 * time.Millisecond
	d.hubcapContentTimeout = 5 * time.Second

	var mu sync.Mutex
	calls := 0
	d.hubcapSteam.FindManifest = func(appID string) (slsteam.AppManifest, error) {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		switch {
		case c <= 15:
			// Simulate paused for > stallTimeout (15 * 2ms + scheduling)
			return slsteam.AppManifest{AppID: appID, StateFlags: slsteam.StateUpdatePaused}, nil
		case c <= 35:
			// Simulate queued
			return slsteam.AppManifest{AppID: appID, StateFlags: slsteam.StateUpdateQueued}, nil
		default:
			if err := writeHubcapAppManifest(steamRoot, appID); err != nil {
				return slsteam.AppManifest{}, err
			}
			return slsteam.FindAppManifest(appID)
		}
	}
	target, err := slsteam.HostContractTarget()
	if err != nil {
		t.Fatal(err)
	}
	if err := d.waitForSteamContent(context.Background(), target, "1091500", func(string, map[string]any) {}); err != nil {
		t.Fatalf("paused/queued download tripped stall guard: %v", err)
	}
}
