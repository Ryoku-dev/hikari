package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/slsteam"
)

func (d *daemon) slsteamClient() *slsteam.Client {
	cl := slsteam.New()
	if d.slsteamManifestURL != "" {
		cl.ManifestURL = d.slsteamManifestURL
		cl.FallbackURL = ""
	}
	cl.SetupRunner = d.slsteamSetupRunner
	return cl
}

// ensureSlsteam installs slsteam-moon if it's missing. onLine gets progress
// lines for whichever event channel the caller is forwarding to.
func (d *daemon) ensureSlsteam(ctx context.Context, onLine func(string)) (slsteam.Status, error) {
	cl := d.slsteamClient()
	st, err := cl.Status(ctx)
	if err != nil {
		return st, err
	}
	if st.Installed {
		if onLine != nil {
			onLine("slsteam-moon is already installed (" + st.Version + ")")
		}
		return st, nil
	}
	key := "slsteam/install"
	if !d.beginJob(key) {
		return st, api.Errorf(api.CodeBusy, "slsteam-moon installation is already running")
	}
	defer d.endJob(key)
	return cl.Install(ctx, onLine)
}

// registerSlsteam wires the slsteam-moon bootstrap RPCs. Install pulls the
// release from the mirror manifest, checks sha256, and runs setup.sh user-local
// — no root, no LuaTools/Lumen.
func (d *daemon) registerSlsteam(srv *api.Server) {
	srv.Register("slsteam.status", func(c context.Context, params json.RawMessage) (any, error) {
		return d.slsteamClient().Status(c)
	})

	srv.Register("slsteam.install", func(c context.Context, params json.RawMessage) (any, error) {
		key := "slsteam/install"
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "slsteam-moon installation is already running")
		}
		jobCtx, cancel := context.WithCancel(d.baseCtx)
		if !d.ownJob(key, &installJob{id: fmt.Sprintf("slsteam-%d", time.Now().UnixNano()), cancel: cancel}) {
			cancel()
			return nil, api.Errorf(api.CodeBusy, "slsteam-moon installation is already running")
		}
		emit := func(state, message string, extra map[string]any) {
			ev := map[string]any{"state": state, "message": message}
			for k, v := range extra {
				ev[k] = v
			}
			srv.Publish("slsteam.progress", ev)
		}
		go func() {
			defer d.endJob(key)
			cl := d.slsteamClient()
			st, err := cl.Install(jobCtx, func(line string) {
				if len(line) > 300 {
					line = line[:300]
				}
				emit("running", line, nil)
			})
			if err != nil {
				d.log.Error("slsteam-moon install failed", "err", err)
				emit("error", err.Error(), nil)
				return
			}
			emit("done", "slsteam-moon "+st.Version+" installed", map[string]any{
				"version": st.Version, "wrapper": st.Wrapper,
			})
			srv.Publish("slsteam.changed", st)
		}()
		return map[string]any{"state": "running", "job": key}, nil
	})
}

func slsteamFailure(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "no native Steam installation") {
		return api.Errorf(api.CodeNotAvailable, "install native Steam first; slsteam-moon only works with native Steam")
	}
	return api.Errorf(api.CodeNotAvailable, "slsteam-moon setup: %s", msg)
}
