package artwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Candidate struct {
	ID     string  `json:"id"`
	Name   string  `json:"name"`
	Source string  `json:"source"`
	Covers []Cover `json:"covers"`
}

type Cover struct {
	URL    string `json:"url"`
	Thumb  string `json:"thumb,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}

type Searcher struct {
	mu     sync.RWMutex
	APIKey string
	client *http.Client

	sgdbBase  string
	steamBase string
}

func New(apiKey string) *Searcher {
	return &Searcher{
		APIKey:    apiKey,
		client:    &http.Client{Timeout: 15 * time.Second},
		sgdbBase:  "https://www.steamgriddb.com/api/v2",
		steamBase: "https://store.steampowered.com/api",
	}
}

// SetKey swaps the SteamGridDB key at runtime, after the UI stores one.
func (s *Searcher) SetKey(key string) {
	s.mu.Lock()
	s.APIKey = key
	s.mu.Unlock()
}

// key reads APIKey for the search path, which runs on RPC goroutines that race
// SetKey.
func (s *Searcher) key() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.APIKey
}

// Check asks SteamGridDB whether it accepts a key before we store it, so a
// mistyped key fails here instead of silently producing no covers.
func (s *Searcher) Check(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("the key is empty")
	}
	var games []sgdbGame
	if err := s.getJSON(ctx, s.sgdbBase+"/search/autocomplete/portal", key, &games); err != nil {
		return fmt.Errorf("steamgriddb rejected that key: %w", err)
	}
	return nil
}

func (s *Searcher) Search(ctx context.Context, title string) ([]Candidate, error) {
	title = trim(title)
	if title == "" {
		return nil, fmt.Errorf("a title is required")
	}
	if key := s.key(); key != "" {
		if cands, err := s.searchSGDB(ctx, title, key); err == nil && len(cands) > 0 {
			return cands, nil
		}
	}
	return s.searchSteam(ctx, title)
}

type sgdbGame struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type sgdbGrid struct {
	URL    string `json:"url"`
	Thumb  string `json:"thumb"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

func (s *Searcher) searchSGDB(ctx context.Context, title, key string) ([]Candidate, error) {
	var games []sgdbGame
	if err := s.getJSON(ctx, s.sgdbBase+"/search/autocomplete/"+url.PathEscape(title), key, &games); err != nil {
		return nil, err
	}
	if len(games) == 0 {
		return nil, nil
	}
	if len(games) > 4 {
		games = games[:4]
	}
	var out []Candidate
	for _, g := range games {
		var grids []sgdbGrid
		q := fmt.Sprintf("%s/grids/game/%d?dimensions=600x900", s.sgdbBase, g.ID)
		if err := s.getJSON(ctx, q, key, &grids); err != nil || len(grids) == 0 {
			continue
		}
		if len(grids) > 6 {
			grids = grids[:6]
		}
		c := Candidate{ID: fmt.Sprint(g.ID), Name: g.Name, Source: "steamgriddb"}
		for _, gr := range grids {
			c.Covers = append(c.Covers, Cover{URL: gr.URL, Thumb: gr.Thumb, Width: gr.Width, Height: gr.Height})
		}
		out = append(out, c)
	}
	return out, nil
}

type steamItem struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	TinyImage string `json:"tiny_image"`
}

type steamSearch struct {
	Items []steamItem `json:"items"`
}

func (s *Searcher) steamItems(ctx context.Context, title string) ([]steamItem, error) {
	q := fmt.Sprintf("%s/storesearch/?term=%s&cc=us&l=en", s.steamBase, url.QueryEscape(title))
	var res steamSearch
	if err := s.getJSON(ctx, q, "", &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

func (s *Searcher) searchSteam(ctx context.Context, title string) ([]Candidate, error) {
	items, err := s.steamItems(ctx, title)
	if err != nil {
		return nil, err
	}
	var out []Candidate
	for i, item := range items {
		if i >= 4 {
			break
		}
		cover := fmt.Sprintf("https://cdn.akamai.steamstatic.com/steam/apps/%d/header.jpg", item.ID)
		c := Candidate{ID: fmt.Sprint(item.ID), Name: item.Name, Source: "steam",
			Covers: []Cover{{URL: cover, Thumb: item.TinyImage, Width: 460, Height: 215}}}
		if item.TinyImage != "" {
			c.Covers = append(c.Covers, Cover{URL: item.TinyImage, Thumb: item.TinyImage, Width: 231, Height: 87})
		}
		out = append(out, c)
	}
	return out, nil
}

// CoverURLs finds candidate cover image URLs for a catalogue title. It uses
// SteamGridDB when a key is configured and falls back to Steam's store search
// without one. Only an exact normalized title match is accepted, so "Hades"
// never picks "Hades II"; Steam's portrait library cover is preferred with
// the landscape header as a fallback. An empty result with nil error means no
// exact match was found.
func (s *Searcher) CoverURLs(ctx context.Context, title string) ([]string, error) {
	title = trim(title)
	if title == "" {
		return nil, fmt.Errorf("a title is required")
	}
	want := normalizeTitle(title)
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	if key := s.key(); key != "" {
		if cands, err := s.searchSGDB(ctx, title, key); err == nil {
			for _, c := range cands {
				if normalizeTitle(c.Name) != want {
					continue
				}
				for _, cover := range c.Covers {
					add(cover.URL)
				}
				if len(out) > 0 {
					break
				}
			}
		}
	}
	if len(out) == 0 {
		items, err := s.steamItems(ctx, title)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if normalizeTitle(item.Name) != want {
				continue
			}
			add(fmt.Sprintf("https://cdn.akamai.steamstatic.com/steam/apps/%d/library_600x900.jpg", item.ID))
			add(fmt.Sprintf("https://cdn.akamai.steamstatic.com/steam/apps/%d/header.jpg", item.ID))
			break
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out, nil
}

// normalizeTitle folds case, accents and punctuation for exact title matching.
func normalizeTitle(s string) string {
	s = foldText(strings.ToLower(strings.TrimSpace(s)))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func foldText(s string) string {
	return strings.NewReplacer(
		"é", "e", "è", "e", "ê", "e", "ë", "e",
		"á", "a", "à", "a", "â", "a", "ä", "a",
		"í", "i", "ì", "i", "î", "i", "ï", "i",
		"ó", "o", "ò", "o", "ô", "o", "ö", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u",
		"ñ", "n", "ç", "c",
	).Replace(s)
}

func (s *Searcher) getJSON(ctx context.Context, rawURL, apiKey string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("artwork search: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if apiKey != "" {
		var wrapper struct {
			Success bool            `json:"success"`
			Data    json.RawMessage `json:"data"`
			Errors  []string        `json:"errors"`
		}
		if err := json.Unmarshal(body, &wrapper); err != nil {
			return err
		}
		if !wrapper.Success {
			return fmt.Errorf("steamgriddb: %v", wrapper.Errors)
		}
		return json.Unmarshal(wrapper.Data, out)
	}
	return json.Unmarshal(body, out)
}

func trim(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}
