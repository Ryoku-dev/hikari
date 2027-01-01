// Package sources implements Hydra-style external download sources: a user
// adds the URL of a JSON catalog, Hikari fetches it, and the games inside it
// can be searched and downloaded (magnet via aria2c/transmission-remote, or
// direct hoster links over HTTP), auto-extracted, and registered in the local
// library.
package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"hikari/internal/atomicfile"
)

// maxManifestBytes bounds how large a fetched catalog JSON may be. A var so
// tests can shrink it cheaply.
var maxManifestBytes int64 = 64 << 20

// Source is one external catalog the user added.
type Source struct {
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Added     time.Time `json:"added"`
	GameCount int       `json:"game_count,omitempty"`
}

// DownloadOption is one way to get a game: a magnet link or one or more
// hoster URLs. For HydraLinks catalogs one option is one repack/release, so
// Title carries the original catalog title and the tail metadata (size,
// upload date, source) lets several sources be shown together like Hydra's
// download-options list.
type DownloadOption struct {
	Name               string     `json:"name,omitempty"`
	Title              string     `json:"title,omitempty"`
	Size               string     `json:"size,omitempty"`
	URIs               []string   `json:"uris"`
	URIGroups          [][]string `json:"uri_groups,omitempty"`
	Mirrors            []Mirror   `json:"mirrors,omitempty"`
	UploadDate         string     `json:"upload_date,omitempty"`
	Source             string     `json:"source,omitempty"`
	SourceURL          string     `json:"source_url,omitempty"`
	SourceGameID       string     `json:"source_game_id,omitempty"`
	OptionIndex        int        `json:"option_index,omitempty"`
	FilePassword       string     `json:"filePassword,omitempty"`
	DefaultCommandArgs string     `json:"defaultCommandArgs,omitempty"`
	Tags               []string   `json:"tags,omitempty"`
	Shop               string     `json:"shop,omitempty"`
	ObjectID           string     `json:"objectId,omitempty"`
}

// Game is one entry of a catalog.
type Game struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Description string           `json:"description,omitempty"`
	Cover       string           `json:"cover,omitempty"`
	Options     []DownloadOption `json:"download_options"`
}

// Manifest is a fetched catalog. The wire format is lenient: a bare array of
// games, {"games": [...]}, {"sources": [{"name":..., "url":..., "games":[...]}]},
// or the HydraLinks shape {"name":..., "downloads":[{"title","uris",...}]}.
type Manifest struct {
	Name  string `json:"name,omitempty"`
	Games []Game `json:"games"`
}

// Store holds the user's sources and their cached manifests.
type Store struct {
	path       string // sources.json
	cache      string // directory holding one cached manifest per source
	coversPath string // source-covers.json, resolved cover URLs by game id

	mu           sync.Mutex
	list         []Source
	catalog      []Game
	catalogSums  []OptionSummary
	catalogIndex map[string]int
	catalogReady bool
	catalogGen   uint64
	covers       map[string]coverEntry
	coversLoaded bool
}

// coverEntry is one resolved cover URL and when it was checked. A negative
// entry (empty URL) is retried after coverNegativeTTL so one transient search
// miss or rate limit never hides a game's cover forever.
type coverEntry struct {
	URL     string    `json:"url,omitempty"`
	Checked time.Time `json:"checked,omitempty"`
}

const coverNegativeTTL = 24 * time.Hour

func NewStore(configDir, dataDir string) *Store {
	return &Store{
		path:       filepath.Join(configDir, "sources.json"),
		cache:      filepath.Join(dataDir, "sources-cache"),
		coversPath: filepath.Join(dataDir, "source-covers.json"),
	}
}

// Load reads sources.json; a missing file is an empty list, a corrupt one is
// an error.
func (s *Store) Load() error {
	data, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []Source
	if err := json.Unmarshal(data, &list); err != nil {
		return fmt.Errorf("%s is corrupt: %w", s.path, err)
	}
	// The game count is not persisted with the source; refresh it from the
	// cached manifest so a restarted daemon still reports it.
	for i := range list {
		if mf, ok := s.Cached(list[i]); ok {
			list[i].GameCount = len(mf.Games)
		}
	}
	s.mu.Lock()
	s.list = list
	s.invalidateLocked()
	s.mu.Unlock()
	return nil
}

func (s *Store) save() error {
	s.mu.Lock()
	data, err := json.MarshalIndent(s.list, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, data)
}

// invalidateLocked drops the merged catalogue cache. The caller holds s.mu.
func (s *Store) invalidateLocked() {
	s.catalog = nil
	s.catalogSums = nil
	s.catalogIndex = nil
	s.catalogReady = false
	s.catalogGen++
}

