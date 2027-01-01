package main

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"hikari/internal/api"
	"hikari/internal/library"
	"hikari/internal/mods"
)

// Regression: game.uninstall claims the key with a job that has no cancel
// function (beginJob only stores the id; ownJob installs the cancel later, and
// the uninstall path never installs one because it runs synchronously). A
// cancel request arriving in that window dereferenced the nil cancel and
// panicked the daemon; a panic on the unix transport kills the process.
func TestCancelInstallWithPendingJobDoesNotPanic(t *testing.T) {
	d, client := startDaemon(t)

	key := "epic/nativegame"
	if !d.beginJob(key) {
		t.Fatal("the key was already busy")
	}
	defer d.endJob(key)

	var out map[string]any
	err := client.Call("game.install.cancel", map[string]any{"store": "epic", "id": "nativegame"}, &out)
	if err == nil {
		t.Fatal("canceling a job that has no cancel function must report an error, not report success")
	}
	var rpcErr *api.Error
	if !errors.As(err, &rpcErr) {
		t.Fatalf("cancel error = %v, want a JSON-RPC error", err)
	}
	if rpcErr.Code == api.CodeInternal {
		t.Fatalf("cancel of an uncancelable job is a client error, got internal: %s", rpcErr.Message)
	}

	// The daemon must still answer after the cancel request.
	if err := client.Call("daemon.status", nil, &out); err != nil {
		t.Fatalf("the daemon stopped answering: %v", err)
	}
}

