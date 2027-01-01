package umu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sync"
	"time"

	"hikari/internal/atomicfile"
)

const APIBase = "https://umu.openwinecomponents.org/umu_api.php"

const missTTL = 24 * time.Hour

func storeParam(store string) string {
	switch store {
	case "epic":
		return "egs"
	case "gog":
		return "gog"
	case "amazon":
		return "amazon"
	}
	return ""
}

type cache struct {
	IDs       map[string]string `json:"ids"`
	Misses    map[string]bool   `json:"misses"`
	MissTimes map[string]int64  `json:"miss_times,omitempty"`
}

type Resolver struct {
	path   string
	base   string
	client *http.Client
	mu     sync.Mutex
	now    func() time.Time
}

func NewResolver(cachePath string) *Resolver {
	return &Resolver{
		path:   cachePath,
		base:   APIBase,
		client: &http.Client{Timeout: 5 * time.Second},
		now:    time.Now,
	}
}

func (r *Resolver) Resolve(ctx context.Context, store, appID string) (string, error) {
	sp := storeParam(store)
	if sp == "" || appID == "" {
		return "", nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.currentTime()
	c := r.load()
	key := sp + "_" + appID
	if id, ok := c.IDs[key]; ok {
		return id, nil
	}
	if ts, ok := c.MissTimes[key]; ok && now.Sub(time.Unix(ts, 0)) < missTTL {
		return "", nil
	}

	id, err := r.query(ctx, sp, appID)
	if err != nil {
		return "", err
	}
	if id == "" {
		c.Misses[key] = true
		c.MissTimes[key] = now.Unix()
	} else {
		c.IDs[key] = id
		delete(c.Misses, key)
		delete(c.MissTimes, key)
	}
	r.save(c)
	return id, nil
}

func (r *Resolver) currentTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Resolver) query(ctx context.Context, store, appID string) (string, error) {
	url := fmt.Sprintf("%s?codename=%s&store=%s", r.base, appID, store)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("umu api status %d", resp.StatusCode)
	}
	var games []struct {
		UmuID string `json:"umu_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&games); err != nil {
		return "", err
	}
	if len(games) == 0 {
		return "", nil
	}
	return games[0].UmuID, nil
}

func (r *Resolver) load() cache {
	c := cache{IDs: map[string]string{}, Misses: map[string]bool{}, MissTimes: map[string]int64{}}
	if b, err := os.ReadFile(r.path); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	// A cache file holding an explicit null ("ids": null) unmarshals into a nil
	// map, and the next assignment would panic the daemon.
	if c.IDs == nil {
		c.IDs = map[string]string{}
	}
	if c.Misses == nil {
		c.Misses = map[string]bool{}
	}
	if c.MissTimes == nil {
		c.MissTimes = map[string]int64{}
	}
	return c
}

func (r *Resolver) save(c cache) {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return
	}
	_ = atomicfile.WriteMode(r.path, append(b, '\n'), 0o600)
}
