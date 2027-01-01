package main

import (
	"context"
	"encoding/json"

	"hikari/internal/api"
	"hikari/internal/config"
	"hikari/internal/providers/scan"
)

// sourceEnabled reads a source toggle from the current settings. The Settings
// row can flip a toggle while requests are reading it, so the read is locked.
func (d *daemon) sourceEnabled(source string) bool {
	d.scanMu.Lock()
	defer d.scanMu.Unlock()
	switch source {
	case scan.SourceSteam:
		return d.settings.Scan.Steam
	case scan.SourceHeroic:
		return d.settings.Library.ImportHeroic
	case scan.SourceLegendary:
		return d.settings.Scan.Legendary
	case scan.SourceTwinTail:
		return d.settings.Scan.TwinTail
	case scan.SourceLutris:
		return d.settings.Scan.Lutris
	case scan.SourceBottles:
		return d.settings.Scan.Bottles
	case "hubcap":
		return d.settings.Scan.Hubcap
	}
	return true
}

// setSource flips one source toggle and persists it. The providers read the
// live settings on their next List, so no rebuild is needed. Hold scanMu
// across SaveSettings so concurrent toggles cannot overwrite each other out
// of order.
func (d *daemon) setSource(source string, enabled bool) error {
	d.scanMu.Lock()
	defer d.scanMu.Unlock()
	switch source {
	case scan.SourceSteam:
		d.settings.Scan.Steam = enabled
	case scan.SourceHeroic:
		d.settings.Library.ImportHeroic = enabled
	case scan.SourceLegendary:
		d.settings.Scan.Legendary = enabled
	case scan.SourceTwinTail:
		d.settings.Scan.TwinTail = enabled
	case scan.SourceLutris:
		d.settings.Scan.Lutris = enabled
	case scan.SourceBottles:
		d.settings.Scan.Bottles = enabled
	case "hubcap":
		d.settings.Scan.Hubcap = enabled
	default:
		return api.Errorf(api.CodeInvalidParams, "unknown source %q", source)
	}
	return config.SaveSettings(d.paths, d.settings)
}

func (d *daemon) registerScan(srv *api.Server) {
	srv.Register("scan.sources", func(c context.Context, params json.RawMessage) (any, error) {
		return map[string]any{
			"sources": d.scan.Sources(),
			"hubcap":  d.sourceEnabled("hubcap"),
		}, nil
	})
	srv.Register("scan.set", func(c context.Context, params json.RawMessage) (any, error) {
		var p struct {
			Source  string `json:"source"`
			Enabled bool   `json:"enabled"`
		}
		if err := json.Unmarshal(params, &p); err != nil || p.Source == "" {
			return nil, api.Errorf(api.CodeInvalidParams, "params must be {source, enabled}")
		}
		if err := d.setSource(p.Source, p.Enabled); err != nil {
			return nil, err
		}
		srv.Publish("library.changed", map[string]any{"store": ""})
		return map[string]any{"source": p.Source, "enabled": p.Enabled}, nil
	})
}
