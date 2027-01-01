package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hikari/internal/api"
	"hikari/internal/config"
	"hikari/internal/dxvk"
	"hikari/internal/engine"
	"hikari/internal/launch"
	"hikari/internal/library"
	"hikari/internal/winemgr"
)

type prefixTargetParams struct {
	Store  string `json:"store"`
	ID     string `json:"id"`
	Prefix string `json:"prefix"`
}

func (d *daemon) resolvePrefixTarget(ctx context.Context, p prefixTargetParams) (prefix string, settings config.GameSettings, wineType string, game *library.Game, err error) {
	if p.Store != "" && p.ID != "" {
		g, gErr := d.library.Get(ctx, p.Store, p.ID)
		if gErr != nil {
			return "", config.GameSettings{}, "", nil, api.Errorf(api.CodeInvalidParams, "%s", gErr)
		}
		settings = d.settingsFor(g)
		if p.Prefix != "" {
			settings.WinePrefix = expandHome(p.Prefix)
		}
		prefix = settings.WinePrefix
		if strings.EqualFold(g.Platform, "Linux") {
			return prefix, settings, launch.WineNative, &g, nil
		}
		wt, wtErr := launch.SelectWineType(settings, d.eng)
		if wtErr != nil {
			// Fall back to configured type so read-only inspect still works when wine/umu is missing.
			if settings.WineVersion.Type == "proton" {
				wt = launch.WineProtonUmu
			} else {
				wt = launch.WinePlain
			}
		}
		return prefix, settings, wt, &g, nil
	}
	if p.Prefix == "" {
		return "", config.GameSettings{}, "", nil, api.Errorf(api.CodeInvalidParams, "params must include {store, id} or {prefix}")
	}
	prefix = expandHome(p.Prefix)
	settings = launch.FactorySettings(d.settings.Defaults)
	settings.WinePrefix = prefix
	wt, wtErr := launch.SelectWineType(settings, d.eng)
	if wtErr != nil {
		if _, err := os.Stat(filepath.Join(prefix, "pfx")); err == nil {
			wt = launch.WineProtonUmu
		} else {
			wt = launch.WinePlain
		}
	}
	return prefix, settings, wt, nil, nil
}

func (d *daemon) setupWineLibEnv(settings config.GameSettings, wineType string, env map[string]string) {
	if wineType != launch.WinePlain {
		return
	}
	wineBin := settings.WineVersion.Bin
	if wineBin == "" {
		wineBin, _ = d.eng.Require(engine.Wine)
	}
	launch.SetupWineLibEnv(settings, wineType, wineBin, env)
}

func (d *daemon) guardUserRegWrite(ctx context.Context, prefix string, settings config.GameSettings) error {
	pids := launch.PrefixProcesses(prefix)
	if len(pids) == 0 {
		return nil
	}
	for _, pid := range pids {
		if !launch.IsWineInfraProcess(pid) {
			return api.Errorf(api.CodeBusy, "a process (pid %d) is running in prefix %s; stop the game before editing user.reg", pid, prefix)
		}
	}
	if err := launch.StopPrefix(ctx, d.run, d.eng, settings); err != nil {
		return api.Errorf(api.CodeBusy, "wineserver is still running in prefix %s and could not be stopped before editing user.reg: %s", prefix, err)
	}
	return nil
}

