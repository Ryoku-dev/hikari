package scan

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"os/exec"
	"path/filepath"
	"strconv"

	"hikari/internal/library"
)

type lutrisDB struct {
	path    string
	flatpak bool
}

// lutrisDBs are the native and Flatpak locations of Lutris' game database.
func lutrisDBs(home string) []lutrisDB {
	return []lutrisDB{
		{path: filepath.Join(home, ".local", "share", "lutris", "pga.db"), flatpak: false},
		{path: filepath.Join(home, ".var", "app", "net.lutris.Lutris", "data", "lutris", "pga.db"), flatpak: true},
	}
}

func lutrisPresent(home string) bool {
	for _, db := range lutrisDBs(home) {
		if fileExists(db.path) {
			return true
		}
	}
	return false
}

func (p *Provider) lutris() []library.Game {
	var games []library.Game
	for _, db := range lutrisDBs(p.home) {
		games = append(games, lutrisIn(db.path, db.flatpak)...)
	}
	return games
}

// lutrisIn reads the installed games from one pga.db and hands them back to
// Lutris to launch (lutris:rungameid/<id>), so Lutris keeps owning the runner
// and the Wine prefix. Steam-runner entries are left to the Steam provider.
func lutrisIn(dbPath string, flatpak bool) []library.Game {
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
	rows, err := db.Query("SELECT id, name, slug, runner, installed FROM games WHERE installed = 1")
	if err != nil {
		return nil
	}
	defer rows.Close()

	exe := "lutris"
	if flatpak {
		exe = "flatpak"
		if path, err := exec.LookPath("flatpak"); err == nil {
			exe = path
		}
	} else if path, err := exec.LookPath("lutris"); err == nil {
		exe = path
	}
	var games []library.Game
	for rows.Next() {
		var id int
		var name, slug, runner string
		var installed int
		if err := rows.Scan(&id, &name, &slug, &runner, &installed); err != nil {
			continue
		}
		if runner == "steam" || name == "" {
			continue
		}
		gameID := "lutris-" + strconv.Itoa(id)
		launchArgs := []string{"lutris:rungameid/" + strconv.Itoa(id)}
		if flatpak {
			gameID = "lutris-flatpak-" + strconv.Itoa(id)
			launchArgs = []string{"run", "net.lutris.Lutris", "lutris:rungameid/" + strconv.Itoa(id)}
		}
		args, _ := json.Marshal(launchArgs)
		games = append(games, library.Game{
			Store:         library.StoreLocal,
			ID:            gameID,
			Title:         name,
			Installed:     true,
			Platform:      "Linux",
			Executable:    exe,
			Runner:        library.RunnerLocal,
			Source:        library.SourceScanImport,
			CanRunOffline: true,
			Metadata:      map[string]string{"args": string(args), "lutris_slug": slug},
		})
	}
	return games
}