// A cancel that does arrive while a cancelable job owns the key must still
// reach that job's context.
func TestCancelInstallCancelsTheClaimedJob(t *testing.T) {
	d, client := startDaemon(t)

	key := "epic/nativegame"
	if !d.beginJob(key) {
		t.Fatal("the key was already busy")
	}
	defer d.endJob(key)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	job := "install-test"
	if !d.ownJob(key, &installJob{id: job, cancel: cancel}) {
		t.Fatal("could not take over the claimed job")
	}

	var out map[string]any
	if err := client.Call("game.install.cancel", map[string]any{"store": "epic", "id": "nativegame"}, &out); err != nil {
		t.Fatalf("cancel failed: %v", err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("the job context was not canceled")
	}
}

func TestCancelSourcesInstallByRawID(t *testing.T) {
	d, client := startDaemon(t)
	key := "sources/https://example.test/catalog.json/mygame"
	if !d.beginJob(key) {
		t.Fatal("key was already busy")
	}
	defer d.endJob(key)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !d.ownJob(key, &installJob{id: "src-dl", cancel: cancel}) {
		t.Fatal("could not own job")
	}
	var out map[string]any
	if err := client.Call("game.install.cancel", map[string]any{"store": "sources", "id": "mygame"}, &out); err != nil {
		t.Fatalf("cancel by raw sources id failed: %v", err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("job context was not canceled")
	}
}

type fakeExternalProvider struct {
	store string
	games []library.Game
}

func (f *fakeExternalProvider) Store() string { return f.store }
func (f *fakeExternalProvider) List(context.Context) ([]library.Game, error) {
	return f.games, nil
}
func (f *fakeExternalProvider) Install(context.Context, string, library.InstallOptions, func(library.InstallProgress)) error {
	return errors.New("should not call Install")
}
func (f *fakeExternalProvider) Update(context.Context, string, library.InstallOptions, func(library.InstallProgress)) error {
	return errors.New("should not call Update")
}
func (f *fakeExternalProvider) Repair(context.Context, string, library.InstallOptions, func(library.InstallProgress)) error {
	return errors.New("should not call Repair")
}
func (f *fakeExternalProvider) Uninstall(context.Context, string, bool) error {
	return errors.New("should not call Uninstall")
}

func TestExternalOwnerGuardsAllFourOps(t *testing.T) {
	d, client := startDaemon(t)
	const store = "fakeext"
	d.library = library.NewService(append(d.library.Providers(), &fakeExternalProvider{
		store: store,
		games: []library.Game{
			{Store: store, ID: "heroic-g", Title: "Heroic Game", Installed: true, Source: library.SourceHeroicImport},
			{Store: store, ID: "scan-g", Title: "Scan Game", Installed: true, Source: library.SourceScanImport},
		},
	})...)
	for _, tc := range []struct {
		method string
		params map[string]any
	}{
		{"game.install", map[string]any{"store": store, "id": "heroic-g", "path": "/tmp/x"}},
		{"game.install", map[string]any{"store": store, "id": "scan-g", "path": "/tmp/x"}},
		{"game.update", map[string]any{"store": store, "id": "heroic-g"}},
		{"game.update", map[string]any{"store": store, "id": "scan-g"}},
		{"game.repair", map[string]any{"store": store, "id": "heroic-g"}},
		{"game.repair", map[string]any{"store": store, "id": "scan-g"}},
		{"game.uninstall", map[string]any{"store": store, "id": "heroic-g"}},
		{"game.uninstall", map[string]any{"store": store, "id": "scan-g"}},
	} {
		err := client.Call(tc.method, tc.params, &map[string]any{})
		var rpcErr *api.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != api.CodeUnsupported {
			t.Errorf("%s(%v) = %v, want CodeUnsupported", tc.method, tc.params["id"], err)
		}
	}
}

type fakeUninstallProvider struct {
	store string
	games []library.Game
}

func (f *fakeUninstallProvider) Store() string                                { return f.store }
func (f *fakeUninstallProvider) List(context.Context) ([]library.Game, error) { return f.games, nil }
func (f *fakeUninstallProvider) Install(context.Context, string, library.InstallOptions, func(library.InstallProgress)) error {
	return nil
}
func (f *fakeUninstallProvider) Uninstall(context.Context, string, bool) error { return nil }

type recordingClearDeployMods struct {
	*mods.Fake
	mu      sync.Mutex
	cleared []string
	err     error
}

func (r *recordingClearDeployMods) ClearDeployState(_ context.Context, game string) error {
	r.mu.Lock()
	r.cleared = append(r.cleared, game)
	err := r.err
	r.mu.Unlock()
	return err
}

func TestGameUninstallClearsModDeployState(t *testing.T) {
	d, client := startDaemon(t)
	const store = library.StoreSteam
	d.library = library.NewService(&fakeUninstallProvider{
		store: store,
		games: []library.Game{
			{Store: store, ID: "489830", Title: "Skyrim Special Edition", Installed: true, InstallPath: "/games/Skyrim Special Edition"},
		},
	})
	rec := &recordingClearDeployMods{Fake: mods.NewFake()}
	d.mods = rec

	// keep_files: true must NOT clear deploy state.
	if err := client.Call("game.uninstall", map[string]any{"store": store, "id": "489830", "keep_files": true}, &map[string]any{}); err != nil {
		t.Fatalf("game.uninstall(keep_files=true): %v", err)
	}
	rec.mu.Lock()
	if len(rec.cleared) != 0 {
		t.Fatalf("keep_files=true cleared deploy state: %v", rec.cleared)
	}
	rec.mu.Unlock()

	// keep_files: false must clear deploy state, and even if ClearDeployState fails, uninstall succeeds.
	rec.err = errors.New("bridge unavailable")
	if err := client.Call("game.uninstall", map[string]any{"store": store, "id": "489830", "keep_files": false}, &map[string]any{}); err != nil {
		t.Fatalf("game.uninstall(keep_files=false) failed on ClearDeployState error: %v", err)
	}
	rec.mu.Lock()
	got := append([]string(nil), rec.cleared...)
	rec.mu.Unlock()
	if len(got) != 1 || got[0] != "skyrim_se" {
		t.Fatalf("ClearDeployState called with %v, want [skyrim_se]", got)
	}
}
