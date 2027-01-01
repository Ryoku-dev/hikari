package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"hikari/internal/hubcap"
	"hikari/internal/slsteam"
)

// hubcapSteamHooks swaps the Steam process/filesystem probes for offline tests.
// production leaves them nil and slsteam does the real thing.
type hubcapSteamHooks struct {
	State               func() (running, injected bool)
	Start               func(context.Context) error
	Stop                func(context.Context) error
	FindManifest        func(appID string) (slsteam.AppManifest, error)
	ContractTarget      func() (slsteam.ContractTarget, error)
	AfterInstallCommand func(appID string) error
}

type hubcapInstallRequest struct {
	AppID        string
	Name         string
	HeaderImage  string
	ManifestSize int64
	Content      string
}

func (d *daemon) steamState() (bool, bool) {
	if f := d.hubcapSteam.State; f != nil {
		return f()
	}
	return slsteam.SteamRunning()
}

func (d *daemon) startSteam(ctx context.Context) error {
	if f := d.hubcapSteam.Start; f != nil {
		return f(ctx)
	}
	return slsteam.StartSteam(ctx)
}

func (d *daemon) stopSteam(ctx context.Context) error {
	if f := d.hubcapSteam.Stop; f != nil {
		return f(ctx)
	}
	return slsteam.StopSteam(ctx)
}

func (d *daemon) findAppManifest(appID string) (slsteam.AppManifest, error) {
	if f := d.hubcapSteam.FindManifest; f != nil {
		return f(appID)
	}
	return slsteam.FindAppManifest(appID)
}

func (d *daemon) contractTarget() (slsteam.ContractTarget, error) {
	if f := d.hubcapSteam.ContractTarget; f != nil {
		return f()
	}
	return slsteam.ActiveContractTarget()
}

// waitContractTarget waits for the injected client to open SLSsteam's API
// contract file. a just-started client can briefly look injected from the
// LD_AUDIT launcher before the real client has a watcher.
func (d *daemon) waitContractTarget(ctx context.Context, emit func(string, map[string]any)) (slsteam.ContractTarget, error) {
	if d.hubcapSteam.ContractTarget != nil {
		return d.contractTarget()
	}
	timeout := d.hubcapSteamWaitTimeout()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(d.hubcapPoll())
	defer ticker.Stop()
	announced := false
	for {
		if target, ok := slsteam.ActiveAPIContractTarget(); ok {
			return target, nil
		}
		if !announced {
			announced = true
			emit("running", map[string]any{
				"phase": "steam", "message": "Waiting for slsteam-moon API watcher",
			})
		}
		select {
		case <-ctx.Done():
			return slsteam.ContractTarget{}, ctx.Err()
		case <-deadline.C:
			return slsteam.ContractTarget{}, fmt.Errorf("timed out after %s waiting for slsteam-moon API watcher", timeout)
		case <-ticker.C:
		}
	}
}

func (d *daemon) hubcapPoll() time.Duration {
	if d.hubcapPollInterval > 0 {
		return d.hubcapPollInterval
	}
	return 1500 * time.Millisecond
}

func (d *daemon) hubcapSteamWaitTimeout() time.Duration {
	if d.hubcapSteamTimeout > 0 {
		return d.hubcapSteamTimeout
	}
	return 90 * time.Second
}

func (d *daemon) hubcapCommandRetryInterval() time.Duration {
	if d.hubcapCommandRetry > 0 {
		return d.hubcapCommandRetry
	}
	return 4 * time.Second
}

func (d *daemon) hubcapContentWaitTimeout() time.Duration {
	if d.hubcapContentTimeout > 0 {
		return d.hubcapContentTimeout
	}
	return 6 * time.Hour
}

func (d *daemon) hubcapProvisionWaitTimeout() time.Duration {
	if d.hubcapProvisionWait > 0 {
		return d.hubcapProvisionWait
	}
	return 45 * time.Second
}

func (d *daemon) hubcapNoProgressTimeout() time.Duration {
	if d.hubcapStallTimeout > 0 {
		return d.hubcapStallTimeout
	}
	return 2 * time.Minute
}

func (d *daemon) waitSteamState(ctx context.Context, what string, cond func(running, injected bool) bool) error {
	timeout := d.hubcapSteamWaitTimeout()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(d.hubcapPoll())
	defer ticker.Stop()
	for {
		running, injected := d.steamState()
		if cond(running, injected) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return fmt.Errorf("timed out after %s waiting for %s", timeout, what)
		case <-ticker.C:
		}
	}
}

