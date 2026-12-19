package scan

import (
	"database/sql"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strconv"

	"hikari/internal/library"
)

// lutrisDBs are the native and Flatpak locations of Lutris' game database.
func lutrisDBs(home string) []string {
	return []string{
		filepath.Join(home, ".local", "share", "lutris", "pga.db"),
		filepath.Join(home, ".var", "app", "net.lutris.Lutris", "data", "lutris", "pga.db"),
	}
}

func lutrisPresent(home string) bool {
	for _, db := range lutrisDBs(home) {
		if fileExists(db) {
			return true
		}
	}
	return false
}

func (p *Provider) lutris() []library.Game {
	var games []library.Game
	for _, db := range lutrisDBs(p.home) {
		games = append(games, lutrisIn(db)...)
	}
	return games
}

// lutrisIn reads the installed games from one pga.db and hands them back to
// Lutris to launch (lutris:rungameid/<id>), so Lutris keeps owning the runner
// and the Wine prefix. Steam-runner entries are left to the Steam provider.
func lutrisIn(dbPath string) []library.Game {
	if !fileExists(dbPath) {
		return nil
	}
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.Query("SELECT id, name, slug, runner, installed FROM games WHERE installed = 1")
	if err != nil {
		return nil
	}
	defer rows.Close()

	lutrisBin := "lutris"
	if path, err := exec.LookPath("lutris"); err == nil {
		lutrisBin = path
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
		args, _ := json.Marshal([]string{"lutris:rungameid/" + strconv.Itoa(id)})
		games = append(games, library.Game{
			Store:         library.StoreLocal,
			ID:            "lutris-" + strconv.Itoa(id),
			Title:         name,
			Installed:     true,
			Platform:      "Linux",
			Executable:    lutrisBin,
			Runner:        library.RunnerLocal,
			Source:        library.SourceScanImport,
			CanRunOffline: true,
			Metadata:      map[string]string{"args": string(args), "lutris_slug": slug},
		})
	}
	return games
}