func (d *daemon) registerWine(srv *api.Server) {
	srv.Register("wine.versions", func(c context.Context, params json.RawMessage) (any, error) {
		versions, err := d.wine.List(c)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if versions == nil {
			versions = []winemgr.Version{}
		}
		return map[string]any{"versions": versions}, nil
	})
	srv.Register("wine.releases", func(c context.Context, params json.RawMessage) (any, error) {
		releases, err := d.wine.Releases(c)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if releases == nil {
			releases = []winemgr.Release{}
		}
		return map[string]any{"releases": releases}, nil
	})
	srv.Register("wine.download", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Tag string `json:"tag"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Tag == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {tag}")
		}
		job := fmt.Sprintf("wine-%d", time.Now().UnixNano())
		go func() {
			name, err := d.wine.Download(context.Background(), p.Tag, func(pr winemgr.DownloadProgress) {
				ev := map[string]any{"phase": pr.Phase, "done": pr.Done, "name": pr.Name}
				if pr.Percent != nil {
					ev["percent"] = *pr.Percent
				}
				srv.Publish("wine.progress", ev)
			})
			if err != nil {
				d.log.Error("wine download failed", "tag", p.Tag, "err", err)
				srv.Publish("wine.progress", map[string]any{"phase": "error", "done": true, "name": p.Tag, "error": err.Error()})
				return
			}
			d.log.Info("wine installed", "name", name)
		}()
		return map[string]any{"job": job, "tag": p.Tag}, nil
	})
	srv.Register("wine.remove", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Name == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {name}")
		}
		if err := d.wine.Remove(c, p.Name); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{}, nil
	})

	// ── Wine prefix management ──

	srv.Register("wine.prefix.inspect", func(c context.Context, params json.RawMessage) (any, error) {
		var p prefixTargetParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id} or {prefix}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p)
		if err != nil {
			return nil, err
		}
		return launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType), nil
	})

	srv.Register("wine.prefix.list", func(c context.Context, params json.RawMessage) (any, error) {
		type prefixEntry struct {
			launch.PrefixInfo
			Games []string `json:"games,omitempty"`
		}
		byPath := map[string]*prefixEntry{}
		games, _ := d.library.List(c, "", true)
		for _, g := range games {
			if strings.EqualFold(g.Platform, "Linux") {
				continue
			}
			s := d.settingsFor(g)
			if s.WinePrefix == "" {
				continue
			}
			clean := filepath.Clean(s.WinePrefix)
			entry, ok := byPath[clean]
			if !ok {
				wt := launch.WinePlain
				if s.WineVersion.Type == "proton" {
					wt = launch.WineProtonUmu
				}
				entry = &prefixEntry{PrefixInfo: launch.InspectPrefix(clean, s.WineVersion.Bin, wt)}
				byPath[clean] = entry
			}
			entry.Games = append(entry.Games, g.Title)
		}
		if entries, err := os.ReadDir(launch.DefaultPrefixDir()); err == nil {
			for _, e := range entries {
				if !e.IsDir() || strings.Contains(e.Name(), ".bak-") {
					continue
				}
				clean := filepath.Clean(filepath.Join(launch.DefaultPrefixDir(), e.Name()))
				if _, ok := byPath[clean]; !ok {
					byPath[clean] = &prefixEntry{PrefixInfo: launch.InspectPrefix(clean, "", launch.WinePlain)}
				}
			}
		}
		paths := make([]string, 0, len(byPath))
		for p := range byPath {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		out := make([]prefixEntry, 0, len(paths))
		for _, p := range paths {
			out = append(out, *byPath[p])
		}
		return map[string]any{"prefixes": out}, nil
	})

	srv.Register("wine.prefix.init", func(c context.Context, params json.RawMessage) (any, error) {
		var p prefixTargetParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id} or {prefix}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-init", d.paths.Home)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		d.setupWineLibEnv(settings, wineType, env)
		if err := launch.EnsurePrefix(c, d.run, d.eng, settings, wineType, env); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType), nil
	})

	srv.Register("wine.prefix.repair", func(c context.Context, params json.RawMessage) (any, error) {
		var p prefixTargetParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id} or {prefix}")
		}
		prefix, settings, wineType, g, err := d.resolvePrefixTarget(c, p)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-repair", d.paths.Home)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		d.setupWineLibEnv(settings, wineType, env)
		if err := launch.EnsurePrefix(c, d.run, d.eng, settings, wineType, env); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		launch.PrepareExtras(c, d.run, d.eng, d.tools, d.log, settings, wineType, env)
		launch.PrepareRuntimes(c, d.runtimes, d.log, settings, wineType)
		if g != nil {
			if overrides := d.modOverrides(c, *g); len(overrides) > 0 {
				if err := d.guardUserRegWrite(c, prefix, settings); err != nil {
					return nil, err
				}
				root := launch.PrefixRoot(prefix, wineType)
				_, _ = launch.SetPrefixDLLOverrides(root, overrides)
			}
		}
		return launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType), nil
	})

	srv.Register("wine.prefix.reset", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			prefixTargetParams
			NoInit bool `json:"no_init"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id} or {prefix}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p.prefixTargetParams)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		// Best-effort stop before moving the directory aside.
		_ = launch.StopPrefix(c, d.run, d.eng, settings)
		backup, err := launch.ResetPrefixBackup(prefix)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		if !p.NoInit {
			env, envErr := launch.SetupWineEnvVars(settings, wineType, "prefix-reset", d.paths.Home)
			if envErr != nil {
				if backup != "" {
					_ = launch.RestorePrefixBackup(prefix, backup)
				}
				return nil, api.Errorf(api.CodeNotAvailable, "%s", envErr)
			}
			d.setupWineLibEnv(settings, wineType, env)
			if initErr := launch.EnsurePrefix(c, d.run, d.eng, settings, wineType, env); initErr != nil {
				// Restore the backup if fresh initialization failed so nothing is lost.
				if backup != "" {
					_ = launch.RestorePrefixBackup(prefix, backup)
				}
				return nil, api.Errorf(api.CodeNotAvailable, "%s", initErr)
			}
		}
		return map[string]any{
			"prefix": prefix,
			"backup": backup,
			"info":   launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType),
		}, nil
	})

	srv.Register("wine.prefix.restore_backup", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Prefix string `json:"prefix"`
			Backup string `json:"backup"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Prefix == "" || p.Backup == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {prefix, backup}")
		}
		if err := launch.RestorePrefixBackup(expandHome(p.Prefix), expandHome(p.Backup)); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{"prefix": expandHome(p.Prefix), "restored": true}, nil
	})

	srv.Register("wine.prefix.stop", func(c context.Context, params json.RawMessage) (any, error) {
		var p prefixTargetParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store, id} or {prefix}")
		}
		_, settings, wineType, _, err := d.resolvePrefixTarget(c, p)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		if err := launch.StopPrefix(c, d.run, d.eng, settings); err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{"stopped": true, "prefix": settings.WinePrefix}, nil
	})

	srv.Register("wine.prefix.overrides", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			prefixTargetParams
			Set map[string]string `json:"set"`
		}
		if err := json.Unmarshal(params, &p); err != nil || len(p.Set) == 0 {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store+id | prefix, set: {dll: mode}}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p.prefixTargetParams)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		if err := d.guardUserRegWrite(c, prefix, settings); err != nil {
			return nil, err
		}
		root := launch.PrefixRoot(prefix, wineType)
		previous, err := launch.SetPrefixDLLOverrides(root, p.Set)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{
			"prefix":   prefix,
			"previous": previous,
			"info":     launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType),
		}, nil
	})

	srv.Register("wine.prefix.extras", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			prefixTargetParams
			Tools []string `json:"tools"`
		}
		if err := json.Unmarshal(params, &p); err != nil || len(p.Tools) == 0 {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store+id | prefix, tools: [dxvk|vkd3d|nvapi]}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p.prefixTargetParams)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		if wineType == launch.WineProtonUmu || wineType == launch.WineProtonDirect {
			return nil, api.Errorf(api.CodeUnsupported, "Proton prefixes bundle DXVK and VKD3D automatically; manual prefix extras are only for plain Wine prefixes (for NVAPI on Proton, set PROTON_ENABLE_NVAPI=1)")
		}
		for _, t := range p.Tools {
			switch strings.ToLower(t) {
			case string(dxvk.DXVK):
				settings.AutoInstallDxvk = true
			case string(dxvk.VKD3D):
				settings.AutoInstallVkd3d = true
			case string(dxvk.NVAPI), "nvapi":
				settings.AutoInstallDxvkNvapi = true
			default:
				return nil, api.Errorf(api.CodeInvalidParams, "unknown prefix tool %q (use dxvk, vkd3d, or nvapi)", t)
			}
		}
		env, err := launch.SetupWineEnvVars(settings, wineType, "prefix-extras", d.paths.Home)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		d.setupWineLibEnv(settings, wineType, env)
		launch.PrepareExtras(c, d.run, d.eng, d.tools, d.log, settings, launch.WinePlain, env)
		return launch.InspectPrefix(prefix, settings.WineVersion.Bin, wineType), nil
	})

	srv.Register("wine.prefix.winetricks", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			prefixTargetParams
			Verbs []string `json:"verbs"`
		}
		if err := json.Unmarshal(params, &p); err != nil || len(p.Verbs) == 0 {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {store+id | prefix, verbs: [...]}")
		}
		prefix, settings, wineType, _, err := d.resolvePrefixTarget(c, p.prefixTargetParams)
		if err != nil {
			return nil, err
		}
		if wineType == launch.WineNative {
			return nil, api.Errorf(api.CodeUnsupported, "this is a native Linux game and has no Wine prefix")
		}
		out, err := launch.RunWinetricks(c, d.run, d.eng, settings, wineType, p.Verbs)
		if err != nil {
			return nil, api.Errorf(api.CodeNotAvailable, "%s", err)
		}
		return map[string]any{"prefix": prefix, "verbs": p.Verbs, "output": out}, nil
	})
}