// loadCoversLocked reads the resolved cover cache once. The caller holds s.mu.
// Older files stored a bare URL string per id; those still load.
func (s *Store) loadCoversLocked() {
	if s.coversLoaded {
		return
	}
	s.coversLoaded = true
	s.covers = map[string]coverEntry{}
	data, err := os.ReadFile(s.coversPath)
	if err != nil {
		return
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(data, &raw) != nil || raw == nil {
		return
	}
	for id, value := range raw {
		var url string
		if json.Unmarshal(value, &url) == nil {
			s.covers[id] = coverEntry{URL: url}
			continue
		}
		var entry coverEntry
		if json.Unmarshal(value, &entry) == nil {
			s.covers[id] = entry
		}
	}
}

// Cover returns the cached cover URL for a catalogue game and whether a
// lookup has already been recorded. A recorded empty string is a negative
// result: no cover matched, so the UI does not ask again.
func (s *Store) Cover(id string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadCoversLocked()
	entry, ok := s.covers[id]
	if !ok {
		return "", false
	}
	if entry.URL != "" {
		return entry.URL, true
	}
	// Old files had no timestamp; treat those empty entries as stale so they
	// get retried after an upgrade.
	if !entry.Checked.IsZero() && time.Since(entry.Checked) < coverNegativeTTL {
		return "", true
	}
	return "", false
}

// SetCover records the resolved cover URL for a catalogue game; an empty URL
// records that no cover was found. It also updates the cached catalogue entry
// so later page reads show the cover immediately.
func (s *Store) SetCover(id, coverURL string) error {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadCoversLocked()
	if old, ok := s.covers[id]; ok && old.URL == coverURL {
		if coverURL != "" || (!old.Checked.IsZero() && time.Since(old.Checked) < coverNegativeTTL) {
			return nil
		}
	}
	s.covers[id] = coverEntry{URL: coverURL, Checked: time.Now().UTC()}
	if s.catalogReady {
		if idx, ok := s.catalogIndex[id]; ok && coverURL != "" {
			s.catalog[idx].Cover = coverURL
		}
	}
	data, err := json.MarshalIndent(s.covers, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.coversPath, data)
}

// List returns the sources, oldest first.
func (s *Store) List() []Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Source, len(s.list))
	copy(out, s.list)
	return out
}

// Get finds a source by URL or name.
func (s *Store) Get(nameOrURL string) (Source, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, src := range s.list {
		if src.URL == nameOrURL || strings.EqualFold(src.Name, nameOrURL) {
			return src, true
		}
	}
	return Source{}, false
}

// Add registers a new source. The URL must be http(s) or a local path; an
// identical URL is rejected.
func (s *Store) Add(name, rawURL string) (Source, error) {
	loc, err := validateLocation(rawURL)
	if err != nil {
		return Source{}, err
	}
	s.mu.Lock()
	for _, src := range s.list {
		if src.URL == loc {
			s.mu.Unlock()
			return Source{}, fmt.Errorf("source %q already added", loc)
		}
	}
	src := Source{Name: strings.TrimSpace(name), URL: loc, Added: time.Now().UTC()}
	if src.Name == "" {
		src.Name = fallbackName(loc)
	}
	list := make([]Source, len(s.list)+1)
	copy(list, s.list)
	list[len(s.list)] = src
	if err := writeList(s.path, list); err != nil {
		s.mu.Unlock()
		return Source{}, err
	}
	s.list = list
	s.invalidateLocked()
	s.mu.Unlock()
	return src, nil
}

// Remove deletes a source by URL or name and drops its cached manifest.
func (s *Store) Remove(nameOrURL string) error {
	s.mu.Lock()
	idx := -1
	for i, src := range s.list {
		if src.URL == nameOrURL || strings.EqualFold(src.Name, nameOrURL) {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return fmt.Errorf("no source %q", nameOrURL)
	}
	src := s.list[idx]
	list := make([]Source, 0, len(s.list)-1)
	list = append(list, s.list[:idx]...)
	list = append(list, s.list[idx+1:]...)
	if err := writeList(s.path, list); err != nil {
		s.mu.Unlock()
		return err
	}
	s.list = list
	s.invalidateLocked()
	s.mu.Unlock()
	_ = os.Remove(s.cachePath(src))
	return nil
}

func writeList(path string, list []Source) error {
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, data)
}

var trackingParams = map[string]bool{
	"fbclid":  true,
	"gclid":   true,
	"si":      true,
	"ref":     true,
	"ref_src": true,
}

func isTrackingParam(name string) bool {
	lower := strings.ToLower(name)
	return trackingParams[lower] || strings.HasPrefix(lower, "utm_")
}

