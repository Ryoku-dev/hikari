package umu

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestResolveFromAPIAndCache(t *testing.T) {
	var apiCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls++
		if r.URL.Query().Get("codename") != "baka" || r.URL.Query().Get("store") != "egs" {
			t.Errorf("bad query: %s", r.URL.RawQuery)
		}
		w.Write([]byte(`[{"title":"Baka","umu_id":"umu-1234"}]`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "umu_ids.json")
	r := NewResolver(path)
	r.base = srv.URL

	id, err := r.Resolve(context.Background(), "epic", "baka")
	if err != nil || id != "umu-1234" {
		t.Fatalf("resolve = %q, %v", id, err)
	}
	r2 := NewResolver(path)
	r2.base = "http://127.0.0.1:1"
	id, err = r2.Resolve(context.Background(), "epic", "baka")
	if err != nil || id != "umu-1234" {
		t.Fatalf("cached resolve = %q, %v", id, err)
	}
	if apiCalls != 1 {
		t.Fatalf("api called %d times, want 1", apiCalls)
	}
}

func TestMissIsCached(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "umu_ids.json")
	r := NewResolver(path)
	r.base = srv.URL
	for i := 0; i < 2; i++ {
		id, err := r.Resolve(context.Background(), "gog", "unknown-game")
		if err != nil || id != "" {
			t.Fatalf("miss resolve = %q, %v", id, err)
		}
	}
	if calls != 1 {
		t.Fatalf("miss should be cached, api called %d times", calls)
	}
}

func TestNetworkFailureIsNotFatal(t *testing.T) {
	r := NewResolver(filepath.Join(t.TempDir(), "umu_ids.json"))
	r.base = "http://127.0.0.1:1"
	id, err := r.Resolve(context.Background(), "epic", "baka")
	if id != "" {
		t.Fatalf("want empty id on failure, got %q", id)
	}
	if err == nil {
		t.Fatal("failure should be reported as an error (caller logs it)")
	}

	if _, err := os.Stat(r.path); !os.IsNotExist(err) {
		t.Fatal("a network failure must not persist any cache")
	}
}

func TestUnsupportedStoreAndEmptyApp(t *testing.T) {
	r := NewResolver(filepath.Join(t.TempDir(), "umu_ids.json"))
	if id, err := r.Resolve(context.Background(), "steam", "x"); id != "" || err != nil {
		t.Fatalf("steam should be a no-op: %q %v", id, err)
	}
	if id, err := r.Resolve(context.Background(), "epic", ""); id != "" || err != nil {
		t.Fatalf("empty app should be a no-op: %q %v", id, err)
	}
}

// A cache file an older build or a hand edit left with an explicit null map
// used to panic on the next assignment ("assignment to entry in nil map"),
// which takes the whole daemon down.
func TestNullCacheMapsDoNotPanic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "umu_ids.json")
	for _, body := range []string{`{"ids":null,"misses":null}`, `{"ids":null}`, `{"misses":null}`, `{}`} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		r := NewResolver(path)
		r.base = srv.URL // answers with an empty list, so the miss is recorded
		id, err := r.Resolve(context.Background(), "epic", "nullgame-"+body)
		if err != nil || id != "" {
			t.Fatalf("%s: resolve = %q, %v", body, id, err)
		}
	}
}

func TestResolveConcurrentAndMissTTL(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			w.Write([]byte(`[]`))
			return
		}
		w.Write([]byte(`[{"title":"Late","umu_id":"umu-9999"}]`))
	}))
	defer srv.Close()

	now := time.Now()
	r := NewResolver(filepath.Join(t.TempDir(), "umu_ids.json"))
	r.base = srv.URL
	r.now = func() time.Time { return now }

	// Concurrent calls share the cached miss safely under -race.
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Resolve(context.Background(), "gog", "late-game"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Resolve failed: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("api called %d times within TTL, want 1", got)
	}

	// After missTTL expires, Resolve re-queries and picks up the newly added ID.
	now = now.Add(missTTL + time.Minute)
	id, err := r.Resolve(context.Background(), "gog", "late-game")
	if err != nil || id != "umu-9999" {
		t.Fatalf("after TTL resolve = %q, %v; want umu-9999", id, err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("api called %d times after TTL, want 2", got)
	}
}
