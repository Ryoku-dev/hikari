package scan

import (
	"database/sql"
	"encoding/json"
	"net/url"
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

type twintailManifestRef struct {
	repo     string
	filename string
}

// twintailIn reads one TwinTail data dir. The install table names the game
// folder and the runner prefix; the exe file name lives in the game manifest,
// so join install -> manifest -> manifests/<repo>/<file>.
func twintailIn(dir string) []library.Game {
	dbPath := filepath.Join(dir, "storage.db")
	if !fileExists(dbPath) {
		return nil
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil
	}
	uri := (&url.URL{Scheme: "file", Path: absPath, RawQuery: "mode=ro"}).String()
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil
	}
	defer db.Close()

	exeByRepoFile, exesByBase := twintailManifestExes(dir)
	refByID := map[string]twintailManifestRef{}
	if rows, err := db.Query("SELECT id, repository_id, filename FROM manifest"); err == nil {
		for rows.Next() {
			var id, repo, filename string
			if rows.Scan(&id, &repo, &filename) == nil {
				refByID[id] = twintailManifestRef{repo: repo, filename: filename}
			}
		}
		rows.Close()
	} else if rows, err := db.Query("SELECT id, filename FROM manifest"); err == nil {
		for rows.Next() {
			var id, filename string
			if rows.Scan(&id, &filename) == nil {
				refByID[id] = twintailManifestRef{filename: filename}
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
		ref := refByID[manifestID]
		exe := ""
		if ref.repo != "" {
			exe = exeByRepoFile[ref.repo+"/"+ref.filename]
		}
		if exe == "" {
			exe = pickTwinTailExe(directory, exesByBase[ref.filename])
		}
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
			pfxDir := filepath.Join(prefix, "pfx")
			if dirExists(pfxDir) || !dirExists(filepath.Join(prefix, "drive_c")) {
				prefix = pfxDir
			}
			g.Metadata = map[string]string{"wine_prefix": prefix}
		}
		games = append(games, g)
	}
	return games
}

// twintailManifestExes maps manifests/<repo>/<file>.json to its game exe,
// keyed by both "<repo>/<file>" and basename candidates so two repos shipping
// the same filename do not overwrite each other.
func twintailManifestExes(dir string) (byRepoFile map[string]string, byBase map[string][]string) {
	byRepoFile = map[string]string{}
	byBase = map[string][]string{}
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
		exe := strings.TrimSpace(manifest.Paths.ExeFilename)
		base := filepath.Base(path)
		repo := filepath.Base(filepath.Dir(path))
		byRepoFile[repo+"/"+base] = exe
		byBase[base] = append(byBase[base], exe)
	}
	return byRepoFile, byBase
}

func pickTwinTailExe(dir string, candidates []string) string {
	switch len(candidates) {
	case 0:
		return ""
	case 1:
		return candidates[0]
	default:
		for _, exe := range candidates {
			if fileExists(filepath.Join(dir, exe)) {
				return exe
			}
		}
		return candidates[0]
	}
}