// ensureFreshInjectedSteam restarts an already-injected client after new
// manifests land. hot reload picks up the .lua/keys/pins, but the content
// client only reads appinfo/depot manifests at startup — otherwise the install
// gets an empty plan ("0 mounted depots").
func (d *daemon) ensureFreshInjectedSteam(ctx context.Context, emit func(string, map[string]any)) error {
	running, injected := d.steamState()
	if running && injected {
		emit("running", map[string]any{
			"phase": "steam", "message": "Restarting Steam to load the published manifest",
		})
		if err := d.stopSteam(ctx); err != nil {
			return fmt.Errorf("stop Steam: %w", err)
		}
		if err := d.waitSteamState(ctx, "Steam to stop", func(running, _ bool) bool {
			return !running
		}); err != nil {
			return err
		}
	}
	return d.ensureInjectedSteam(ctx, emit)
}

// ensureInjectedSteam makes sure Steam is running under slsteam-moon. an
// un-injected client gets stopped first: only the wrapper loads SLSsteam.so
// and watches the API contract.
func (d *daemon) ensureInjectedSteam(ctx context.Context, emit func(string, map[string]any)) error {
	running, injected := d.steamState()
	if running && injected {
		return nil
	}
	if running {
		emit("running", map[string]any{
			"phase": "steam", "message": "Restarting Steam through slsteam-moon",
		})
		if err := d.stopSteam(ctx); err != nil {
			return fmt.Errorf("stop Steam: %w", err)
		}
		if err := d.waitSteamState(ctx, "Steam to stop", func(running, _ bool) bool {
			return !running
		}); err != nil {
			return err
		}
	}
	emit("running", map[string]any{
		"phase": "steam", "message": "Starting Steam through slsteam-moon",
	})
	if err := d.startSteam(ctx); err != nil {
		return err
	}
	return d.waitSteamState(ctx, "slsteam-moon to inject into Steam", func(running, injected bool) bool {
		return running && injected
	})
}

func steamPhaseMessage(m slsteam.AppManifest) string {
	switch {
	case m.ContentReady():
		return "Content ready"
	case m.StateFlags&slsteam.StateUpdatePaused != 0:
		return "Steam paused the download"
	case m.StateFlags&(slsteam.StateUpdateRunning|slsteam.StateUpdateStarted) != 0:
		return "Steam is downloading content"
	case m.StateFlags&slsteam.StateFilesMissing != 0:
		return "Steam reported missing content files"
	case m.StateFlags&slsteam.StateUninstalling != 0:
		return "Steam is removing previous content"
	default:
		return "Waiting for Steam to start the download"
	}
}

// manifestWaitingForInstall: an appmanifest with no depots/content yet (fresh
// or left over from a failed run) still wants the install command. an active
// download or ready app does not.
func manifestWaitingForInstall(m slsteam.AppManifest) bool {
	if m.ContentReady() || len(m.InstalledDepots) > 0 || m.SizeOnDisk > 0 || m.BytesDownloaded > 0 {
		return false
	}
	return m.StateFlags&(slsteam.StateUpdateRunning|slsteam.StateUpdateStarted|
		slsteam.StateUpdatePaused|slsteam.StateUninstalling) == 0
}