func validateLocation(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("url must not be empty")
	}
	if strings.HasPrefix(raw, "~/") || raw == "~" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("cannot expand home directory for %q: %w", raw, err)
		}
		if raw == "~" {
			raw = home
		} else {
			raw = filepath.Join(home, raw[2:])
		}
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "file://") {
		loc := raw
		if strings.HasPrefix(loc, "file://") {
			u, err := url.Parse(loc)
			if err != nil {
				return "", fmt.Errorf("bad file url %q: %w", raw, err)
			}
			loc = u.Path
		}
		if _, err := os.Stat(loc); err != nil {
			return "", fmt.Errorf("file %q not found", loc)
		}
		return filepath.Clean(loc), nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%q is not an http(s) url or local file", raw)
	}
	// Match Hydra's download_sources/fetch.rs URL normalization.
	host := strings.TrimSuffix(u.Host, ".")
	u.Host = host
	u.Fragment = ""
	if u.RawQuery != "" {
		q := u.Query()
		changed := false
		for k := range q {
			if isTrackingParam(k) {
				q.Del(k)
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	if strings.EqualFold(u.Hostname(), "github.com") {
		parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 4)
		if len(parts) == 4 && (parts[2] == "raw" || parts[2] == "blob") && parts[3] != "" {
			u.Host = "raw.githubusercontent.com"
			u.Path = "/" + parts[0] + "/" + parts[1] + "/" + parts[3]
		}
	}
	if u.Path != "/" {
		u.Path = strings.TrimRight(u.Path, "/")
	}
	return u.String(), nil
}

func fallbackName(loc string) string {
	base := filepath.Base(loc)
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		base = base[:i]
	}
	if base == "" || base == "." || base == "/" {
		return "source"
	}
	return base
}

func (s *Store) cachePath(src Source) string {
	h := fmt.Sprintf("%d", len(src.URL))
	sum := fnv64(src.URL)
	return filepath.Join(s.cache, fmt.Sprintf("%s-%x.json", h, sum))
}

func fnv64(v string) uint64 {
	sum := uint64(1469598103934665603)
	for i := 0; i < len(v); i++ {
		sum ^= uint64(v[i])
		sum *= 1099511628211
	}
	return sum
}

// Fetch downloads (or reads locally) a source's manifest and caches it.
// When the source was auto-named from its URL and the catalog carries its own
// name (HydraLinks' "SteamRip", for example), that catalog name is adopted.
func (s *Store) Fetch(ctx context.Context, src Source) (Manifest, error) {
	mf, err := FetchManifest(ctx, src.URL)
	if err != nil {
		return Manifest{}, err
	}
	s.mu.Lock()
	name := src.Name
	idx := -1
	for i := range s.list {
		if s.list[i].URL == src.URL {
			idx = i
			break
		}
	}
	var updatedSource Source
	if idx >= 0 {
		cur := s.list[idx]
		autoNamed := cur.Name == "" || cur.Name == fallbackName(cur.URL)
		if autoNamed && strings.TrimSpace(mf.Name) != "" {
			cur.Name = strings.TrimSpace(mf.Name)
		}
		if cur.Name == "" {
			cur.Name = fallbackName(cur.URL)
		}
		cur.GameCount = len(mf.Games)
		name = cur.Name
		updatedSource = cur
	}
	s.mu.Unlock()
	if name != "" {
		mf.Name = name
	}

	// Write manifest cache file BEFORE invalidating the in-memory catalog so
	// concurrent readers never observe an empty cache during a refresh.
	if err := os.MkdirAll(s.cache, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("creating source cache dir: %w", err)
	}
	data, err := json.Marshal(mf)
	if err != nil {
		return Manifest{}, fmt.Errorf("marshaling source manifest: %w", err)
	}
	if err := atomicfile.Write(s.cachePath(src), data); err != nil {
		return Manifest{}, fmt.Errorf("writing source cache: %w", err)
	}

	s.mu.Lock()
	idx = -1
	for i := range s.list {
		if s.list[i].URL == src.URL {
			idx = i
			break
		}
	}
	var list []Source
	if idx >= 0 {
		s.list[idx] = updatedSource
		list = make([]Source, len(s.list))
		copy(list, s.list)
		s.invalidateLocked()
	}
	s.mu.Unlock()
	if idx >= 0 {
		if err := writeList(s.path, list); err != nil {
			return mf, fmt.Errorf("writing sources list: %w", err)
		}
	}
	return mf, nil
}

// Cached loads the last good manifest for a source without hitting the network.
func (s *Store) Cached(src Source) (Manifest, bool) {
	data, err := os.ReadFile(s.cachePath(src))
	if err != nil {
		return Manifest{}, false
	}
	var mf Manifest
	if json.Unmarshal(data, &mf) != nil {
		return Manifest{}, false
	}
	return mf, true
}

