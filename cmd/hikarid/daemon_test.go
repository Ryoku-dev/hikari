package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hikari/internal/api"
	"hikari/internal/art"
	"hikari/internal/library"
)

const fakeLegendary = `#!/bin/sh
case "$1" in
  install)
    echo "Download size: 100.00 MiB"
    echo "Downloaded: 1.00 MiB"
    sleep 300
    exit 0 ;;
  launch)
    sleep 300
    exit 0 ;;
  update)
    echo "Downloaded: 50.00 MiB"
    exit 0 ;;
  repair)
    echo "Verifying..."
    exit 0 ;;
esac
echo "unexpected: $*" >&2
exit 1
`

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func startDaemon(t *testing.T) (*daemon, *api.Client) {
	t.Helper()
	d, client, _ := startDaemonServer(t)
	return d, client
}

// startDaemonServer is startDaemon, plus the api.Server, for tests that need
// to publish events on the same daemon the client talks to.
func startDaemonServer(t *testing.T) (*daemon, *api.Client, *api.Server) {
	t.Helper()
	cfgRoot := t.TempDir()
	dataRoot := t.TempDir()
	runtime := t.TempDir()
	// Isolate HOME too: the steam and scan providers read launcher trees under
	// it, and a test must never touch the real ones.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", cfgRoot)
	t.Setenv("XDG_DATA_HOME", dataRoot)
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(cfgRoot, "heroic-absent"))

	bin := filepath.Join(t.TempDir(), "legendary")
	if err := os.WriteFile(bin, []byte(fakeLegendary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfgRoot, "hikari"), 0o755); err != nil {
		t.Fatal(err)
	}
	settings := "[engines]\nlegendary_bin = \"" + bin + "\"\n"
	if err := os.WriteFile(filepath.Join(cfgRoot, "hikari", "settings.toml"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	engDir := filepath.Join(cfgRoot, "hikari", "engines", "legendary")
	if err := os.MkdirAll(engDir, 0o755); err != nil {
		t.Fatal(err)
	}
	installed := `{"nativegame":{"install_path":"/games/Native","platform":"Linux","version":"1.0"}}`
	if err := os.WriteFile(filepath.Join(engDir, "installed.json"), []byte(installed), 0o600); err != nil {
		t.Fatal(err)
	}
	metaDir := filepath.Join(engDir, "metadata")
	if err := os.MkdirAll(metaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"metadata":{"title":"Native Game","keyImages":[{"type":"DieselGameBox","url":"https://cdn.example.test/nativegame/cover.jpg"}]}}`
	if err := os.WriteFile(filepath.Join(metaDir, "nativegame.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}

	d, err := newDaemon(discardLogger(), false)
	if err != nil {
		t.Fatal(err)
	}
	d.watchInterval = 40 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv := api.NewServer(discardLogger())
	d.register(srv, ctx)
	// The keyring load is async now; let it settle so tests see a loaded daemon
	// the way the old synchronous startup gave them. Under the offline test env
	// it finishes at once (no bus, file fallback).
	select {
	case <-d.secretsLoaded:
	case <-time.After(2 * time.Second):
	}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx, filepath.Join(runtime, "hikari.sock")) }()
	t.Cleanup(func() { cancel(); <-done })

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		client, err := api.Dial(filepath.Join(runtime, "hikari.sock"))
		if err == nil {
			return d, client, srv
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("daemon socket never came up")
	return nil, nil, nil
}

func awaitProgress(t *testing.T, client *api.Client, state string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		params, err := client.AwaitEvent("install.progress", deadline.Sub(time.Now()))
		if err != nil {
			break
		}
		var p struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &p) == nil && p.State == state {
			return
		}
	}
	t.Fatalf("no install.progress with state %q", state)
}

func TestArtworkLocalFillsAsync(t *testing.T) {
	var hits atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte("fake-jpeg-bytes"))
	}))
	defer imgSrv.Close()

	d, client := startDaemon(t)
	d.art = art.NewWithGetter(filepath.Join(t.TempDir(), "art"), &loopbackGetter{base: imgSrv.URL})

	if err := client.Subscribe("library.changed", "artwork.updated"); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": "epic"}, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Games) == 0 {
		t.Fatal("fixture game missing")
	}
	if res.Games[0].ArtworkLocal.Cover != "" {
		t.Fatal("first list should have no local artwork yet")
	}
	// library.list must never trigger background downloads or library.changed.
	if _, err := client.AwaitEvent("library.changed", 150*time.Millisecond); err == nil {
		t.Fatal("library.list must not publish library.changed for artwork")
	}
	if hits.Load() != 0 {
		t.Fatalf("library.list triggered %d artwork downloads, want 0", hits.Load())
	}

	// On-demand artwork.covers returns {} immediately and fetches asynchronously.
	var coversRes struct {
		Covers map[string]string `json:"covers"`
	}
	if err := client.Call("artwork.covers", map[string]any{
		"games": []map[string]any{{"store": "epic", "id": res.Games[0].ID}},
	}, &coversRes); err != nil {
		t.Fatal(err)
	}
	if len(coversRes.Covers) != 0 {
		t.Fatalf("expected empty covers on first request, got %+v", coversRes.Covers)
	}
	params, err := client.AwaitEvent("artwork.updated", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Covers map[string]string `json:"covers"`
	}
	if err := json.Unmarshal(params, &ev); err != nil {
		t.Fatalf("bad artwork.updated: %s (%v)", params, err)
	}
	key := "epic/" + res.Games[0].ID
	if ev.Covers[key] == "" || !strings.HasSuffix(ev.Covers[key], ".jpg") {
		t.Fatalf("artwork.updated missing %s: %+v", key, ev.Covers)
	}
	if _, err := client.AwaitEvent("library.changed", 100*time.Millisecond); err == nil {
		t.Fatal("artwork.covers must emit artwork.updated, never library.changed")
	}
	if err := client.Call("library.list", map[string]any{"store": "epic"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Games[0].ArtworkLocal.Cover == "" || !strings.HasSuffix(res.Games[0].ArtworkLocal.Cover, ".jpg") {
		t.Fatalf("artwork_local not filled: %+v", res.Games[0].ArtworkLocal)
	}
}

type pathForwardGetter struct{ base string }

func (g *pathForwardGetter) Do(req *http.Request) (*http.Response, error) {
	return http.Get(g.base + req.URL.Path)
}

func makeJPEGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 0x80, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestArtworkCoversScalesPortraitAndRespectsVariants(t *testing.T) {
	portrait := makeJPEGBytes(t, 600, 900)
	banner := makeJPEGBytes(t, 800, 450)
	var squareHits, coverHits, logoHits atomic.Int32
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "square.jpg"):
			squareHits.Add(1)
			w.Write(portrait)
		case strings.HasSuffix(r.URL.Path, "cover.jpg"):
			coverHits.Add(1)
			w.Write(banner)
		case strings.HasSuffix(r.URL.Path, "logo.png"):
			logoHits.Add(1)
			w.Write(banner)
		default:
			http.NotFound(w, r)
		}
	}))
	defer imgSrv.Close()

	d, client := startDaemon(t)
	d.art = art.NewWithGetter(filepath.Join(t.TempDir(), "art"), &pathForwardGetter{base: imgSrv.URL})

	metaDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hikari", "engines", "legendary", "metadata")
	meta := `{
  "metadata": {
    "title": "Portrait Game",
    "keyImages": [
      {"type": "DieselGameBox", "url": "https://cdn.example.test/p/cover.jpg"},
      {"type": "DieselGameBoxTall", "url": "https://cdn.example.test/p/square.jpg"},
      {"type": "DieselGameBoxLogo", "url": "https://cdn.example.test/p/logo.png"}
    ]
  }
}`
	if err := os.WriteFile(filepath.Join(metaDir, "portrait.json"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := client.Subscribe("artwork.updated"); err != nil {
		t.Fatal(err)
	}

	// Request variant "cover" twice concurrently — must fetch only Square once
	// and never touch Cover or Logo.
	var r1, r2 struct {
		Covers map[string]string `json:"covers"`
	}
	req := map[string]any{"games": []map[string]any{{"store": "epic", "id": "portrait", "variant": "cover"}}}
	if err := client.Call("artwork.covers", req, &r1); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("artwork.covers", req, &r2); err != nil {
		t.Fatal(err)
	}
	params, err := client.AwaitEvent("artwork.updated", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Covers map[string]string `json:"covers"`
	}
	if err := json.Unmarshal(params, &ev); err != nil {
		t.Fatal(err)
	}
	got := ev.Covers["epic/portrait"]
	if !strings.HasSuffix(got, "-w400.jpg") {
		t.Fatalf("cover thumbnail = %q, want -w400.jpg", got)
	}
	if squareHits.Load() != 1 || coverHits.Load() != 0 || logoHits.Load() != 0 {
		t.Fatalf("hits square=%d cover=%d logo=%d; want 1, 0, 0", squareHits.Load(), coverHits.Load(), logoHits.Load())
	}

	// Warm repeat returns the scaled path immediately.
	if err := client.Call("artwork.covers", req, &r1); err != nil {
		t.Fatal(err)
	}
	if r1.Covers["epic/portrait"] != got {
		t.Fatalf("warm artwork.covers = %+v, want %q", r1.Covers, got)
	}

	// Variant "banner" fetches only Cover and returns the unscaled original.
	breq := map[string]any{"games": []map[string]any{{"store": "epic", "id": "portrait", "variant": "banner"}}}
	if err := client.Call("artwork.covers", breq, &r1); err != nil {
		t.Fatal(err)
	}
	bparams, err := client.AwaitEvent("artwork.updated", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(bparams, &ev); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ev.Covers["epic/portrait"], "-w400") || ev.Covers["epic/portrait"] == "" {
		t.Fatalf("banner path = %q, want unscaled cover", ev.Covers["epic/portrait"])
	}
	if coverHits.Load() != 1 || logoHits.Load() != 0 {
		t.Fatalf("banner hits cover=%d logo=%d; want 1, 0", coverHits.Load(), logoHits.Load())
	}

	// Batch larger than 64 is capped without error.
	big := make([]map[string]any, 80)
	for i := range big {
		big[i] = map[string]any{"store": "epic", "id": fmt.Sprintf("missing-%d", i)}
	}
	big[0] = map[string]any{"store": "epic", "id": "portrait", "variant": "cover"}
	if err := client.Call("artwork.covers", map[string]any{"games": big}, &r1); err != nil {
		t.Fatal(err)
	}
	if r1.Covers["epic/portrait"] != got {
		t.Fatalf("capped batch dropped first entry: %+v", r1.Covers)
	}
}

type loopbackGetter struct{ base string }

func (g *loopbackGetter) Do(req *http.Request) (*http.Response, error) {
	return http.Get(g.base + "/cover.jpg")
}

func TestUpdateEndToEnd(t *testing.T) {
	_, client := startDaemon(t)
	engDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hikari", "engines", "legendary")
	inst := filepath.Join(engDir, "installed.json")
	if err := os.Chtimes(inst, time.Now().Add(time.Hour), time.Now().Add(time.Hour)); err != nil {
		_ = err
	}
	if err := client.Subscribe("install.progress"); err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := client.Call("game.update", map[string]any{"store": "epic", "id": "nativegame"}, &res); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		params, err := client.AwaitEvent("install.progress", deadline.Sub(time.Now()))
		if err != nil {
			break
		}
		var p struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &p) == nil {
			if p.State == "done" {
				return
			}
			if p.State == "error" {
				t.Fatal("update errored")
			}
		}
	}
	t.Fatal("no done event for update")
}

func TestFavoriteRoundTrip(t *testing.T) {
	_, client := startDaemon(t)
	var res map[string]any
	if err := client.Call("game.favorite", map[string]any{"store": "epic", "id": "nativegame"}, &res); err != nil {
		t.Fatal(err)
	}
	if res["favorite"] != true {
		t.Fatalf("toggle on: %+v", res)
	}
	var list struct {
		Games []struct {
			ID       string `json:"id"`
			Favorite bool   `json:"favorite"`
		} `json:"games"`
	}
	if err := client.Call("library.list", nil, &list); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, g := range list.Games {
		if g.ID == "nativegame" && g.Favorite {
			found = true
		}
	}
	if !found {
		t.Fatal("favorite not listed")
	}
	var one struct {
		ID       string `json:"id"`
		Favorite bool   `json:"favorite"`
	}
	if err := client.Call("library.get", map[string]any{"store": "epic", "id": "nativegame"}, &one); err != nil {
		t.Fatal(err)
	}
	if !one.Favorite {
		t.Fatal("library.get dropped the favorite flag")
	}
	if err := client.Call("game.favorite", map[string]any{
		"store": "epic", "id": "nativegame", "favorite": false,
	}, &res); err != nil {
		t.Fatal(err)
	}
	if res["favorite"] != false {
		t.Fatalf("explicit off: %+v", res)
	}
}

func TestLocalGamesRoundTrip(t *testing.T) {
	_, client := startDaemon(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "run.sh")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var g library.Game
	if err := client.Call("game.add_local", map[string]any{
		"title": "Mine", "executable": exe, "platform": "Linux", "args": []string{"-x"},
	}, &g); err != nil {
		t.Fatal(err)
	}
	if g.Store != "local" || g.Runner != "local" || !g.Installed {
		t.Fatalf("bad local game: %+v", g)
	}
	var list struct {
		Games []library.Game `json:"games"`
	}
	if err := client.Call("library.list", map[string]any{"store": "local"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 1 || list.Games[0].ID != g.ID {
		t.Fatalf("local list: %+v", list.Games)
	}
	var plan struct {
		Plan struct {
			Argv []string `json:"argv"`
		} `json:"plan"`
	}
	if err := client.Call("game.launch", map[string]any{
		"store": "local", "id": g.ID, "dry_run": true,
	}, &plan); err != nil {
		t.Fatal(err)
	}
	if strings.Join(plan.Plan.Argv, " ") != exe+" -x" {
		t.Fatalf("local plan: %q", plan.Plan.Argv)
	}
	if err := client.Call("game.remove_local", map[string]any{"id": g.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("library.list", map[string]any{"store": "local"}, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Games) != 0 {
		t.Fatalf("remove failed: %+v", list.Games)
	}
}

// The window sends lowercase platform labels; the CLI sends title-case.
// Both must reach game.add_local without a validation error.
func TestAddLocalAcceptsWindowPlatformValues(t *testing.T) {
	_, client := startDaemon(t)
	dir := t.TempDir()
	for _, tc := range []struct {
		given string
		want  string
	}{
		{"linux", "Linux"},
		{"windows", "Windows"},
	} {
		exe := filepath.Join(dir, tc.given+".bin")
		if err := os.WriteFile(exe, []byte("hello"), 0o755); err != nil {
			t.Fatal(err)
		}
		var g library.Game
		if err := client.Call("game.add_local", map[string]any{
			"title": tc.given, "executable": exe, "platform": tc.given,
		}, &g); err != nil {
			t.Errorf("platform %q rejected: %v", tc.given, err)
			continue
		}
		if g.Platform != tc.want {
			t.Errorf("platform %q: got %q, want %q", tc.given, g.Platform, tc.want)
		}
	}
}

func TestLaunchOptionInDryRun(t *testing.T) {
	_, client := startDaemon(t)
	var res struct {
		Plan struct {
			Argv []string `json:"argv"`
		} `json:"plan"`
	}
	if err := client.Call("game.launch", map[string]any{
		"store": "epic", "id": "nativegame", "dry_run": true,
		"option": map[string]any{"name": "Windowed", "type": "basic", "params": []string{"-windowed", "-nosound"}},
	}, &res); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(res.Plan.Argv, " ")
	if !strings.Contains(joined, "-windowed -nosound") {
		t.Fatalf("option params missing from plan: %s", joined)
	}
}

func TestRepairEndToEnd(t *testing.T) {
	_, client := startDaemon(t)
	if err := client.Subscribe("install.progress"); err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := client.Call("game.repair", map[string]any{"store": "epic", "id": "nativegame"}, &res); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		params, err := client.AwaitEvent("install.progress", deadline.Sub(time.Now()))
		if err != nil {
			break
		}
		var p struct {
			State string `json:"state"`
		}
		if json.Unmarshal(params, &p) == nil && p.State == "done" {
			return
		}
	}
	t.Fatal("no done event for repair")
}

func TestSavesNeedPath(t *testing.T) {
	_, client := startDaemon(t)
	err := client.Call("game.saves.sync", map[string]any{
		"store": "epic", "id": "nativegame", "direction": "upload",
	}, nil)
	if err == nil {
		t.Fatal("sync without save_path should fail")
	}
	if !strings.Contains(err.Error(), "save path") {
		t.Fatalf("error should mention the save path: %v", err)
	}
}

func TestLibraryChangedPushesOnStateFileChange(t *testing.T) {
	_, client := startDaemon(t)
	if err := client.Subscribe("library.changed"); err != nil {
		t.Fatal(err)
	}

	installed := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hikari", "engines", "legendary", "installed.json")
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(installed, future, future); err != nil {
		t.Fatal(err)
	}
	params, err := client.AwaitEvent("library.changed", 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var ev struct {
		Store string `json:"store"`
	}
	if json.Unmarshal(params, &ev) != nil || ev.Store != "epic" {
		t.Fatalf("bad library.changed: %s", params)
	}
}

func TestInstallCancelEndToEnd(t *testing.T) {
	_, client := startDaemon(t)
	if err := client.Subscribe("install.progress"); err != nil {
		t.Fatal(err)
	}
	var res map[string]any
	if err := client.Call("game.install", map[string]any{
		"store": "epic", "id": "whatever", "path": t.TempDir(),
	}, &res); err != nil {
		t.Fatal(err)
	}
	awaitProgress(t, client, "downloading")

	if err := client.Call("game.install.cancel", map[string]any{
		"store": "epic", "id": "whatever",
	}, &res); err != nil {
		t.Fatal(err)
	}
	awaitProgress(t, client, "canceled")

	err := client.Call("game.install.cancel", map[string]any{"store": "epic", "id": "whatever"}, &res)
	var re *api.Error
	if apiErr, ok := err.(*api.Error); !ok || apiErr.Code != api.CodeBusy {
		_ = re
		t.Fatalf("want -32002 for idle cancel, got %v", err)
	}
}

func TestLaunchDryRunCarriesUmuID(t *testing.T) {
	_, client := startDaemon(t)

	dataDir := os.Getenv("XDG_DATA_HOME")
	if err := os.WriteFile(filepath.Join(dataDir, "hikari", "umu_ids.json"),
		[]byte(`{"ids":{"egs_nativegame":"umu-777"},"misses":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Plan struct {
			Env map[string]string `json:"env"`
		} `json:"plan"`
	}
	if err := client.Call("game.launch", map[string]any{
		"store": "epic", "id": "nativegame", "dry_run": true,
	}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Plan.Env["GAMEID"] != "umu-777" {
		t.Fatalf("GAMEID = %q, want umu-777 from cache", res.Plan.Env["GAMEID"])
	}
}

func TestLaunchRunningAndStopEndToEnd(t *testing.T) {
	_, client := startDaemon(t)

	var res map[string]any
	if err := client.Call("game.launch", map[string]any{
		"store": "epic", "id": "nativegame",
	}, &res); err != nil {
		t.Fatal(err)
	}
	if res["state"] != "launching" {
		t.Fatalf("launch reply = %v, want launching", res)
	}

	var running struct {
		Games []struct {
			Store string `json:"store"`
			ID    string `json:"id"`
			State string `json:"state"`
			Pid   int    `json:"pid"`
		} `json:"games"`
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if err := client.Call("game.running", nil, &running); err != nil {
			t.Fatal(err)
		}
		if len(running.Games) == 1 && running.Games[0].Pid != 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(running.Games) != 1 {
		t.Fatalf("game never appeared in game.running: %+v", running)
	}
	g := running.Games[0]
	if g.Store != "epic" || g.ID != "nativegame" || g.State != "playing" || g.Pid == 0 {
		t.Fatalf("running entry wrong: %+v", g)
	}

	if err := client.Call("game.stop", map[string]any{"store": "epic", "id": "nativegame"}, &res); err != nil {
		t.Fatal(err)
	}
	if err := client.Call("game.running", nil, &running); err != nil {
		t.Fatal(err)
	}
	if len(running.Games) != 0 {
		t.Fatalf("stopped game still listed: %+v", running)
	}
}

// Regression: newDaemon used to rename state.json to .corrupt on any read
// error, not just corrupt JSON.
func TestNewDaemonOnlyQuarantinesCorruptState(t *testing.T) {
	// 1. Corrupt JSON is moved aside to state.json.corrupt.
	cfg1 := t.TempDir()
	data1 := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg1)
	t.Setenv("XDG_DATA_HOME", data1)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(cfg1, "heroic-absent"))
	stateDir1 := filepath.Join(data1, "hikari")
	if err := os.MkdirAll(stateDir1, 0o755); err != nil {
		t.Fatal(err)
	}
	statePath1 := filepath.Join(stateDir1, "state.json")
	if err := os.WriteFile(statePath1, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newDaemon(discardLogger(), true); err != nil {
		t.Fatalf("newDaemon should recover from corrupt JSON: %v", err)
	}
	if _, err := os.Stat(statePath1 + ".corrupt"); err != nil {
		t.Fatalf("corrupt state.json was not quarantined: %v", err)
	}

	// 2. Non-JSON read error (directory at state.json) returns an error and
	// does NOT move state.json aside to .corrupt.
	cfg2 := t.TempDir()
	data2 := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg2)
	t.Setenv("XDG_DATA_HOME", data2)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	t.Setenv("HIKARI_HEROIC_CONFIG", filepath.Join(cfg2, "heroic-absent"))
	statePath2 := filepath.Join(data2, "hikari", "state.json")
	if err := os.MkdirAll(statePath2, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := newDaemon(discardLogger(), true); err == nil {
		t.Fatal("newDaemon must return an error on non-JSON read failure")
	}
	if _, err := os.Stat(statePath2 + ".corrupt"); err == nil {
		t.Fatal("non-JSON read failure must not rename state.json to .corrupt")
	}
	if _, err := os.Stat(statePath2); err != nil {
		t.Fatalf("state.json path disappeared after read error: %v", err)
	}
}
