package scan

import (
	"encoding/json"
	"os"
	"path/filepath"

	"hikari/internal/library"
)

// legendary reads a standalone legendary install (~/.config/legendary), the
// Epic CLI some people use without Heroic. installed.json holds the installed
// games; metadata/<app>.json holds their titles.
func (p *Provider) legendary() []library.Game {
	return legendaryIn(filepath.Join(p.home, ".config", "legendary"))
}

func legendaryIn(root string) []library.Game {
	b, err := os.ReadFile(filepath.Join(root, "installed.json"))
	if err != nil {
		return nil
	}
	var installed map[string]struct {
		InstallPath string `json:"install_path"`
		Executable  string `json:"executable"`
		Version     string `json:"version"`
		Platform    string `json:"platform"`
	}
	if json.Unmarshal(b, &installed) != nil {
		return nil
	}
	var games []library.Game
	for app, meta := range installed {
		title := app
		isDLC := false
		if mb, err := os.ReadFile(filepath.Join(root, "metadata", app+".json")); err == nil {
			var mf struct {
				Metadata struct {
					Title        string `json:"title"`
					MainGameItem *struct {
						ReleaseInfo []struct {
							Platform []string `json:"platform"`
						} `json:"releaseInfo"`
					} `json:"mainGameItem"`
				} `json:"metadata"`
			}
			if json.Unmarshal(mb, &mf) == nil {
				if mf.Metadata.Title != "" {
					title = mf.Metadata.Title
				}
				isDLC = mf.Metadata.MainGameItem != nil
			}
		}
		if isDLC {
			continue
		}
		games = append(games, library.Game{
			Store:       library.StoreEpic,
			ID:          app,
			Title:       title,
			Installed:   true,
			InstallPath: meta.InstallPath,
			Platform:    meta.Platform,
			Version:     meta.Version,
			Executable:  meta.Executable,
			Runner:      library.RunnerLegendary,
			Source:      library.SourceScanImport,
			Metadata:    map[string]string{"engine_config_dir": root},
		})
	}
	return games
}
