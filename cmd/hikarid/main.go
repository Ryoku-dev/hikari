package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"hikari/internal/api"
	"hikari/internal/config"
	"hikari/internal/logging"
)

var (
	version = "0.10.6"
	commit  = ""
)

func versionLine() string {
	if commit == "" {
		return version
	}
	return version + " (" + shortCommit(commit) + ")"
}

func shortCommit(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func main() {
	socket := flag.String("socket", "", "socket path (default $XDG_RUNTIME_DIR/hikari.sock)")
	verbose := flag.Bool("v", false, "debug logging")
	demo := flag.Bool("demo", false, "fake in-memory library, simulated installs and launches (UI development)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("hikarid", versionLine())
		return
	}

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	paths := config.Resolve()
	ring := logging.NewRing(500)
	var sink io.Writer = io.MultiWriter(os.Stderr, ring)
	if w, err := logging.NewRotatingWriter(paths.Log, 4<<20); err == nil {
		sink = io.MultiWriter(os.Stderr, ring, w)
		defer w.Close()
	} else {
		fmt.Fprintln(os.Stderr, "hikarid: cannot open the log file:", err)
	}
	log := slog.New(slog.NewTextHandler(sink, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(log)

	path := *socket
	if path == "" {
		path = config.SocketPath()
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	d, srv, ln, err := boot(log, *demo, path)
	if err != nil {
		log.Error("hikarid cannot start", "err", err)
		os.Exit(1)
	}
	d.logRing = ring
	d.logPath = paths.Log
	d.version = version
	d.commit = commit
	d.socketPath = path
	d.stopFn = stop
	d.register(srv, ctx)

	if err := serve(ctx, log, d, srv, ln); err != nil {
		log.Error("daemon stopped", "err", err)
		os.Exit(1)
	}
}

// boot claims the single-instance socket before any slow init, then builds the
// daemon. A second hikarid fails at the claim and exits here instead of piling
// up behind the first one's startup. The returned listener holds the claim for
// the daemon's lifetime.
func boot(log *slog.Logger, demoMode bool, socket string) (*daemon, *api.Server, net.Listener, error) {
	srv := api.NewServer(log)
	ln, err := srv.Listen(socket)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := newDaemon(log, demoMode)
	if err != nil {
		_ = ln.Close()
		return nil, nil, nil, err
	}
	d.socketPath = socket
	return d, srv, ln, nil
}

// serve runs the daemon on an already claimed listener until ctx is done. The
// claim is taken in boot before any slow init, so a losing second start has
// already failed and exited before this runs.
func serve(ctx context.Context, log *slog.Logger, d *daemon, srv *api.Server, ln net.Listener) error {
	if appImagePath() != "" {
		// Copies before 0.9.2 kept an updated build under $XDG_DATA_HOME/hikari/app
		// and AppRun preferred it; a half-written one carried no window and stopped
		// the AppImage from starting. Nothing writes it now, so drop it once the
		// socket is ours (a second daemon still fails at the bind first).
		d.pruneLegacyPayload()
	}

	log.Info("hikarid starting", "version", version, "commit", commit, "socket", ln.Addr().String())
	return srv.Serve(ctx, ln)
}
