package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestArtworkCoverResolvesCachesAndPersists(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cover") {
			_, _ = w.Write([]byte("fake-jpeg-" + r.URL.Path))
			return
		}
		http.NotFound(w, r)
	}))
	defer imgSrv.Close()

	d, client := startDaemon(t)
	lookups := 0
	d.coverURLs = func(_ context.Context, title string) ([]string, error) {
		lookups++
		if strings.EqualFold(title, "Hades") {
			return []string{imgSrv.URL + "/cover.jpg"}, nil
		}
		return nil, nil
	}

	type coverRes struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	}
	var res coverRes
	if err := client.Call("artwork.cover", map[string]any{"title": "Hades"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.URL != imgSrv.URL+"/cover.jpg" || res.Path == "" || !strings.HasPrefix(res.Path, d.art.Dir()) {
		t.Fatalf("cover = %+v", res)
	}
	body, err := os.ReadFile(res.Path)
	if err != nil || string(body) != "fake-jpeg-/cover.jpg" {
		t.Fatalf("cached file = %q, %v", body, err)
	}
	if lookups != 1 {
		t.Fatalf("lookups = %d, want 1", lookups)
	}

	// Repeat call is served from the persisted title cache.
	var again coverRes
	if err := client.Call("artwork.cover", map[string]any{"title": "hades"}, &again); err != nil {
		t.Fatal(err)
	}
	if again.Path != res.Path || lookups != 1 {
		t.Fatalf("cached cover = %+v, lookups %d", again, lookups)
	}
	// Simulate a daemon restart reading artwork-covers.json back.
	d.artCoverMu.Lock()
	d.artCovers = nil
	d.artCoversReady = false
	d.artCoverMu.Unlock()
	if err := client.Call("artwork.cover", map[string]any{"title": "Hades"}, &again); err != nil {
		t.Fatal(err)
	}
	if again.Path != res.Path || lookups != 1 {
		t.Fatalf("reloaded cached cover = %+v, lookups %d", again, lookups)
	}

	// A title with no match records a negative entry and does not search again
	// while it is fresh.
	var none coverRes
	if err := client.Call("artwork.cover", map[string]any{"title": "Unknown Game"}, &none); err != nil {
		t.Fatal(err)
	}
	if none.URL != "" || none.Path != "" {
		t.Fatalf("no match = %+v", none)
	}
	if err := client.Call("artwork.cover", map[string]any{"title": "Unknown Game"}, &none); err != nil {
		t.Fatal(err)
	}
	if lookups != 2 {
		t.Fatalf("negative result should be cached, lookups = %d", lookups)
	}

	// Warming a manually chosen URL downloads it and remembers it for the title.
	if err := client.Call("artwork.cover", map[string]any{"title": "Chosen", "url": imgSrv.URL + "/cover-chosen.jpg"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Path == "" || !strings.HasPrefix(res.Path, d.art.Dir()) {
		t.Fatalf("manual cover = %+v", res)
	}
	if err := client.Call("artwork.cover", map[string]any{"title": "Chosen"}, &again); err != nil {
		t.Fatal(err)
	}
	if again.Path != res.Path || lookups != 2 {
		t.Fatalf("manual choice was not reused: %+v, lookups %d", again, lookups)
	}
}

func TestArtworkCoverStaleCachedURLRecovered(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/good.jpg" {
			_, _ = w.Write([]byte("good-jpeg-bytes"))
			return
		}
		http.NotFound(w, r)
	}))
	defer imgSrv.Close()

	d, client := startDaemon(t)
	bad := imgSrv.URL + "/bad.jpg"
	good := imgSrv.URL + "/good.jpg"
	if err := d.setArtCover("Stale Game", bad); err != nil {
		t.Fatal(err)
	}
	d.coverURLs = func(context.Context, string) ([]string, error) {
		return []string{bad, good}, nil
	}
	var res struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	}
	if err := client.Call("artwork.cover", map[string]any{"title": "Stale Game"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.URL != good || res.Path == "" {
		t.Fatalf("recovered cover = %+v", res)
	}
	if entry, _ := d.artCoverEntryFor("Stale Game"); entry.URL != good {
		t.Fatalf("persisted cover = %+v", entry)
	}
}

func TestArtworkCoverLookupFailureRetries(t *testing.T) {
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake-jpeg-bytes"))
	}))
	defer imgSrv.Close()

	d, client := startDaemon(t)
	lookups := 0
	d.coverURLs = func(_ context.Context, title string) ([]string, error) {
		lookups++
		if lookups == 1 {
			return nil, errors.New("cover service is down")
		}
		return []string{imgSrv.URL + "/cover.jpg"}, nil
	}
	var res struct {
		URL  string `json:"url"`
		Path string `json:"path"`
	}
	if err := client.Call("artwork.cover", map[string]any{"title": "Retry Me"}, &res); err == nil {
		t.Fatal("lookup failure should be reported")
	}
	if _, known := d.artCoverEntryFor("Retry Me"); known {
		t.Fatal("lookup failure must not be cached as no cover")
	}
	if err := client.Call("artwork.cover", map[string]any{"title": "Retry Me"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Path == "" || lookups != 2 {
		t.Fatalf("retry cover = %+v, lookups %d", res, lookups)
	}
}

// Regression: setArtCover used to unlock d.artCoverMu before calling
// atomicfile.Write, letting an older snapshot overwrite a newer one on disk.
func TestSetArtCoverConcurrentWritesDoNotLoseEntries(t *testing.T) {
	d, _ := startDaemon(t)
	const n = 24
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			title := fmt.Sprintf("Concurrent Game %d", i)
			url := fmt.Sprintf("https://example.test/cover-%d.jpg", i)
			if err := d.setArtCover(title, url); err != nil {
				t.Errorf("setArtCover(%q): %v", title, err)
			}
		}(i)
	}
	wg.Wait()

	// Force a reload from artwork-covers.json on disk.
	d.artCoverMu.Lock()
	d.artCovers = nil
	d.artCoversReady = false
	d.artCoverMu.Unlock()

	for i := 0; i < n; i++ {
		title := fmt.Sprintf("Concurrent Game %d", i)
		want := fmt.Sprintf("https://example.test/cover-%d.jpg", i)
		entry, ok := d.artCoverEntryFor(title)
		if !ok || entry.URL != want {
			t.Fatalf("missing or wrong persisted cover for %q: %+v (ok=%v)", title, entry, ok)
		}
	}
}
