// Package hubcap talks to hubcapDB (hubcapmanifest.com): search the game
// library, inspect a game's depot manifests, pull the manifest ZIP.
//
// Requests need a Bearer API key. The daemon keeps it in the secrets store and
// the window reaches this package through the hubcap.* JSON-RPC namespace.
package hubcap

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is hubcapDB's public API.
const DefaultBaseURL = "https://hubcapmanifest.com"

// Client talks to the hubcapDB API.
type Client struct {
	BaseURL string
	Key     string
	HTTP    *http.Client
}

// New returns a client for the public API using key.
func New(key string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		Key:     key,
		HTTP:    &http.Client{Timeout: 10 * time.Minute},
	}
}

// Game is one entry of the hubcapDB library.
type Game struct {
	GameID            string `json:"game_id"`
	Name              string `json:"game_name"`
	HeaderImage       string `json:"header_image"`
	UploadedDate      string `json:"uploaded_date"`
	ManifestAvailable bool   `json:"manifest_available"`
	ManifestSize      int64  `json:"manifest_size"`
	ManifestUpdated   string `json:"manifest_updated"`
	AppType           string `json:"app_type"`
}

// SearchParams are the library query knobs.
type SearchParams struct {
	Query        string
	SortBy       string // name, name_desc, appid, popular, trending
	Offset       int
	Limit        int
	IncludeAdult bool
	AppTypes     []string // game, demo, mod, tool, dlc...
	IncludeDLC   bool
	AppIDs       []string // max 5000; exact lookup
}

// Search returns one page of the library plus the total match count.
func (c *Client) Search(ctx context.Context, p SearchParams) ([]Game, int, error) {
	q := url.Values{}
	// numeric queries try app_ids first — text search won't match an exact
	// id. if that finds nothing, fall back to searching it as a title.
	appIDLookup := len(p.AppIDs) == 0 && isDigits(p.Query)
	if appIDLookup {
		q.Set("app_ids", p.Query)
	} else if p.Query != "" {
		q.Set("search", p.Query)
	}
	if p.SortBy != "" {
		q.Set("sort_by", p.SortBy)
	}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}
	limit := p.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	q.Set("limit", strconv.Itoa(limit))
	if p.IncludeAdult {
		q.Set("include_adult", "true")
	}
	if p.IncludeDLC {
		q.Set("include_dlc", "true")
	}
	for _, t := range p.AppTypes {
		q.Add("app_types", t)
	}
	for _, id := range p.AppIDs {
		q.Add("app_ids", id)
	}

	var out struct {
		Status     string `json:"status"`
		TotalCount int    `json:"total_count"`
		Games      []Game `json:"games"`
		Error      string `json:"error"`
	}
	if err := c.get(ctx, "/api/v1/library?"+q.Encode(), &out); err != nil {
		return nil, 0, err
	}
	if out.Status != "success" {
		return nil, 0, fmt.Errorf("hubcap: %s", firstOf(out.Error, out.Status))
	}
	if appIDLookup && out.TotalCount == 0 {
		q.Del("app_ids")
		q.Set("search", p.Query)
		out = struct {
			Status     string `json:"status"`
			TotalCount int    `json:"total_count"`
			Games      []Game `json:"games"`
			Error      string `json:"error"`
		}{}
		if err := c.get(ctx, "/api/v1/library?"+q.Encode(), &out); err != nil {
			return nil, 0, err
		}
		if out.Status != "success" {
			return nil, 0, fmt.Errorf("hubcap: %s", firstOf(out.Error, out.Status))
		}
	}
	return out.Games, out.TotalCount, nil
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Manifest is one depot manifest of a game.
type Manifest struct {
	DepotID    string `json:"depot_id"`
	ManifestID string `json:"manifest_id"`
	Filename   string `json:"filename"`
}

// Contents describes what a game's download ZIP holds.
type Contents struct {
	AppID         string     `json:"app_id"`
	Branch        string     `json:"branch"`
	ZipExists     bool       `json:"zip_exists"`
	ManifestCount int        `json:"manifest_count"`
	Manifests     []Manifest `json:"manifests"`
	FileSize      int64      `json:"file_size"`
	LastModified  string     `json:"last_modified"`
}

// Contents lists a game's manifests. free; only Download counts against the
// daily download allowance.
func (c *Client) Contents(ctx context.Context, appID string) (*Contents, error) {
	var out Contents
	if err := c.get(ctx, "/api/v1/manifest/"+url.PathEscape(appID)+"/contents", &out); err != nil {
		return nil, err
	}
	if !out.ZipExists {
		return nil, fmt.Errorf("hubcap: app %s has no download zip", appID)
	}
	return &out, nil
}

// Download streams the game's ZIP into w. content is "basegame" or "dlc";
// onBytes gets the running count and total is the ZIP size when known.
func (c *Client) Download(ctx context.Context, appID, content string, w io.Writer, onBytes func(done int64, total int64)) error {
	u := c.BaseURL + "/api/v1/manifest/" + url.PathEscape(appID)
	if content != "" && content != "basegame" && content != "dlc" {
		return fmt.Errorf("hubcap: content must be basegame or dlc, got %q", content)
	}
	if content != "" {
		u += "?content=" + content
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}
	total := resp.ContentLength
	if total < 0 {
		total = 0
	}
	buf := make([]byte, 64*1024)
	var done int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if onBytes != nil {
				onBytes(done, total)
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func checkStatus(resp *http.Response) error {
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("hubcap: API key rejected (HTTP %d) — check your hubcapDB key", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("hubcap: rate limited (HTTP 429) — try again shortly")
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return fmt.Errorf("hubcap: HTTP %d: %s", resp.StatusCode, msg)
	}
	return nil
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return "unknown error"
}
