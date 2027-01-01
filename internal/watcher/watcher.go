package watcher

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultInterval is used when New is given a non-positive interval.
	DefaultInterval = 3 * time.Second
	// watchDepth bounds how deep a directory snapshot walks.
	watchDepth = 3
	// watchEntries bounds how many entries one snapshot records.
	watchEntries = 8192
	// maxPendingTicks caps how long debounced changes may wait during
	// continuous writes before flushing anyway.
	maxPendingTicks = 5
)

var (
	// largeDirThreshold separates small directories (scanned every tick so
	// in-place file rewrites are caught immediately) from large directories
	// like Epic's metadata/ (300-1000+ files), which check only the directory's
	// own ModTime and Size unless it changes or deepScanInterval elapses.
	largeDirThreshold = 64
	// deepScanInterval bounds how often a large directory whose own ModTime
	// and Size stayed flat gets walked to catch rare in-place rewrites.
	deepScanInterval = 60 * time.Second
)

type watchState struct {
	sig          string
	isDir        bool
	dirModTime   time.Time
	dirSize      int64
	entryCount   int
	lastDeepScan time.Time
}

type Watcher struct {
	interval time.Duration
	OnChange func(changed []string)

	mu      sync.Mutex
	targets []string
	last    map[string]watchState
}

func New(interval time.Duration, onChange func(changed []string)) *Watcher {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Watcher{
		interval: interval,
		OnChange: onChange,
		last:     map[string]watchState{},
	}
}

func (w *Watcher) Add(paths ...string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.targets = append(w.targets, paths...)
}

func (w *Watcher) Snapshot() {
	w.mu.Lock()
	targets := append([]string{}, w.targets...)
	w.mu.Unlock()

	now := time.Now()
	state := make(map[string]watchState, len(targets))
	for _, p := range targets {
		state[p] = inspectPath(p, nil, now)
	}
	w.mu.Lock()
	w.last = state
	w.mu.Unlock()
}

func (w *Watcher) Run(ctx context.Context) {
	t := time.NewTicker(w.interval)
	defer t.Stop()
	pending := map[string]struct{}{}
	pendingTicks := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			changed := w.poll()
			if len(changed) > 0 {
				for _, p := range changed {
					pending[p] = struct{}{}
				}
				pendingTicks++
				if pendingTicks < maxPendingTicks {
					continue
				}
			}
			if len(pending) == 0 {
				continue
			}
			out := make([]string, 0, len(pending))
			for p := range pending {
				out = append(out, p)
			}
			sort.Strings(out)
			clear(pending)
			pendingTicks = 0
			if w.OnChange != nil {
				w.OnChange(out)
			}
		}
	}
}

func (w *Watcher) poll() []string {
	w.mu.Lock()
	targets := append([]string{}, w.targets...)
	prev := w.last
	w.mu.Unlock()

	now := time.Now()
	var changed []string
	next := make(map[string]watchState, len(targets))
	for _, p := range targets {
		old, had := prev[p]
		var oldPtr *watchState
		if had {
			oldPtr = &old
		}
		st := inspectPath(p, oldPtr, now)
		next[p] = st
		if !had || st.sig != old.sig {
			changed = append(changed, p)
		}
	}
	w.mu.Lock()
	w.last = next
	w.mu.Unlock()
	sort.Strings(changed)
	return changed
}

// inspectPath describes a watched path well enough to notice an in-place
// rewrite while avoiding repeated full walks of large directories. A single
// file uses its mtime and size. A small directory (<= largeDirThreshold
// entries) is walked on every poll so in-place rewrites are caught immediately.
// A large directory checks its own ModTime and Size first and only re-walks
// when they move or deepScanInterval has elapsed.
func inspectPath(path string, prev *watchState, now time.Time) watchState {
	fi, err := os.Stat(path)
	if err != nil {
		return watchState{}
	}
	if !fi.IsDir() {
		return watchState{
			sig: strconv.FormatInt(fi.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(fi.Size(), 10),
		}
	}
	modTime := fi.ModTime()
	size := fi.Size()
	if prev != nil && prev.isDir && prev.entryCount > largeDirThreshold &&
		prev.dirModTime.Equal(modTime) && prev.dirSize == size &&
		now.Sub(prev.lastDeepScan) < deepScanInterval {
		return *prev
	}
	var b strings.Builder
	remaining := watchEntries
	walkState(&b, path, "", 0, &remaining)
	return watchState{
		sig:          b.String(),
		isDir:        true,
		dirModTime:   modTime,
		dirSize:      size,
		entryCount:   watchEntries - remaining,
		lastDeepScan: now,
	}
}

func walkState(b *strings.Builder, root, rel string, depth int, remaining *int) {
	if *remaining <= 0 || depth > watchDepth {
		return
	}
	entries, err := os.ReadDir(filepath.Join(root, rel))
	if err != nil {
		return
	}
	for _, e := range entries {
		if *remaining <= 0 {
			return
		}
		*remaining--
		name := filepath.Join(rel, e.Name())
		info, err := e.Info()
		if err != nil {
			continue
		}
		b.WriteString(name)
		b.WriteByte('\t')
		b.WriteString(strconv.FormatInt(info.ModTime().UnixNano(), 10))
		b.WriteByte('\n')
		if e.IsDir() {
			walkState(b, root, name, depth+1, remaining)
		}
	}
}