// Catalog merges the cached games from every source into one catalogue, the
// way Hydra exposes every source's releases for a game as its download
// options. Games with the same normalized title become one entry and keep
// every source's options together (newest upload first).
func (s *Store) Catalog() []Game {
	s.mu.Lock()
	if s.catalogReady {
		out := make([]Game, len(s.catalog))
		copy(out, s.catalog)
		s.mu.Unlock()
		return out
	}
	gen := s.catalogGen
	srcs := make([]Source, len(s.list))
	copy(srcs, s.list)
	s.mu.Unlock()

	cat := buildCatalog(srcs, func(src Source) (Manifest, bool) {
		return s.Cached(src)
	})

	s.mu.Lock()
	if s.catalogGen == gen {
		s.loadCoversLocked()
		sums := make([]OptionSummary, len(cat))
		for i := range cat {
			if entry, ok := s.covers[cat[i].ID]; ok && entry.URL != "" {
				cat[i].Cover = entry.URL
			}
			sums[i] = SummarizeGame(cat[i])
		}
		s.catalog = cat
		s.catalogSums = sums
		s.catalogReady = true
		s.catalogIndex = make(map[string]int, len(cat))
		for i := range cat {
			s.catalogIndex[cat[i].ID] = i
		}
	}
	s.mu.Unlock()
	out := make([]Game, len(cat))
	copy(out, cat)
	return out
}

func (s *Store) catalogWithSummaries() ([]Game, []OptionSummary) {
	cat := s.Catalog()
	s.mu.Lock()
	var sums []OptionSummary
	if s.catalogReady && len(s.catalogSums) == len(s.catalog) && len(s.catalog) == len(cat) {
		sums = make([]OptionSummary, len(s.catalogSums))
		copy(sums, s.catalogSums)
	}
	s.mu.Unlock()
	if sums == nil {
		sums = make([]OptionSummary, len(cat))
		for i := range cat {
			sums[i] = SummarizeGame(cat[i])
		}
	}
	return cat, sums
}

// CatalogPage returns one page of the merged catalogue, optionally filtered
// to a query and/or a single source. It is what the Store tabs read: opening
// a source tab asks for its first page instead of every game at once.
func (s *Store) CatalogPage(query, sourceURL string, offset, limit int) ([]Game, int) {
	page, total, _ := s.CatalogPageFiltered(query, sourceURL, "", offset, limit)
	return page, total
}

// CatalogPageFiltered returns one page of the merged catalogue filtered by
// query, optional sourceURL, and download mode ("", "all", "auto", "torrent",
// "direct", "browser"), along with mode counts across the query+source scope.
func (s *Store) CatalogPageFiltered(query, sourceURL, mode string, offset, limit int) ([]Game, int, map[string]int) {
	cat, sums := s.catalogWithSummaries()
	q := strings.ToLower(strings.TrimSpace(query))
	mode = strings.ToLower(strings.TrimSpace(mode))
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 60
	}
	counts := map[string]int{
		"all": 0, "auto": 0, "torrent": 0, "direct": 0, "browser": 0,
	}
	page := make([]Game, 0, limit)
	total := 0
	for i, g := range cat {
		if sourceURL != "" && !gameHasSource(g, sourceURL) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(g.Title), q) &&
			!strings.Contains(strings.ToLower(g.ID), q) {
			continue
		}
		sum := sums[i]
		counts["all"]++
		if sum.AutoCount > 0 {
			counts["auto"]++
		}
		if sum.TorrentCount > 0 {
			counts["torrent"]++
		}
		if sum.DirectCount > 0 {
			counts["direct"]++
		}
		if sum.BrowserOnly {
			counts["browser"]++
		}
		if !summaryMatchesMode(sum, mode) {
			continue
		}
		if total >= offset && len(page) < limit {
			page = append(page, g)
		}
		total++
	}
	return page, total, counts
}

func gameHasSource(g Game, sourceURL string) bool {
	for _, o := range g.Options {
		if o.SourceURL == sourceURL {
			return true
		}
	}
	return false
}

// CatalogGame finds a merged catalogue game by its stable id in O(1) from
// the cached index, so opening one source title never scans the catalogue.
func (s *Store) CatalogGame(id string) (Game, bool) {
	s.mu.Lock()
	if s.catalogReady {
		if idx, ok := s.catalogIndex[id]; ok {
			g := s.catalog[idx]
			s.mu.Unlock()
			return g, true
		}
		s.mu.Unlock()
		return Game{}, false
	}
	s.mu.Unlock()
	s.Catalog()
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx, ok := s.catalogIndex[id]; ok {
		return s.catalog[idx], true
	}
	return Game{}, false
}

