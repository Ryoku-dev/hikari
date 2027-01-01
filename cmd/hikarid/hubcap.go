package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/hubcap"
	"hikari/internal/library"
	"hikari/internal/secrets"
)

// registerHubcap wires the hubcap.* RPCs. Games land in the slsteam-moon layout
// and show up in Hikari's library as Steam-run titles.
func (d *daemon) registerHubcap(srv *api.Server) {
	client := func() (*hubcap.Client, error) {
		if err := d.keyringReady(); err != nil {
			return nil, err
		}
		key, ok := d.secrets.Get(secrets.HubcapDB)
		if !ok || strings.TrimSpace(key) == "" {
			return nil, api.Errorf(api.CodeNotAvailable, "no hubcapDB key set; add it in Settings or set HIKARI_HUBCAP_KEY")
		}
		cl := hubcap.New(strings.TrimSpace(key))
		if d.hubcapBaseURL != "" {
			cl.BaseURL = d.hubcapBaseURL
		}
		return cl, nil
	}

	srv.Register("hubcap.status", func(c context.Context, params json.RawMessage) (any, error) {
		if err := d.keyringReady(); err != nil {
			return nil, err
		}
		status := d.secrets.Status(secrets.HubcapDB)
		steamRoot, steamErr := hubcap.SteamRoot()
		slsDir, slsErr := hubcap.SLSConfigDir()
		out := map[string]any{
			"configured": status.Set,
			"secret":     status,
			"installed":  len(d.hubcapRegistry.List()),
			"steam_root": steamRoot,
			"sls_dir":    slsDir,
		}
		if steamErr != nil {
			out["steam_root_error"] = steamErr.Error()
		}
		if slsErr != nil {
			out["sls_dir_error"] = slsErr.Error()
		}
		if sls, err := d.slsteamClient().Status(c); err == nil {
			out["slsteam"] = sls
		}
		return out, nil
	})

	srv.Register("hubcap.search", func(c context.Context, params json.RawMessage) (any, error) {
		cl, err := client()
		if err != nil {
			return nil, err
		}
		var p struct {
			Query        string   `json:"query"`
			SortBy       string   `json:"sort_by"`
			Offset       int      `json:"offset"`
			Limit        int      `json:"limit"`
			IncludeAdult bool     `json:"include_adult"`
			AppTypes     []string `json:"app_types"`
			AppIDs       []string `json:"app_ids"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {query?, sort_by?, offset?, limit?, app_types?, app_ids?}")
			}
		}
		if p.Offset < 0 {
			p.Offset = 0
		}
		if p.Limit <= 0 {
			p.Limit = 30
		}
		if p.Limit > 100 {
			p.Limit = 100
		}
		games, total, err := cl.Search(c, hubcap.SearchParams{
			Query:        p.Query,
			SortBy:       p.SortBy,
			Offset:       p.Offset,
			Limit:        p.Limit,
			IncludeAdult: p.IncludeAdult,
			AppTypes:     p.AppTypes,
			AppIDs:       p.AppIDs,
		})
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		type entry struct {
			hubcap.Game
			Cover     string `json:"cover"`
			Installed bool   `json:"installed"`
		}
		out := make([]entry, 0, len(games))
		for _, g := range games {
			_, installed := d.hubcapRegistry.Get(g.GameID)
			cover := d.cachedPath(g.HeaderImage)
			if cover == "" && g.HeaderImage != "" {
				d.queueHubcapCover(srv, g.GameID, g.HeaderImage)
			}
			out = append(out, entry{Game: g, Cover: cover, Installed: installed})
		}
		return map[string]any{
			"games": out, "total": total, "offset": p.Offset, "limit": p.Limit,
		}, nil
	})

	srv.Register("hubcap.contents", func(c context.Context, params json.RawMessage) (any, error) {
		cl, err := client()
		if err != nil {
			return nil, err
		}
		var p struct {
			AppID string `json:"app_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.AppID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {app_id}")
		}
		if err := hubcap.ValidateAppID(p.AppID); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		contents, err := cl.Contents(c, p.AppID)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return contents, nil
	})

	srv.Register("hubcap.install", func(c context.Context, params json.RawMessage) (any, error) {
		cl, err := client()
		if err != nil {
			return nil, err
		}
		var p struct {
			AppID        string `json:"app_id"`
			Name         string `json:"name"`
			HeaderImage  string `json:"header_image"`
			ManifestSize int64  `json:"manifest_size"`
			Content      string `json:"content"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.AppID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {app_id, name?, header_image?, manifest_size?, content?}")
		}
		if err := hubcap.ValidateAppID(p.AppID); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		if p.Content != "" && p.Content != "basegame" && p.Content != "dlc" {
			return nil, api.Errorf(api.CodeInvalidParams, "content must be basegame or dlc")
		}
		key := "hubcap/" + p.AppID
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "a download is already running for %s", p.AppID)
		}
		jobID := fmt.Sprintf("hubcap-%d", time.Now().UnixNano())
		jobCtx, cancel := context.WithCancel(d.baseCtx)
		if !d.ownJob(key, &installJob{id: jobID, cancel: cancel}) {
			cancel()
			return nil, api.Errorf(api.CodeBusy, "a download is already running for %s", p.AppID)
		}
		emit := func(state string, extra map[string]any) {
			ev := map[string]any{
				"app_id": p.AppID, "game_id": p.AppID,
				"title": p.Name, "state": state,
			}
			for k, v := range extra {
				ev[k] = v
			}
			srv.Publish("hubcap.progress", ev)
		}
		go func() {
			defer cancel()
			defer d.endJob(key)
			result, err := d.installHubcap(jobCtx, cl, hubcapInstallRequest{
				AppID:        p.AppID,
				Name:         p.Name,
				HeaderImage:  p.HeaderImage,
				ManifestSize: p.ManifestSize,
				Content:      p.Content,
			}, emit)
			if err != nil {
				if errors.Is(err, context.Canceled) {
					d.log.Info("hubcap install canceled", "app", p.AppID)
					emit("canceled", nil)
				} else {
					d.log.Error("hubcap install failed", "app", p.AppID, "err", err)
					emit("error", map[string]any{"message": err.Error()})
				}
				return
			}
			name := p.Name
			if name == "" {
				name = "App " + p.AppID
			}
			headerImage := p.HeaderImage
			manifestSize := p.ManifestSize
			pins := make(map[string]string, len(result.Depots))
			var dlcPins map[string]string
			if p.Content == "dlc" {
				dlcPins = make(map[string]string, len(result.Depots))
				if existing, ok := d.hubcapRegistry.Get(p.AppID); ok {
					for k, v := range existing.Pins {
						pins[k] = v
					}
					for k, v := range existing.DLCPins {
						dlcPins[k] = v
						pins[k] = v
					}
					if existing.Name != "" {
						name = existing.Name
					}
					if existing.HeaderImage != "" {
						headerImage = existing.HeaderImage
					}
					if existing.ManifestSize > 0 {
						manifestSize = existing.ManifestSize
					}
				}
				for k, v := range result.Depots {
					pins[k] = v
					dlcPins[k] = v
				}
			} else {
				if existing, ok := d.hubcapRegistry.Get(p.AppID); ok && len(existing.DLCPins) > 0 {
					dlcPins = make(map[string]string, len(existing.DLCPins))
					for k, v := range existing.DLCPins {
						dlcPins[k] = v
						pins[k] = v
					}
				}
				for k, v := range result.Depots {
					pins[k] = v
				}
			}
			entry := hubcap.InstalledGame{
				AppID:        p.AppID,
				Name:         name,
				HeaderImage:  headerImage,
				ManifestSize: manifestSize,
				Pins:         pins,
				DLCPins:      dlcPins,
			}
			if err := d.hubcapRegistry.Add(entry); err != nil {
				d.log.Error("could not register hubcap game", "app", p.AppID, "err", err)
			}
			emit("done", map[string]any{
				"percent": 100, "lua_path": result.LuaPath,
				"manifest_count": result.ManifestCount,
			})
			srv.Publish("library.changed", map[string]any{
				"store": library.StoreHubcap, "updated": []string{p.AppID},
			})
		}()
		return map[string]any{"job": jobID, "app_id": p.AppID, "state": "running"}, nil
	})

	// hubcap.sync hits the free contents endpoint and only reinstalls the games
	// whose depot manifest gids moved.
	srv.Register("hubcap.sync", func(c context.Context, params json.RawMessage) (any, error) {
		cl, err := client()
		if err != nil {
			return nil, err
		}
		key := "hubcap/sync"
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "a hubcapDB sync is already running")
		}
		jobCtx, cancel := context.WithCancel(d.baseCtx)
		if !d.ownJob(key, &installJob{id: fmt.Sprintf("hubcap-sync-%d", time.Now().UnixNano()), cancel: cancel}) {
			cancel()
			return nil, api.Errorf(api.CodeBusy, "a hubcapDB sync is already running")
		}
		go func() {
			defer cancel()
			defer d.endJob(key)
			checked, updated := 0, 0
			var updatedIDs []string
			canceled := false
			defer func() {
				ev := map[string]any{"checked": checked, "updated": updated}
				if canceled {
					ev["canceled"] = true
				}
				srv.Publish("hubcap.synced", ev)
				if !canceled || len(updatedIDs) > 0 {
					srv.Publish("library.changed", map[string]any{
						"store": library.StoreHubcap, "updated": updatedIDs,
					})
				}
			}()
			for _, g := range d.hubcapRegistry.List() {
				if jobCtx.Err() != nil {
					canceled = true
					return
				}
				checked++
				contents, err := cl.Contents(jobCtx, g.AppID)
				if err != nil {
					if jobCtx.Err() != nil {
						canceled = true
						return
					}
					d.log.Warn("hubcap sync: contents failed", "app", g.AppID, "err", err)
					continue
				}
				changed := len(g.Pins) == 0
				for _, m := range contents.Manifests {
					if g.Pins[m.DepotID] != m.ManifestID {
						changed = true
						break
					}
				}
				if !changed {
					continue
				}
				appKey := "hubcap/" + g.AppID
				if !d.beginJob(appKey) {
					d.log.Info("hubcap sync: skipping game with active install", "app", g.AppID)
					continue
				}
				appCtx, appCancel := context.WithCancel(jobCtx)
				if !d.ownJob(appKey, &installJob{id: fmt.Sprintf("hubcap-sync-%s-%d", g.AppID, time.Now().UnixNano()), cancel: appCancel}) {
					appCancel()
					d.endJob(appKey)
					d.log.Info("hubcap sync: skipping game with active install", "app", g.AppID)
					continue
				}
				emit := func(state string, extra map[string]any) {
					ev := map[string]any{"app_id": g.AppID, "game_id": g.AppID, "title": g.Name, "state": state}
					for k, v := range extra {
						ev[k] = v
					}
					srv.Publish("hubcap.progress", ev)
				}
				res, err := func() (hubcap.InstallResult, error) {
					defer d.endJob(appKey)
					defer appCancel()
					return d.installHubcap(appCtx, cl, hubcapInstallRequest{
						AppID:        g.AppID,
						Name:         g.Name,
						HeaderImage:  g.HeaderImage,
						ManifestSize: contents.FileSize,
					}, emit)
				}()
				if err != nil {
					if errors.Is(err, context.Canceled) {
						d.log.Info("hubcap sync: install canceled", "app", g.AppID)
						emit("canceled", map[string]any{"phase": "sync"})
						if jobCtx.Err() != nil {
							canceled = true
							return
						}
					} else {
						d.log.Warn("hubcap sync: install failed", "app", g.AppID, "err", err)
						emit("error", map[string]any{"phase": "sync", "message": err.Error()})
					}
					continue
				}
				// Preserve DLC pins alongside the freshly synced basegame pins.
				mergedPins := make(map[string]string, len(g.DLCPins)+len(res.Depots))
				for k, v := range g.DLCPins {
					mergedPins[k] = v
				}
				for k, v := range res.Depots {
					mergedPins[k] = v
				}
				g.Pins = mergedPins
				g.ManifestSize = contents.FileSize
				if err := d.hubcapRegistry.Add(g); err != nil {
					d.log.Warn("hubcap sync: registry update failed", "app", g.AppID, "err", err)
				}
				updated++
				updatedIDs = append(updatedIDs, g.AppID)
				emit("done", map[string]any{"phase": "sync", "manifest_count": res.ManifestCount})
			}
		}()
		return map[string]any{"state": "running", "job": key}, nil
	})

	srv.Register("hubcap.cancel", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			AppID string `json:"app_id"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &p); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "params must be {app_id?}")
			}
		}
		key := "hubcap/sync"
		if p.AppID != "" {
			if err := hubcap.ValidateAppID(p.AppID); err != nil {
				return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
			}
			key = "hubcap/" + p.AppID
		}
		d.jobsMu.Lock()
		job := d.jobs[key]
		var cancel context.CancelFunc
		if job != nil {
			cancel = job.cancel
		}
		d.jobsMu.Unlock()
		if job == nil {
			return nil, api.Errorf(api.CodeBusy, "no hubcap job is running for %s", key)
		}
		if cancel == nil {
			return nil, api.Errorf(api.CodeUnsupported, "the running job %s cannot be canceled", key)
		}
		cancel()
		return map[string]any{"state": "canceled", "job": key}, nil
	})

	srv.Register("hubcap.uninstall", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			AppID string `json:"app_id"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.AppID == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {app_id}")
		}
		if err := hubcap.ValidateAppID(p.AppID); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "%s", err)
		}
		key := "hubcap/" + p.AppID
		if !d.beginJob(key) {
			return nil, api.Errorf(api.CodeBusy, "an operation is already running for %s", p.AppID)
		}
		defer d.endJob(key)
		var extraPins map[string]string
		if existing, ok := d.hubcapRegistry.Get(p.AppID); ok {
			extraPins = existing.Pins
		}
		if err := hubcap.Uninstall(p.AppID, hubcap.InstallOptions{ExtraPins: extraPins}); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if err := d.hubcapRegistry.Remove(p.AppID); err != nil {
			d.log.Warn("hubcap uninstall: registry had no entry", "app", p.AppID, "err", err)
		}
		srv.Publish("library.changed", map[string]any{
			"store": library.StoreHubcap, "removed": []string{p.AppID},
		})
		return map[string]any{"removed": true}, nil
	})
}

func (d *daemon) queueHubcapCover(srv *api.Server, id, url string) {
	d.coverMu.Lock()
	if d.coverPending["hubcap:"+id] {
		d.coverMu.Unlock()
		return
	}
	d.coverPending["hubcap:"+id] = true
	d.coverMu.Unlock()
	go func() {
		defer func() {
			d.coverMu.Lock()
			delete(d.coverPending, "hubcap:"+id)
			d.coverMu.Unlock()
		}()
		select {
		case d.coverSem <- struct{}{}:
		case <-d.baseCtx.Done():
			return
		}
		defer func() { <-d.coverSem }()
		ctx, cancel := context.WithTimeout(d.baseCtx, 20*time.Second)
		defer cancel()
		path, err := d.art.Fetch(ctx, url)
		if err != nil {
			d.log.Debug("hubcap cover fetch failed", "app", id, "err", err)
			return
		}
		srv.Publish("hubcap.cover", map[string]any{"id": id, "cover": path})
	}()
}
