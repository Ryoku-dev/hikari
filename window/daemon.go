package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"hikari/internal/api"
)

// The window talks to hikarid over the unix socket. Each call dials its own
// connection so concurrent RPCs never share a read loop; one held connection
// carries the event subscription. The daemon runs jobs as itself, not per
// connection, so a call's connection closing changes nothing server-side.

// socketPath mirrors internal/config.SocketPath.
func socketPath() string {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "hikari.sock")
}

type link struct {
	socket   string
	emit     func(name string, value any)
	mu       sync.Mutex
	starting bool        // a start attempt is in flight
	child    *os.Process // the daemon we spawned, while it is alive
}

func newLink() *link { return &link{socket: socketPath(), emit: emitEvent} }

// call runs one RPC. When the daemon is absent it asks for a start and
// retries briefly. A positive timeout raises the reply deadline above the
// 30 s default, for calls that wait for a person.
func (l *link) call(method string, params json.RawMessage, timeout time.Duration) (json.RawMessage, error) {
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	var lastErr error
	for attempt := range 8 {
		if attempt > 0 {
			time.Sleep(400 * time.Millisecond)
		}
		c, err := api.Dial(l.socket)
		if err != nil {
			lastErr = err
			l.ensureDaemon()
			continue
		}
		var out json.RawMessage
		if timeout > 0 {
			err = c.CallTimeout(method, params, &out, timeout)
		} else {
			err = c.Call(method, params, &out)
		}
		c.Close()
		if err != nil {
			return nil, err
		}
		if len(out) == 0 {
			out = json.RawMessage("null")
		}
		return out, nil
	}
	return nil, fmt.Errorf("hikarid is not answering: %w", lastErr)
}

// pump holds the event subscription and forwards every event to QML, with
// daemon.state marking the connection for the frame.
func (l *link) pump(ctx context.Context) {
	for ctx.Err() == nil {
		c, err := api.Dial(l.socket)
		if err == nil {
			err = c.Subscribe()
		}
		if err != nil {
			l.emit("daemon.state", map[string]any{"state": "offline", "error": err.Error()})
			l.ensureDaemon()
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
			}
			continue
		}
		l.emit("daemon.state", map[string]any{"state": "live"})
		c.OnEvent = func(name string, params json.RawMessage) { l.emit(name, params) }
		// AwaitEvent with a name no daemon sends pumps every event to
		// OnEvent. The short deadline lets the loop see ctx cancellation
		// soon after the window closes; a timeout is not a disconnect.
		for ctx.Err() == nil {
			_, err := c.AwaitEvent("", 500*time.Millisecond)
			if err == nil {
				continue
			}
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				continue
			}
			break
		}
		c.Close()
		if ctx.Err() == nil {
			l.emit("daemon.state", map[string]any{"state": "offline", "error": "the daemon connection closed"})
		}
	}
}

func (l *link) ensureDaemon() {
	l.mu.Lock()
	if l.starting || l.child != nil {
		l.mu.Unlock()
		return
	}
	l.starting = true
	l.mu.Unlock()
	go func() {
		proc, err := startDaemon()
		l.mu.Lock()
		l.starting = false
		if err == nil {
			l.child = proc
		}
		l.mu.Unlock()
		if err != nil {
			log.Printf("hikari: cannot start hikarid: %v", err)
			return
		}
		if proc == nil {
			return
		}
		// Wait reaps the daemon and tells us when it exits; only then may a
		// later retry start another. The daemon outlives the window, so if the
		// window exits first the child is reparented and reaped by init.
		_, _ = proc.Wait()
		l.mu.Lock()
		l.child = nil
		l.mu.Unlock()
	}()
}