func buildCatalog(srcs []Source, load func(Source) (Manifest, bool)) []Game {
	merged := map[string]*Game{}
	for _, src := range srcs {
		mf, ok := load(src)
		if !ok {
			continue
		}
		for _, g := range mf.Games {
			key := titleKey(g.Title)
			if key == "" {
				if g.ID != "" {
					key = "id:" + strings.ToLower(g.ID)
				} else {
					key = fmt.Sprintf("hash:%016x", fnv64(strings.ToLower(strings.TrimSpace(g.Title))))
				}
			}
			entry, seen := merged[key]
			if !seen {
				entry = &Game{
					ID:          key,
					Title:       g.Title,
					Description: g.Description,
					Cover:       g.Cover,
				}
				merged[key] = entry
			} else {
				if entry.Description == "" {
					entry.Description = g.Description
				}
				if entry.Cover == "" {
					entry.Cover = g.Cover
				}
			}
			for i, o := range g.Options {
				opt := o
				opt.URIGroups = cleanGroups(o.URIGroups)
				opt.URIs = cleanURIs(o.URIs)
				if len(opt.URIs) == 0 {
					for _, group := range opt.URIGroups {
						opt.URIs = append(opt.URIs, group...)
					}
					opt.URIs = cleanURIs(opt.URIs)
				}
				if len(opt.URIs) == 0 {
					continue
				}
				opt.Mirrors = BuildMirrors(opt.URIs, opt.URIGroups)
				opt.Title = strings.TrimSpace(opt.Title)
				if opt.Title == "" {
					opt.Title = opt.Name
				}
				if opt.Name == "" {
					opt.Name = opt.Title
				}
				opt.Source = src.Name
				opt.SourceURL = src.URL
				opt.SourceGameID = g.ID
				opt.OptionIndex = i
				entry.Options = append(entry.Options, opt)
			}
		}
	}

	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		ti, tj := strings.ToLower(merged[keys[i]].Title), strings.ToLower(merged[keys[j]].Title)
		if ti != tj {
			return ti < tj
		}
		return keys[i] < keys[j]
	})

	used := map[string]bool{}
	out := make([]Game, 0, len(keys))
	for _, key := range keys {
		g := *merged[key]
		if len(g.Options) == 0 {
			continue
		}
		id := Slug(key)
		if id == "" {
			id = "game"
		}
		if used[id] {
			id = fmt.Sprintf("%s-%08x", id, uint32(fnv64(key)))
			for used[id] {
				id += "-2"
			}
		}
		used[id] = true
		g.ID = id
		sortOptions(g.Options)
		out = append(out, g)
	}
	return out
}

func sortOptions(opts []DownloadOption) {
	sort.SliceStable(opts, func(i, j int) bool {
		ti, oki := parseUploadDate(opts[i].UploadDate)
		tj, okj := parseUploadDate(opts[j].UploadDate)
		switch {
		case oki && okj:
			return ti.After(tj)
		case oki != okj:
			return oki
		default:
			return false
		}
	})
}

func parseUploadDate(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// FetchManifest reads a catalog from an http(s) URL or local file, tolerating
// the catalog shapes Hikari supports.
func FetchManifest(ctx context.Context, loc string) (Manifest, error) {
	var data []byte
	var err error
	if u, perr := url.Parse(loc); perr == nil && (u.Scheme == "http" || u.Scheme == "https") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, loc, nil)
		if err != nil {
			return Manifest{}, err
		}
		req.Header.Set("User-Agent", BrowserUserAgent())
		req.Header.Set("Accept", "*/*")
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			return Manifest{}, fmt.Errorf("fetching %s: %w", loc, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return Manifest{}, fmt.Errorf("fetching %s: status %d", loc, resp.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes+1))
		if err != nil {
			return Manifest{}, err
		}
		if int64(len(data)) > maxManifestBytes {
			return Manifest{}, fmt.Errorf("fetching %s: manifest exceeds %d bytes", loc, maxManifestBytes)
		}
	} else {
		f, ferr := os.Open(loc)
		if ferr != nil {
			return Manifest{}, ferr
		}
		defer f.Close()
		if st, serr := f.Stat(); serr == nil && st.Size() > maxManifestBytes {
			return Manifest{}, fmt.Errorf("reading %s: manifest exceeds %d bytes", loc, maxManifestBytes)
		}
		data, err = io.ReadAll(io.LimitReader(f, maxManifestBytes+1))
		if err != nil {
			return Manifest{}, err
		}
		if int64(len(data)) > maxManifestBytes {
			return Manifest{}, fmt.Errorf("reading %s: manifest exceeds %d bytes", loc, maxManifestBytes)
		}
	}
	return parseManifest(data)
}

type hydraDownload struct {
	Title              string     `json:"title"`
	URIs               []string   `json:"uris"`
	URIGroups          [][]string `json:"uriGroups"`
	UploadDate         string     `json:"uploadDate"`
	FileSize           string     `json:"fileSize"`
	FilePassword       string     `json:"filePassword"`
	DefaultCommandArgs string     `json:"defaultCommandArgs"`
	Tags               []string   `json:"tags"`
	Shop               string     `json:"shop"`
	ObjectID           string     `json:"objectId"`
}

