package main

import (
	"os"
	"testing"
)

// Regression: daemon.status described only sign-in state, so the Accounts
// page could not tell an import source (heroic, steam, local) from a store
// with a login and hardcoded its three stores, hiding Heroic. Status must
// carry login, refresh and found per store so any source the daemon reports
// can be shown honestly, including ones added later.
func TestStatusDescribesEveryStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, client := startDaemon(t)

	readStores := func() map[string]map[string]any {
		var status struct {
			Stores []map[string]any `json:"stores"`
		}
		if err := client.Call("daemon.status", map[string]any{}, &status); err != nil {
			t.Fatal(err)
		}
		byStore := map[string]map[string]any{}
		for _, s := range status.Stores {
			byStore[s["store"].(string)] = s
		}
		return byStore
	}

	byStore := readStores()
	for _, store := range []string{"epic", "gog", "amazon"} {
		s := byStore[store]
		if s == nil {
			t.Fatalf("%s missing from daemon.status", store)
		}
		if s["login"] != true {
			t.Errorf("%s: login = %v, want true", store, s["login"])
		}
		if s["refresh"] != true {
			t.Errorf("%s: refresh = %v, want true", store, s["refresh"])
		}
	}
	for _, store := range []string{"heroic", "steam", "local"} {
		s := byStore[store]
		if s == nil {
			t.Fatalf("%s missing from daemon.status", store)
		}
		if s["login"] != nil {
			t.Errorf("%s: login = %v, want absent (no sign-in)", store, s["login"])
		}
		if s["refresh"] != nil {
			t.Errorf("%s: refresh = %v, want absent (no Refresh support)", store, s["refresh"])
		}
		if _, ok := s["found"]; !ok {
			t.Errorf("%s: found missing, import sources must say found or not found", store)
		}
	}
	// startDaemon points HIKARI_HEROIC_CONFIG at an absent dir and HOME is
	// empty, so neither launcher is on this PC; local is Hikari's own.
	if byStore["heroic"]["found"] != false {
		t.Errorf("heroic: found = %v, want false", byStore["heroic"]["found"])
	}
	if byStore["steam"]["found"] != false {
		t.Errorf("steam: found = %v, want false", byStore["steam"]["found"])
	}
	if byStore["local"]["found"] != true {
		t.Errorf("local: found = %v, want true", byStore["local"]["found"])
	}

	// Heroic appearing on the PC flips its found state without a restart.
	if err := os.MkdirAll(d.paths.HeroicConfig, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := readStores()["heroic"]["found"]; got != true {
		t.Errorf("heroic after mkdir: found = %v, want true", got)
	}
}
