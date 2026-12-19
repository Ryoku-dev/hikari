package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"hikari/internal/library"

	"gopkg.in/yaml.v3"
)

// bottlesRoots are the native and Flatpak folders that hold one directory per
// bottle, each with a bottle.yml.
func bottlesRoots(home string) []string {
	return []string{
		filepath.Join(home, ".local", "share", "bottles", "bottles"),
		filepath.Join(home, ".var", "app", "com.usebottles.bottles", "data", "bottles", "bottles"),
	}
}

func bottlesPresent(home string) bool {
	for _, root := range bottlesRoots(home) {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "bottle.yml"))
		if len(matches) > 0 {
			return true
		}
	}
	return false
}

func (p *Provider) bottles() []library.Game {
	var games []library.Game
	for _, root := range bottlesRoots(p.home) {
		matches, _ := filepath.Glob(filepath.Join(root, "*", "bottle.yml"))
		for _, path := range matches {
			games = append(games, bottlesIn(path)...)
		}
	}
	return games
}

type bottleConfig struct {
	Name             string `yaml:"Name"`
	ExternalPrograms map[string]struct {
		Name       string `yaml:"name"`
		Executable string `yaml:"executable"`
		Folder     string `yaml:"folder"`
		Path       string `yaml:"path"`
		Arguments  string `yaml:"arguments"`
		Removed    any    `yaml:"removed"`
	} `yaml:"External_Programs"`
}

// bottlesIn reads one bottle.yml. The bottle directory is the Wine prefix;
// each external program becomes a local game with its exe and that prefix.
func bottlesIn(path string) []library.Game {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var cfg bottleConfig
	if yaml.Unmarshal(b, &cfg) != nil {
		return nil
	}
	prefix := filepath.Dir(path)
	var games []library.Game
	for id, prog := range cfg.ExternalPrograms {
		if prog.Removed != nil || prog.Name == "" {
			continue
		}
		exe := prog.Path
		if exe == "" && prog.Folder != "" && prog.Executable != "" {
			exe = filepath.Join(prog.Folder, prog.Executable)
		}
		if exe == "" {
			continue
		}
		g := library.Game{
			Store:         library.StoreLocal,
			ID:            "bottles-" + id,
			Title:         prog.Name,
			Installed:     true,
			InstallPath:   prog.Folder,
			Platform:      "Windows",
			Executable:    exe,
			Runner:        library.RunnerLocal,
			Source:        library.SourceScanImport,
			CanRunOffline: true,
			Metadata:      map[string]string{"wine_prefix": prefix},
		}
		if args := strings.Fields(prog.Arguments); len(args) > 0 {
			if encoded, err := json.Marshal(args); err == nil {
				g.Metadata["args"] = string(encoded)
			}
		}
		games = append(games, g)
	}
	return games
}