func parseManifest(data []byte) (Manifest, error) {
	data = trimBOM(data)
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return Manifest{}, fmt.Errorf("manifest is empty")
	}
	// Shape 1: bare array of games.
	if trimmed[0] == '[' {
		var games []Game
		if err := json.Unmarshal(trimmed, &games); err != nil {
			return Manifest{}, fmt.Errorf("manifest: %w", err)
		}
		return Manifest{Games: normalizeGames(games)}, nil
	}
	// Shape 2: object with games, downloads (HydraLinks), or sources[].games.
	var obj struct {
		Name      string          `json:"name"`
		Games     []Game          `json:"games"`
		Downloads []hydraDownload `json:"downloads"`
		Sources   []struct {
			Name  string `json:"name"`
			Games []Game `json:"games"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(data, &obj); err != nil {
		return Manifest{}, fmt.Errorf("manifest: %w", err)
	}
	games := obj.Games
	if len(games) == 0 && len(obj.Downloads) > 0 {
		games = gamesFromHydraLinks(obj.Name, obj.Downloads)
	}
	if len(games) == 0 && len(obj.Sources) > 0 {
		for _, s := range obj.Sources {
			games = append(games, s.Games...)
		}
	}
	if len(games) == 0 {
		return Manifest{}, fmt.Errorf("manifest contains no games")
	}
	return Manifest{Name: obj.Name, Games: normalizeGames(games)}, nil
}

// gamesFromHydraLinks turns HydraLinks' flat downloads list into games:
// releases with the same normalized title are grouped as one game with one
// option per release, and titles lose their "Free Download" and version/repack
// decorations (kept on the option title) so sources can be matched together.
func gamesFromHydraLinks(catalogName string, downloads []hydraDownload) []Game {
	aggressive := strings.Contains(strings.ToLower(catalogName), "onlinefix")
	byKey := map[string]int{}
	var games []Game
	for _, dl := range downloads {
		raw := strings.TrimSpace(dl.Title)
		if raw == "" {
			continue
		}
		uris := cleanURIs(dl.URIs)
		groups := cleanGroups(dl.URIGroups)
		if len(uris) == 0 {
			for _, group := range groups {
				uris = append(uris, group...)
			}
			uris = cleanURIs(uris)
		}
		if len(uris) == 0 {
			continue
		}
		title, detail := cleanTitle(raw, aggressive)
		if title == "" {
			title = raw
		}
		key := titleKey(title)
		if key == "" {
			if s := Slug(title); s != "" {
				key = "slug:" + s
			} else {
				key = fmt.Sprintf("hash:%016x", fnv64(strings.ToLower(strings.TrimSpace(title))))
			}
		}
		idx, ok := byKey[key]
		if !ok {
			gid := Slug(key)
			if gid == "" {
				gid = "game"
			}
			games = append(games, Game{ID: gid, Title: title})
			idx = len(games) - 1
			byKey[key] = idx
		}
		opt := DownloadOption{
			Name:               detail,
			Title:              raw,
			Size:               strings.TrimSpace(dl.FileSize),
			URIs:               uris,
			URIGroups:          groups,
			Mirrors:            BuildMirrors(uris, groups),
			UploadDate:         strings.TrimSpace(dl.UploadDate),
			FilePassword:       strings.TrimSpace(dl.FilePassword),
			DefaultCommandArgs: strings.TrimSpace(dl.DefaultCommandArgs),
			Tags:               dl.Tags,
			Shop:               strings.TrimSpace(dl.Shop),
			ObjectID:           strings.TrimSpace(dl.ObjectID),
		}
		if opt.Name == "" {
			opt.Name = raw
		}
		games[idx].Options = append(games[idx].Options, opt)
	}
	for i := range games {
		sortOptions(games[i].Options)
	}
	return games
}

func cleanURIs(uris []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, u := range uris {
		u = strings.TrimSpace(html.UnescapeString(strings.TrimSpace(u)))
		if !IsValidDownloadURI(u) || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func cleanGroups(groups [][]string) [][]string {
	var out [][]string
	for _, group := range groups {
		clean := cleanURIs(group)
		if len(clean) > 0 {
			out = append(out, clean)
		}
	}
	return out
}

func trimBOM(b []byte) []byte {
	if len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF {
		return b[3:]
	}
	return b
}

func normalizeGames(games []Game) []Game {
	out := games[:0:0]
	used := map[string]int{}
	for i, g := range games {
		validOpts := make([]DownloadOption, 0, len(g.Options))
		for _, o := range g.Options {
			o.URIGroups = cleanGroups(o.URIGroups)
			o.URIs = cleanURIs(o.URIs)
			if len(o.URIs) == 0 {
				for _, grp := range o.URIGroups {
					o.URIs = append(o.URIs, grp...)
				}
				o.URIs = cleanURIs(o.URIs)
			}
			if len(o.URIs) == 0 {
				continue
			}
			o.Mirrors = BuildMirrors(o.URIs, o.URIGroups)
			validOpts = append(validOpts, o)
		}
		if len(validOpts) == 0 {
			continue
		}
		g.Options = validOpts
		if g.Title == "" {
			g.Title = g.ID
		}
		if g.ID == "" {
			g.ID = fmt.Sprintf("game-%d", i+1)
		}
		if key := strings.ToLower(g.ID); used[key] > 0 {
			g.ID = fmt.Sprintf("%s#%d", g.ID, used[key]+1)
		}
		used[strings.ToLower(g.ID)]++
		out = append(out, g)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})
	return out
}

// Search matches title and id case-insensitively; an empty query returns all.
func Search(mf Manifest, query string) []Game {
	q := strings.ToLower(strings.TrimSpace(query))
	var out []Game
	for _, g := range mf.Games {
		if q == "" || strings.Contains(strings.ToLower(g.Title), q) || strings.Contains(strings.ToLower(g.ID), q) {
			out = append(out, g)
		}
	}
	return out
}

// ---- title normalization -------------------------------------------------

var (
	freeDownloadRe = regexp.MustCompile(`(?i)\s*free\s+downl?oad\b`)
	modSuffixRe    = regexp.MustCompile(`(?i)\s*(?:Версия\s+модификации|Version\s+of\s+modification)\s*:.*$`)
	dashVersionRe  = regexp.MustCompile(`(?i)\s+[–—-]\s*(?:v(?:er(?:sion)?)?\.?\s*\d|build\b|\d+(?:\.\d+)+).*$`)
	commaVersionRe = regexp.MustCompile(`(?i),\s*(?:v(?:er(?:sion)?)?\.?\s*\d|build\b|\d+(?:\.\d+)+).*$`)
	plusTailRe     = regexp.MustCompile(`(?i)\s*\+\s*[^+&]*\b(?:dlcs?|bonuses?|soundtracks?|ost|artbooks?|crackfix|savefix|updates?|multiplayer|co-?op|content|multis?\d*|space\s+age|denuvoless|windows\s+\d+\s+fix)\b.*$`)
	ampTailRe      = regexp.MustCompile(`(?i)\s*&\s*[^&]*\b(?:soundtrack|ost|artbook|bonus)\b.*$`)
	buildSuffixRe  = regexp.MustCompile(`(?i)\s+build\s*#?\s*\d+.*$`)
	dottedTailRe   = regexp.MustCompile(`(?i)\s+\d[\w]*(?:[._][A-Za-z0-9]+)+(?:[-_][\w.]+)?$`)
	vTailRe        = regexp.MustCompile(`(?i)\s+v\d[\w.\-+]*(?:\s*\d*\s*dlcs?)?$`)
	longNumTailRe  = regexp.MustCompile(`\s+\d{3,}$`)
	editionSuffix  = regexp.MustCompile(`(?i)\s*(?:[:\-–,]\s*)?(?:(?:digital|physical|limited|collector'?s?|anniversary|game of the year|goty|year one|complete|ultimate|deluxe|definitive|gold|premium|standard|special|extended|enhanced|legacy|midnight|classic|remastered|inflation)\s+)+(?:edition|cut|collection|bundle)$`)
	parenOrBracket = regexp.MustCompile(`\s*[\(\[][^\)\]]*[\)\]]\s*`)
)

// cleanTitle splits a catalog title into the game name shown in the Store and
// the release detail shown on its download option. It understands the title
// decorations used by HydraLinks catalogs (SteamRip "Free Download"
// suffixes, DODI repack tags, FitGirl "– vX + DLCs" tails, OnlineFix build
// versions).
func cleanTitle(raw string, aggressive bool) (string, string) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, "\u00a0", " "))
	if s == "" {
		return "", ""
	}
	s = modSuffixRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)

	s, removed := stripMetaGroups(s)
	s = freeDownloadRe.ReplaceAllString(s, " ")
	detailParts := removed

	trim := func() {
		s = strings.Join(strings.Fields(s), " ")
		s = strings.TrimRight(s, " \t-–—:,;")
		s = strings.TrimLeft(s, " \t-–—:,;")
	}
	for {
		before := s
		trim()
		s = dashVersionRe.ReplaceAllString(s, "")
		s = commaVersionRe.ReplaceAllString(s, "")
		s = plusTailRe.ReplaceAllString(s, "")
		s = ampTailRe.ReplaceAllString(s, "")
		s = buildSuffixRe.ReplaceAllString(s, "")
		s = dottedTailRe.ReplaceAllString(s, "")
		s = vTailRe.ReplaceAllString(s, "")
		if aggressive {
			s = stripLongNumTail(s)
		}
		trim()
		if s == before {
			break
		}
	}
	if s == "" {
		return strings.TrimSpace(raw), ""
	}
	detail := strings.Join(strings.Fields(strings.Join(detailParts, " ")), " ")
	detail = strings.Trim(detail, " \t-–—:,;")
	if detail == "" {
		if idx := strings.Index(raw, s); idx >= 0 && idx+len(s) < len(raw) {
			tail := strings.Trim(raw[idx+len(s):], " \t-–—:,")
			tail = freeDownloadRe.ReplaceAllString(tail, " ")
			detail = strings.Join(strings.Fields(tail), " ")
		}
	}
	if detail == "" {
		detail = raw
	}
	return s, detail
}