// startDaemon looks for a daemon in order: inside an AppImage the stable
// runtime copy wins, then a daemon beside this binary (a build tree), then
// the user service, then whatever is on PATH.
func startDaemon() (*os.Process, error) {
	if os.Getenv("APPIMAGE") != "" {
		if bin, dir, ok := runtimeDaemon(); ok {
			return spawnRuntime(bin, dir)
		}
	}
	if self, err := os.Executable(); err == nil {
		sibling := filepath.Join(filepath.Dir(self), "hikarid")
		if info, statErr := os.Stat(sibling); statErr == nil && !info.IsDir() {
			return spawn(sibling)
		}
	}
	if err := exec.Command("systemctl", "--user", "start", "hikarid").Run(); err == nil {
		// The service manager owns this daemon, not us: there is no child to
		// wait on, and a repeated start is idempotent.
		return nil, nil
	}
	path, err := exec.LookPath("hikarid")
	if err != nil {
		return nil, fmt.Errorf("hikarid is not installed and the user service could not start it")
	}
	return spawn(path)
}

// runtimeDaemon locates the payload copy AppRun refreshes on every launch:
// $XDG_DATA_HOME/hikari/runtime, daemon under usr/bin.
func runtimeDaemon() (bin, dir string, ok bool) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", "", false
		}
		base = filepath.Join(home, ".local", "share")
	}
	dir = filepath.Join(base, "hikari", "runtime")
	bin = filepath.Join(dir, "usr", "bin", "hikarid")
	info, err := os.Stat(bin)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return "", "", false
	}
	return bin, dir, true
}

// cleanDaemonEnv strips AppImage Qt/QML overrides that AppRun exports for the
// window and restores LD_LIBRARY_PATH to its pre-AppImage state so a respawned
// daemon (and any game it launches) never inherits bundled AppImage libraries.
func cleanDaemonEnv(env []string, appImageDir string) []string {
	var origLD string
	var origLDSet string
	var curLD string
	var hasCurLD bool

	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch key {
		case "QT_PLUGIN_PATH", "QML2_IMPORT_PATH", "QML_IMPORT_PATH":
			continue
		case "HIKARI_ORIG_LD_LIBRARY_PATH":
			origLD = val
			continue
		case "HIKARI_ORIG_LD_LIBRARY_PATH_SET":
			origLDSet = val
			continue
		case "LD_LIBRARY_PATH":
			curLD = val
			hasCurLD = true
			continue
		default:
			out = append(out, entry)
		}
	}

	switch origLDSet {
	case "1":
		out = append(out, "LD_LIBRARY_PATH="+origLD)
	case "0":
		// Originally unset; leave LD_LIBRARY_PATH out.
	default:
		if hasCurLD {
			appLib := ""
			if appImageDir != "" {
				appLib = filepath.Clean(filepath.Join(appImageDir, "usr", "lib"))
			}
			var kept []string
			for _, part := range strings.Split(curLD, ":") {
				if part == "" {
					continue
				}
				clean := filepath.Clean(part)
				if appLib != "" && clean == appLib {
					continue
				}
				if strings.HasPrefix(clean, "/tmp/.mount_") {
					continue
				}
				kept = append(kept, part)
			}
			if len(kept) > 0 {
				out = append(out, "LD_LIBRARY_PATH="+strings.Join(kept, ":"))
			}
		}
	}
	return out
}

func spawn(path string) (*os.Process, error) {
	cmd := exec.Command(path)
	cmd.Env = cleanDaemonEnv(os.Environ(), os.Getenv("HIKARI_APPIMAGE_DIR"))
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	// No Release: the caller waits on the process to learn when the daemon
	// exits and to reap it. Releasing here would lose that and leak a zombie.
	return cmd.Process, nil
}

// spawnRuntime starts the stable AppImage copy with its payload dir pointed
// at the copy, not at the window's mount.
func spawnRuntime(bin, dir string) (*os.Process, error) {
	cmd := exec.Command(bin)
	base := cleanDaemonEnv(os.Environ(), os.Getenv("HIKARI_APPIMAGE_DIR"))
	env := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if strings.HasPrefix(entry, "HIKARI_APPIMAGE_DIR=") {
			continue
		}
		env = append(env, entry)
	}
	cmd.Env = append(env, "HIKARI_APPIMAGE_DIR="+dir)
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}