// waitForSteamContent polls appmanifest_<appid>.acf until Steam says installed
// and the content directory actually exists.
func (d *daemon) waitForSteamContent(ctx context.Context, target slsteam.ContractTarget, appID string, emit func(string, map[string]any)) error {
	timeout := d.hubcapContentWaitTimeout()
	stallTimeout := d.hubcapNoProgressTimeout()
	started := time.Now()
	deadline := started.Add(timeout)
	noContentSince := started
	poll := d.hubcapPoll()
	retryEvery := d.hubcapCommandRetryInterval()
	lastWrite := time.Now()
	lastEmit := time.Time{}
	lastBucket := -1
	for {
		m, err := d.findAppManifest(appID)
		if err == nil {
			if m.ContentReady() {
				emit("running", map[string]any{
					"phase": "steam", "percent": 100,
					"bytes_done": m.BytesDownloaded, "bytes_total": m.BytesToDownload,
					"size_on_disk": m.SizeOnDisk, "state_flags": m.StateFlags,
					"message": "Content ready",
				})
				return nil
			}
			if manifestHasContentProgress(m) || m.StateFlags&(slsteam.StateUpdatePaused|slsteam.StateUpdateQueued) != 0 {
				noContentSince = time.Now()
			} else if time.Since(noContentSince) >= stallTimeout {
				return fmt.Errorf("Steam did not start installing app %s: no content progress after %s (the app manifest is missing depots/content; Steam may have rejected its configuration)",
					appID, stallTimeout)
			}
			if manifestWaitingForInstall(m) && time.Since(lastWrite) >= retryEvery {
				_ = slsteam.WriteInstallFor(target, appID)
				lastWrite = time.Now()
			}
			pct := m.Percent()
			bucket := int(pct)
			if lastEmit.IsZero() || bucket != lastBucket || time.Since(lastEmit) >= 2*time.Second {
				lastEmit = time.Now()
				lastBucket = bucket
				emit("running", map[string]any{
					"phase": "steam", "percent": pct,
					"bytes_done": m.BytesDownloaded, "bytes_total": m.BytesToDownload,
					"size_on_disk": m.SizeOnDisk, "state_flags": m.StateFlags,
					"message": steamPhaseMessage(m),
				})
			}
		} else if errors.Is(err, slsteam.ErrAppManifestNotFound) {
			if time.Since(noContentSince) >= stallTimeout {
				return fmt.Errorf("Steam did not start installing app %s: no app manifest or content progress after %s (Steam may have rejected its configuration)",
					appID, stallTimeout)
			}
			// watcher may still be starting up; rewrite so inotify fires again.
			if time.Since(lastWrite) >= retryEvery {
				_ = slsteam.WriteInstallFor(target, appID)
				lastWrite = time.Now()
			}
			if lastEmit.IsZero() || time.Since(lastEmit) >= 2*time.Second {
				lastEmit = time.Now()
				emit("running", map[string]any{
					"phase": "steam", "percent": 0,
					"message": "Waiting for Steam to start the download",
				})
			}
		} else {
			return err
		}

		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("timed out after %s waiting for Steam to install app %s", timeout, appID)
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func manifestHasContentProgress(m slsteam.AppManifest) bool {
	return len(m.InstalledDepots) > 0 || m.SizeOnDisk > 0 || m.BytesDownloaded > 0 || m.BytesStaged > 0
}

func (d *daemon) requestSteamInstall(target slsteam.ContractTarget, appID string) error {
	if _, err := slsteam.PrepareContractFor(target); err != nil {
		return fmt.Errorf("prepare slsteam-moon API contract: %w", err)
	}
	// blank first: a stale line from an earlier run must not replay as this one
	if err := slsteam.ClearContractFor(target); err != nil {
		return fmt.Errorf("clear slsteam-moon API contract: %w", err)
	}
	if err := slsteam.WriteInstallFor(target, appID); err != nil {
		return fmt.Errorf("request Steam install: %w", err)
	}
	if f := d.hubcapSteam.AfterInstallCommand; f != nil {
		if err := f(appID); err != nil {
			_ = slsteam.ClearContractFor(target)
			return err
		}
	}
	return nil
}

// waitForAppInfoProvision waits for slsteam-moon to fetch/validate the app's
// PICS wire buffer, then splices it into the v42 shard.
func (d *daemon) waitForAppInfoProvision(ctx context.Context, target slsteam.ContractTarget, appID string, emit func(string, map[string]any)) error {
	timeout := d.hubcapProvisionWaitTimeout()
	deadline := time.Now().Add(timeout)
	poll := d.hubcapPoll()
	retryEvery := d.hubcapCommandRetryInterval()
	lastWrite := time.Now()
	lastEmit := time.Time{}
	var lastErr error
	for {
		res, err := slsteam.ProvisionAppInfoFromCache(appID)
		if err == nil {
			if res.Layout != "sharded" {
				return fmt.Errorf("Steam switched to the legacy appinfo layout while installing app %s", appID)
			}
			emit("running", map[string]any{
				"phase": "appinfo", "percent": 100,
				"message": "Prepared Steam app metadata",
			})
			return nil
		}
		if !errors.Is(err, slsteam.ErrAppInfoCacheMissing) && !errors.Is(err, slsteam.ErrAppInfoCacheInvalid) {
			return fmt.Errorf("prepare Steam appinfo for app %s: %w", appID, err)
		}
		lastErr = err
		if time.Since(lastWrite) >= retryEvery {
			_ = slsteam.WriteInstallFor(target, appID)
			lastWrite = time.Now()
		}
		if lastEmit.IsZero() || time.Since(lastEmit) >= 2*time.Second {
			lastEmit = time.Now()
			emit("running", map[string]any{
				"phase": "appinfo", "percent": 0,
				"message": "Waiting for slsteam-moon to provision Steam app metadata",
			})
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !time.Now().Before(deadline) {
			if lastErr == nil {
				lastErr = slsteam.ErrAppInfoCacheMissing
			}
			return fmt.Errorf("timed out after %s waiting for slsteam-moon to provision appinfo for app %s: %v",
				timeout, appID, lastErr)
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// prepareShardedAppInfo readies the v42 appinfo entry if possible before Steam
// starts. ready=false means slsteam-moon still needs a provisioning pass.
func (d *daemon) prepareShardedAppInfo(appID string) (sharded bool, ready bool, err error) {
	sharded, err = slsteam.AppInfoUsesShards()
	if err != nil || !sharded {
		return sharded, true, err
	}
	present, err := slsteam.HasShardedAppInfo(appID)
	if err != nil {
		return true, false, fmt.Errorf("read Steam appinfo shard: %w", err)
	}
	if present {
		// refresh from the cache pair if valid; a missing/invalid pair leaves
		// Steam's existing shard entry alone.
		if _, err := slsteam.ProvisionAppInfoFromCache(appID); err != nil &&
			!errors.Is(err, slsteam.ErrAppInfoCacheMissing) && !errors.Is(err, slsteam.ErrAppInfoCacheInvalid) {
			return true, false, fmt.Errorf("prepare Steam appinfo: %w", err)
		}
		return true, true, nil
	}
	if _, err := slsteam.ProvisionAppInfoFromCache(appID); err == nil {
		return true, true, nil
	} else if !errors.Is(err, slsteam.ErrAppInfoCacheMissing) && !errors.Is(err, slsteam.ErrAppInfoCacheInvalid) {
		return true, false, fmt.Errorf("prepare Steam appinfo: %w", err)
	}
	return true, false, nil
}

// installHubcap: bootstrap slsteam-moon, publish+pin the manifests, enable the
// API contract, get Steam running injected, ask it to install, and wait until
// the content is on disk. caller registers the library entry only on nil.
//
// v42 Steam builds need a targeted slsteam-moon provisioning pass for new
// apps first: the install command makes slsteam-moon fetch PICS and write its
// picsbuffer pair, then Hikari translates that into the app's shard and
// restarts Steam so the real install plan sees the depots.
func (d *daemon) installHubcap(ctx context.Context, cl *hubcap.Client, req hubcapInstallRequest, emit func(string, map[string]any)) (hubcap.InstallResult, error) {
	var result hubcap.InstallResult
	if _, err := d.ensureSlsteam(ctx, func(line string) {
		if len(line) > 300 {
			line = line[:300]
		}
		emit("running", map[string]any{"phase": "setup", "message": line})
	}); err != nil {
		return result, slsteamFailure(err)
	}

	last := time.Time{}
	result, err := hubcap.Install(ctx, cl, req.AppID, hubcap.InstallOptions{
		Content: req.Content,
		OnBytes: func(done, total int64) {
			if time.Since(last) < 250*time.Millisecond {
				return
			}
			last = time.Now()
			pct := 0.0
			if total > 0 {
				pct = float64(done) * 100 / float64(total)
			}
			emit("running", map[string]any{
				"phase": "download", "percent": pct,
				"bytes_done": done, "bytes_total": total,
			})
		},
	})
	if err != nil {
		return result, err
	}
	emit("running", map[string]any{
		"phase": "manifest", "percent": 100,
		"manifest_count": result.ManifestCount,
		"message":        fmt.Sprintf("Published %d depot manifest(s)", result.ManifestCount),
	})

	if _, err := slsteam.EnableAPI(); err != nil {
		return result, fmt.Errorf("enable slsteam-moon API: %w", err)
	}
	sharded, appInfoReady, err := d.prepareShardedAppInfo(req.AppID)
	if err != nil {
		return result, err
	}

	if sharded && !appInfoReady {
		// first pass: get slsteam-moon to fetch PICS and write its cache pair.
		// Hikari then publishes that into the shard before restarting Steam for
		// the real install.
		if err := d.ensureFreshInjectedSteam(ctx, emit); err != nil {
			return result, err
		}
		target, err := d.waitContractTarget(ctx, emit)
		if err != nil {
			return result, fmt.Errorf("resolve slsteam-moon API contract: %w", err)
		}
		if err := d.requestSteamInstall(target, req.AppID); err != nil {
			return result, err
		}
		provisionErr := d.waitForAppInfoProvision(ctx, target, req.AppID, emit)
		_ = slsteam.ClearContractFor(target)
		if provisionErr != nil {
			return result, provisionErr
		}
	}

	// restart an already-injected client after publishing: Steam only reads
	// appinfo/depot metadata at startup, so the old process sees an empty plan.
	if err := d.ensureFreshInjectedSteam(ctx, emit); err != nil {
		return result, err
	}
	// resolve the contract inside the injected client's namespace: pressure-
	// vessel gives Steam a private /run tmpfs the host can't reach.
	target, err := d.waitContractTarget(ctx, emit)
	if err != nil {
		return result, fmt.Errorf("resolve slsteam-moon API contract: %w", err)
	}
	if err := d.requestSteamInstall(target, req.AppID); err != nil {
		return result, err
	}
	defer func() { _ = slsteam.ClearContractFor(target) }()
	if err := d.waitForSteamContent(ctx, target, req.AppID, emit); err != nil {
		return result, err
	}
	return result, nil
}