// stripLongNumTail drops a trailing build number from OnlineFix titles
// ("63 Days 11237" -> "63 Days"). A four-digit year-looking token is kept:
// it is usually part of the title ("Cyberpunk 2077", "Battlefield 2042").
func stripLongNumTail(s string) string {
	m := longNumTailRe.FindString(s)
	if m == "" {
		return s
	}
	token := strings.TrimSpace(m)
	if len(token) == 4 {
		if n, err := strconv.Atoi(token); err == nil && n >= 1900 && n <= 2099 {
			return s
		}
	}
	return s[:len(s)-len(m)]
}

// stripMetaGroups removes bracketed groups and parenthesized release metadata
// from anywhere in a title, returning the cleaned title and the removed
// groups (in order) for the option's detail line. Brackets always go; a
// parenthesized group stays when it looks like an alternate title, as in
// "1000 Deaths (Thousand Deaths)".
func stripMetaGroups(s string) (string, []string) {
	var out strings.Builder
	var removed []string
	for i := 0; i < len(s); {
		c := s[i]
		if c == '[' || c == '(' {
			closer := byte(']')
			if c == '(' {
				closer = ')'
			}
			if end := matchingClose(s, i, c, closer); end > i {
				inner := strings.TrimSpace(s[i+1 : end])
				if c == '[' || isMetaGroup(inner) {
					removed = append(removed, strings.TrimSpace(s[i:end+1]))
					out.WriteByte(' ')
					i = end + 1
					continue
				}
			}
		}
		out.WriteByte(c)
		i++
	}
	return out.String(), removed
}

