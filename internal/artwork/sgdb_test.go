package artwork

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSGDBFlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/search/autocomplete/"):
			w.Write([]byte(`{"success":true,"data":[{"id":7,"name":"Fall Guys"}]}`))
		case strings.Contains(r.URL.Path, "/grids/game/7"):
			if r.URL.Query().Get("dimensions") != "600x900" {
				t.Errorf("dimensions filter missing: %s", r.URL.RawQuery)
			}
			w.Write([]byte(`{"success":true,"data":[{"url":"https://cdn.sgdb/1.png","thumb":"https://cdn.sgdb/t1.png","width":600,"height":900}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := New("key123")
	s.sgdbBase = srv.URL
	cands, err := s.Search(context.Background(), "Fall Guys")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Name != "Fall Guys" || cands[0].Source != "steamgriddb" {
		t.Fatalf("candidates: %+v", cands)
	}
	if len(cands[0].Covers) != 1 || cands[0].Covers[0].URL != "https://cdn.sgdb/1.png" {
		t.Fatalf("covers: %+v", cands[0].Covers)
	}
}

func TestKeylessSteamFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/storesearch/") || r.URL.Query().Get("term") != "Fall Guys" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"total":1,"items":[{"id":1097150,"name":"Fall Guys","tiny_image":"https://cdn.steam/tiny.jpg"}]}`))
	}))
	defer srv.Close()

	s := New("")
	s.steamBase = srv.URL
	cands, err := s.Search(context.Background(), "Fall Guys")
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].ID != "1097150" || cands[0].Source != "steam" {
		t.Fatalf("candidates: %+v", cands)
	}
	if len(cands[0].Covers) < 1 || !strings.Contains(cands[0].Covers[0].URL, "1097150/header.jpg") {
		t.Fatalf("covers: %+v", cands[0].Covers)
	}
}

func TestBadKeyFallsBack(t *testing.T) {

	sgdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer sgdb.Close()
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"total":1,"items":[{"id":1,"name":"X","tiny_image":"t"}]}`))
	}))
	defer steam.Close()

	s := New("bad")
	s.sgdbBase = sgdb.URL
	s.steamBase = steam.URL
	cands, err := s.Search(context.Background(), "X")
	if err != nil || len(cands) != 1 || cands[0].Source != "steam" {
		t.Fatalf("fallback failed: %+v %v", cands, err)
	}
}

func TestCoverURLsSteamExactMatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/storesearch/") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"total":2,"items":[
			{"id":1145350,"name":"Hades II"},
			{"id":1145360,"name":"Hades"}
		]}`))
	}))
	defer srv.Close()

	s := New("")
	s.steamBase = srv.URL
	urls, err := s.CoverURLs(context.Background(), "Hades")
	if err != nil {
		t.Fatal(err)
	}
	if len(urls) != 2 {
		t.Fatalf("urls = %+v, want portrait + header", urls)
	}
	if !strings.Contains(urls[0], "/1145360/library_600x900.jpg") ||
		!strings.Contains(urls[1], "/1145360/header.jpg") {
		t.Fatalf("urls picked the wrong game: %+v", urls)
	}
	// A title with no exact match must not borrow another game's cover.
	none, err := s.CoverURLs(context.Background(), "Hades III")
	if err != nil || len(none) != 0 {
		t.Fatalf("no exact match = %+v, %v", none, err)
	}
}

func TestCoverURLsSGDBPreferred(t *testing.T) {
	sgdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.Contains(r.URL.Path, "/search/autocomplete/"):
			w.Write([]byte(`{"success":true,"data":[{"id":7,"name":"Hades II"},{"id":8,"name":"Hades"}]}`))
		case strings.Contains(r.URL.Path, "/grids/game/8"):
			w.Write([]byte(`{"success":true,"data":[{"url":"https://cdn.sgdb/hades.png","width":600,"height":900}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer sgdb.Close()
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("Steam should not be queried when SteamGridDB has an exact cover")
	}))
	defer steam.Close()

	s := New("key123")
	s.sgdbBase = sgdb.URL
	s.steamBase = steam.URL
	urls, err := s.CoverURLs(context.Background(), "Hades")
	if err != nil || len(urls) != 1 || urls[0] != "https://cdn.sgdb/hades.png" {
		t.Fatalf("SGDB covers = %+v, %v", urls, err)
	}
}

func TestEmptyTitle(t *testing.T) {
	if _, err := New("").Search(context.Background(), "   "); err == nil {
		t.Fatal("empty title must error")
	}
}

// TestSetKeyConcurrentWithSearch drives SetKey from repeated Searches, the way
// the daemon stores a key while other RPCs search. Run with -race it fails on
// the old unsynchronised APIKey field.
func TestSetKeyConcurrentWithSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/search/autocomplete/") {
			w.Write([]byte(`{"success":true,"data":[]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	s := New("key0")
	s.sgdbBase = srv.URL
	s.steamBase = srv.URL

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					s.SetKey(fmt.Sprintf("key-%d", n))
				}
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				_, _ = s.Search(context.Background(), "Portal")
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func TestAssetCoverURLsUsesStoreBrowseAssets(t *testing.T) {
	var gotAppID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			IDs []struct {
				AppID string `json:"appid"`
			} `json:"ids"`
			DataRequest struct {
				IncludeAssets bool `json:"include_assets"`
			} `json:"data_request"`
		}
		if err := json.Unmarshal([]byte(r.URL.Query().Get("input_json")), &in); err != nil {
			t.Errorf("input_json = %v", err)
			http.Error(w, "bad input", http.StatusBadRequest)
			return
		}
		if len(in.IDs) > 0 {
			gotAppID = in.IDs[0].AppID
		}
		if !in.DataRequest.IncludeAssets {
			t.Errorf("include_assets missing in %s", r.URL.Query().Get("input_json"))
		}
		w.Write([]byte(`{"response":{"store_items":[{"id":2300120,"assets":{
			"asset_url_format":"steam/apps/2300120/${FILENAME}?t=1790864733",
			"library_capsule":"65c2/library_600x900.jpg",
			"header":"fa89/header.jpg"
		}}]}}`))
	}))
	defer srv.Close()

	s := New("")
	s.itemsBase = srv.URL
	legacy := "https://cdn.akamai.steamstatic.com/steam/apps/2300120/library_600x900.jpg"
	urls, err := s.AssetCoverURLs(context.Background(), []string{legacy})
	if err != nil {
		t.Fatal(err)
	}
	if gotAppID != "2300120" {
		t.Fatalf("requested app id = %q", gotAppID)
	}
	want := []string{
		"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/2300120/65c2/library_600x900.jpg?t=1790864733",
		"https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/2300120/fa89/header.jpg?t=1790864733",
	}
	if len(urls) != len(want) || urls[0] != want[0] || urls[1] != want[1] {
		t.Fatalf("asset urls = %q, want %q", urls, want)
	}
	// Candidates that carry no Steam app id do not trigger a request.
	none, err := s.AssetCoverURLs(context.Background(), []string{"https://example.test/cover.jpg"})
	if err != nil || len(none) != 0 {
		t.Fatalf("non-steam candidates = %q, %v", none, err)
	}
}
