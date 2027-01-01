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
		if isRemoved(prog.Removed) || prog.Name == "" {
			continue
		}
		folder := resolveBottlePath(prefix, prog.Folder)
		exe := resolveBottlePath(prefix, prog.Path)
		if exe == "" && folder != "" && prog.Executable != "" {
			exe = filepath.Join(folder, prog.Executable)
		}
		if exe == "" {
			continue
		}
		g := library.Game{
			Store:         library.StoreLocal,
			ID:            "bottles-" + id,
			Title:         prog.Name,
			Installed:     true,
			InstallPath:   folder,
			Platform:      "Windows",
			Executable:    exe,
			Runner:        library.RunnerLocal,
			Source:        library.SourceScanImport,
			CanRunOffline: true,
			Metadata:      map[string]string{"wine_prefix": prefix},
		}
		if args := splitShellArgs(prog.Arguments); len(args) > 0 {
			if encoded, err := json.Marshal(args); err == nil {
				g.Metadata["args"] = string(encoded)
			}
		}
		games = append(games, g)
	}
	return games
}

func resolveBottlePath(prefix, raw string) string {
	if len(raw) >= 3 && (raw[0] == 'C' || raw[0] == 'c') && raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/') {
		rest := strings.ReplaceAll(raw[3:], "\\", "/")
		return filepath.Join(prefix, "drive_c", filepath.FromSlash(rest))
	}
	return raw
}

// splitShellArgs splits a command-line argument string respecting single and
// double quotes and backslash escapes.
func splitShellArgs(s string) []string {
	var args []string
	var cur strings.Builder
	inToken := false
	quote := rune(0)
	escaped := false

	for _, r := range s {
		if escaped {
			cur.WriteRune(r)
			inToken = true
			escaped = false
			continue
		}
		if r == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			continue
		}
		switch r {
		case '\'', '"':
			quote = r
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				args = append(args, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	if inToken {
		args = append(args, cur.String())
	}
	return args
}

func isRemoved(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s != "" && s != "false" && s != "0" && s != "no"
	case int:
		return x != 0
	case int64:
		return x != 0
	case uint64:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}