// matchingClose finds the index of the closer matching the opener at start,
// counting nested openers/closers of the same kind. It returns -1 when the
// group is unclosed.
func matchingClose(s string, start int, opener, closer byte) int {
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case opener:
			depth++
		case closer:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func isMetaGroup(inner string) bool {
	lower := strings.ToLower(strings.TrimSpace(inner))
	if lower == "" {
		return true
	}
	if strings.HasPrefix(lower, "pc ") || strings.HasPrefix(lower, "v") && len(lower) > 1 && lower[1] >= '0' && lower[1] <= '9' {
		return true
	}
	if len(lower) > 0 && lower[0] >= '0' && lower[0] <= '9' {
		return true // versions, builds, years: (v1.0), (2020), (1.0.0.13 + MULTi8)
	}
	for _, kw := range []string{
		"dlc", "bonus", "update", "repack", "recompil", "recompile", "from ",
		"fast install", "hypervisor", "denuvoless", "ryujinx", "yuzu", "emu",
		"multiplayer", "multi", "co-op", "coop", "season", "online", "crackfix",
		"savefix", "ost", "soundtrack", "artbook", "content", "version", "mod ",
		"mods", "nexus", "build", "launcher",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// titleKey is the merge key used to put the same game from several sources
// into one Store entry. It drops punctuation, edition/repack tails, parenthetical
// aliases and accents so "Hollow Knight: Silksong Free Download (v1.0)",
// "Hollow Knight: Silksong – Deluxe Edition, v1.0 + DLCs" and
// "Hollow Knight Silksong 1.0.2" meet under one title.
var parenYearRe = regexp.MustCompile(`^\(\s*((?:19|20)\d{2})\s*\)$`)

func titleKey(title string) string {
	s := strings.TrimSpace(title)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, " / "); i > 0 {
		s = s[:i]
	}
	// Preserve 4-digit release years like (2005) vs (2024) so remakes do not
	// collapse together, while dropping other parenthetical/bracketed tags.
	s = parenOrBracket.ReplaceAllStringFunc(s, func(tok string) string {
		trimmed := strings.TrimSpace(tok)
		if m := parenYearRe.FindStringSubmatch(trimmed); m != nil {
			return " " + m[1] + " "
		}
		return " "
	})
	for {
		next := strings.TrimSpace(editionSuffix.ReplaceAllString(s, ""))
		if next == s {
			break
		}
		s = next
	}
	s = strings.TrimRight(s, " \t-–—:,;")
	s = foldText(s)
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		switch {
		case r == '\'':
			// Apostrophes join letters: "Belmont's" matches "Belmonts".
			continue
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastSpace = false
		default:
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func foldText(s string) string {
	repl := strings.NewReplacer(
		"’", "'", "‘", "'", "`", "'", "´", "'",
		"–", "-", "—", "-", "‐", "-",
		"é", "e", "è", "e", "ê", "e", "ë", "e",
		"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a",
		"í", "i", "ì", "i", "î", "i", "ï", "i",
		"ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
		"ú", "u", "ù", "u", "û", "u", "ü", "u",
		"ñ", "n", "ç", "c", "ß", "ss", "æ", "ae",
		"É", "E", "È", "E", "Ê", "E", "Ë", "E",
		"Á", "A", "À", "A", "Â", "A", "Ä", "A", "Ã", "A",
		"Í", "I", "Ì", "I", "Î", "I", "Ï", "I",
		"Ó", "O", "Ò", "O", "Ô", "O", "Ö", "O", "Õ", "O",
		"Ú", "U", "Ù", "U", "Û", "U", "Ü", "U",
		"Ñ", "N", "Ç", "C",
	)
	return repl.Replace(s)
}
