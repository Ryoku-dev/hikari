package artwork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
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
	itemsBase string
}

func New(apiKey string) *Searcher {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Cover lookups resolve a whole visible page in parallel; keep enough
	// idle connections to each host that requests reuse TLS sessions.
	transport.MaxIdleConns = 128
	transport.MaxIdleConnsPerHost = 64
	transport.MaxConnsPerHost = 96
	return &Searcher{
		APIKey:    apiKey,
		client:    &http.Client{Timeout: 15 * time.Second, Transport: transport},
		sgdbBase:  "https://www.steamgriddb.com/api/v2",
		steamBase: "https://store.steampowered.com/api",
		itemsBase: "https://api.steampowered.com/IStoreBrowseService/GetItems/v1/",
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
// without one. Steam is queried by a stripped base title first (long subtitles
// and edition suffixes make its search return nothing), and the best returned
// item must match the title exactly, differ only by edition words, or carry a
// separated subtitle (so "Hades" never picks "Hades II"). Steam's portrait
// library cover is preferred with the landscape header as a fallback. An
// empty result with nil error means no match was found.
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
		var lastErr error
		for _, query := range queryTitles(title) {
			items, err := s.steamItems(ctx, query)
			if err != nil {
				lastErr = err
				continue
			}
			lastErr = nil
			item, ok := matchSteamItem(items, title)
			if !ok {
				continue
			}
			add(fmt.Sprintf("https://cdn.akamai.steamstatic.com/steam/apps/%d/library_600x900.jpg", item.ID))
			add(fmt.Sprintf("https://cdn.akamai.steamstatic.com/steam/apps/%d/header.jpg", item.ID))
			break
		}
		if len(out) == 0 && lastErr != nil {
			return nil, lastErr
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out, nil
}

// AssetCoverURLs looks up the current CDN artwork for the Steam app named by
// one of candidates. Older apps use stable /steam/apps/<id>/ paths, but newer
// ones moved to hashed store_item_assets paths; the store browse service
// reports those, and it can resolve a title whose legacy URLs all 404.
func (s *Searcher) AssetCoverURLs(ctx context.Context, candidates []string) ([]string, error) {
	appID := ""
	for _, u := range candidates {
		if m := steamAppIDRE.FindStringSubmatch(u); len(m) == 2 {
			appID = m[1]
			break
		}
	}
	if appID == "" {
		return nil, nil
	}
	payload := struct {
		IDs []struct {
			AppID string `json:"appid"`
		} `json:"ids"`
		Context struct {
			CountryCode string `json:"country_code"`
			Language    string `json:"language"`
		} `json:"context"`
		DataRequest struct {
			IncludeAssets bool `json:"include_assets"`
		} `json:"data_request"`
	}{}
	payload.IDs = append(payload.IDs, struct {
		AppID string `json:"appid"`
	}{AppID: appID})
	payload.Context.CountryCode = "US"
	payload.Context.Language = "english"
	payload.DataRequest.IncludeAssets = true
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var res struct {
		Response struct {
			StoreItems []struct {
				Assets struct {
					Format           string `json:"asset_url_format"`
					LibraryCapsule   string `json:"library_capsule"`
					LibraryCapsule2x string `json:"library_capsule_2x"`
					Header           string `json:"header"`
					Header2x         string `json:"header_2x"`
				} `json:"assets"`
			} `json:"store_items"`
		} `json:"response"`
	}
	if err := s.getJSON(ctx, s.itemsBase+"?input_json="+url.QueryEscape(string(body)), "", &res); err != nil {
		return nil, err
	}
	if len(res.Response.StoreItems) == 0 {
		return nil, nil
	}
	var out []string
	seen := map[string]bool{}
	a := res.Response.StoreItems[0].Assets
	for _, file := range []string{a.LibraryCapsule, a.LibraryCapsule2x, a.Header, a.Header2x} {
		u := steamAssetURL(a.Format, file)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out, nil
}

var steamAppIDRE = regexp.MustCompile(`/steam/apps/(\d+)/`)

func steamAssetURL(format, file string) string {
	if format == "" || file == "" {
		return ""
	}
	if strings.HasPrefix(file, "http://") || strings.HasPrefix(file, "https://") {
		return file
	}
	u := strings.Replace(format, "${FILENAME}", file, 1)
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return u
	}
	return "https://shared.akamai.steamstatic.com/store_item_assets/" + strings.TrimPrefix(u, "/")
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
