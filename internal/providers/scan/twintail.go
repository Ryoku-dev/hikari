package scan

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"hikari/internal/library"

	_ "modernc.org/sqlite"
)

// twintailDataDirs are the native and Flatpak app-data folders of the TwinTail
// launcher. Each holds a storage.db with the install records.
func twintailDataDirs(home string) []string {
	return []string{
		filepath.Join(home, ".local", "share", "twintaillauncher"),
		filepath.Join(home, ".var", "app", "app.twintaillauncher.ttl", "data", "twintaillauncher"),
	}
}

func twintailPresent(home string) bool {
	for _, dir := range twintailDataDirs(home) {
		if fileExists(filepath.Join(dir, "storage.db")) {
			return true
		}
	}
	return false
}

func (p *Provider) twintail() []library.Game {
	var games []library.Game
	for _, dir := range twintailDataDirs(p.home) {
		games = append(games, twintailIn(dir)...)
	}
	return games
}

// twintailIn reads one TwinTail data dir. The install table names the game
// folder and the runner prefix; the exe file name lives in the game manifest,
// so join install -> manifest -> manifests/<repo>/<file>.
func twintailIn(dir string) []library.Game {
	dbPath := filepath.Join(dir, "storage.db")
	if !fileExists(dbPath) {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil
	}
	defer db.Close()

	exeByFile := twintailManifestExes(dir)
	fileByID := map[string]string{}
	if rows, err := db.Query("SELECT id, filename FROM manifest"); err == nil {
		for rows.Next() {
			var id, filename string
			if rows.Scan(&id, &filename) == nil {
				fileByID[id] = filename
			}
		}
		rows.Close()
	}

	rows, err := db.Query("SELECT id, manifest_id, name, directory, runner_prefix_path, version, steam_imported FROM install")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var games []library.Game
	for rows.Next() {
		var id, manifestID, name, directory, prefix, version string
		var steamImported bool
		if err := rows.Scan(&id, &manifestID, &name, &directory, &prefix, &version, &steamImported); err != nil {
			continue
		}
		// A Steam-imported install is already a Steam game; do not list it twice.
		if steamImported || directory == "" {
			continue
		}
		exe := exeByFile[fileByID[manifestID]]
		if exe == "" {
			continue
		}
		g := library.Game{
			Store:       library.StoreLocal,
			ID:          "twintail-" + id,
			Title:       name,
			Installed:   true,
			InstallPath: directory,
			Platform:    "Windows",
			Version:     version,
			Executable:  filepath.Join(directory, exe),
			Runner:      library.RunnerLocal,
			Source:      library.SourceScanImport,
		}
		if prefix != "" {
			g.Metadata = map[string]string{"wine_prefix": filepath.Join(prefix, "pfx")}
		}
		games = append(games, g)
	}
	return games
}

// twintailManifestExes maps a manifest file name to its game exe, read from the
// manifests/<repo>/<file>.json tree. A broken manifest is skipped on its own.
func twintailManifestExes(dir string) map[string]string {
	out := map[string]string{}
	matches, _ := filepath.Glob(filepath.Join(dir, "manifests", "*", "*.json"))
	for _, path := range matches {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var manifest struct {
			Paths struct {
				ExeFilename string `json:"exe_filename"`
			} `json:"paths"`
		}
		if json.Unmarshal(b, &manifest) != nil || manifest.Paths.ExeFilename == "" {
			continue
		}
		out[filepath.Base(path)] = strings.TrimSpace(manifest.Paths.ExeFilename)
	}
	return out
}
