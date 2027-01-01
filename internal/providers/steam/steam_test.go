package steam

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hikari/internal/library"
)

func fixtureRoots(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	r1 := filepath.Join(dir, "root1")
	r2 := filepath.Join(dir, "root2")
	copyTree(t, "testdata/root1", r1)
	copyTree(t, "testdata/root2", r2)
	rewrite := func(path string) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.ReplaceAll(string(b), "REPLACED_ROOT1", r1)
		s = strings.ReplaceAll(s, "REPLACED_ROOT2", r2)
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rewrite(filepath.Join(r1, "steamapps", "libraryfolders.vdf"))
	return []string{r1}
}

func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestListAcrossLibraries(t *testing.T) {
	p := NewWithRoots(fixtureRoots(t)...)
	games, err := p.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 {
		t.Fatalf("want 2 games, got %+v", games)
	}
	var hl, sos library.Game
	for _, g := range games {
		switch g.ID {
		case "546050":
			hl = g
		case "1593500":
			sos = g
		}
	}
	if hl.Title != "Half-Life 2: Ep One" || !hl.Installed {
		t.Fatalf("installed game wrong: %+v", hl)
	}
	if hl.Store != library.StoreSteam || hl.Runner != library.RunnerSteam {
		t.Fatalf("identity wrong: %+v", hl)
	}
	if !strings.Contains(hl.InstallPath, "steamapps/common/Half-Life 2 Episode One") {
		t.Fatalf("install path: %q", hl.InstallPath)
	}
	if hl.Artwork.Square == "" || !strings.HasSuffix(hl.Artwork.Square, "librarycache/546050/library_600x900.jpg") {
		t.Fatalf("artwork: %+v", hl.Artwork)
	}
	if sos.Installed {
		t.Fatalf("downloading game must not be installed: %+v", sos)
	}
	if sos.Title != "Sea of Stars" {
		t.Fatalf("title: %q", sos.Title)
	}
}

// StateFlags is a bitmask. A game that is installed but needs an update reads
// 6 (4|2), not 4, and must still be shown as installed.
func TestStateFlagsBitmask(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  bool
	}{
		{"4", true}, {"6", true}, {"68", true}, {"1028", true},
		{"2", false}, {"0", false}, {"", false}, {"garbage", false},
	} {
		if got := stateFlagsInstalled(tc.value); got != tc.want {
			t.Errorf("StateFlags %q: got %v, want %v", tc.value, got, tc.want)
		}
	}
}

func TestManifestWithUpdateFlagsIsInstalled(t *testing.T) {
	lib := t.TempDir()
	if err := os.MkdirAll(filepath.Join(lib, "steamapps", "common", "Game"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(lib, "steamapps", "appmanifest_1.acf")
	acf := `"AppState" { "appid" "1" "name" "Game" "installdir" "Game" "StateFlags" "6" }`
	if err := os.WriteFile(manifest, []byte(acf), 0o600); err != nil {
		t.Fatal(err)
	}
	g, ok := parseManifest(manifest, lib)
	if !ok {
		t.Fatal("manifest was not parsed")
	}
	if !g.Installed {
		t.Fatalf("a game with StateFlags 6 must be installed: %+v", g)
	}
}

func TestMissingRootIsQuiet(t *testing.T) {
	p := NewWithRoots(filepath.Join(t.TempDir(), "absent"))
	games, err := p.List(context.Background())
	if err != nil || len(games) != 0 {
		t.Fatalf("absent root: %+v %v", games, err)
	}
}

func TestParseVDF(t *testing.T) {
	doc, err := parseVDF(`"root" { "k" "v" "n" { "deep" "1" } }`)
	if err != nil {
		t.Fatal(err)
	}
	if vdfString(doc, "root", "k") != "v" {
		t.Fatal("flat value")
	}
	if vdfString(doc, "root", "n", "deep") != "1" {
		t.Fatal("nested value")
	}
	if _, err := parseVDF(`"a" "b" }`); err == nil {
		t.Fatal("trailing junk must error")
	}
	if _, err := parseVDF(`{ "a" "unterminated }`); err == nil {
		t.Fatal("unterminated string must error")
	}
	doc, err = parseVDF("{ // line comment\n \"a\" bare\n}")
	if err != nil {
		t.Fatal(err)
	}
	if vdfString(doc, "a") != "bare" {
		t.Fatalf("bare value: %q", vdfString(doc, "a"))
	}
}

func TestLaunchOptionsHint(t *testing.T) {
	if got := LaunchOptions("dxgi.dll"); got != "WINEDLLOVERRIDES=dxgi=n,b %command%" {
		t.Fatalf("launch options: %q", got)
	}
	if got := LaunchOptions("winmm.dll"); got != "WINEDLLOVERRIDES=winmm=n,b %command%" {
		t.Fatalf("launch options: %q", got)
	}
	if got := LaunchOptions(""); got != "WINEDLLOVERRIDES=dxgi=n,b %command%" {
		t.Fatalf("default: %q", got)
	}
	if got := LaunchOptions("OptiScaler.asi"); got != "" {
		t.Fatalf("asi hook must not emit WINEDLLOVERRIDES: %q", got)
	}
}

func TestParseVDFBOMCommentsAndCaseInsensitiveLibraryFolders(t *testing.T) {
	raw := "\xef\xbb\xbf# top comment\n\"LibraryFolders\" {\n  // nested comment\n  \"0\" { \"path\" \"/games/lib\" }\n}"
	doc, err := parseVDF(raw)
	if err != nil {
		t.Fatalf("parseVDF failed on BOM/# comment: %v", err)
	}
	maps := vdfMaps(doc, "libraryfolders")
	if len(maps) != 1 || vdfString(maps[0], "path") != "/games/lib" {
		t.Fatalf("case-insensitive libraryfolders lookup failed: %+v", maps)
	}
}

func TestSteamArtFindsEveryCacheLayout(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "appcache", "librarycache", "5172140")
	hash := filepath.Join(app, "33ce64b175c8ac728007a4024bfca399201d5e98")
	if err := os.MkdirAll(hash, 0o755); err != nil {
		t.Fatal(err)
	}
	portrait := filepath.Join(app, "library_600x900.jpg")
	header := filepath.Join(hash, "library_header.jpg")
	for _, p := range []string{portrait, header} {
		if err := os.WriteFile(p, []byte("jpg"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	art := steamArt(root, "5172140")
	if art.Square != portrait {
		t.Errorf("Square = %q, want the flat portrait", art.Square)
	}
	if art.Cover != header {
		t.Errorf("Cover = %q, want the hashed header", art.Cover)
	}

	capsule := filepath.Join(hash, "library_capsule.jpg")
	if err := os.WriteFile(capsule, []byte("jpg"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(portrait)
	if art := steamArt(root, "5172140"); art.Square != capsule {
		t.Errorf("Square = %q, want the capsule fallback", art.Square)
	}

	art = steamArt(t.TempDir(), "999")
	if !strings.HasPrefix(art.Square, "https://cdn.akamai.steamstatic.com/steam/apps/999/") ||
		!strings.HasPrefix(art.Cover, "https://cdn.akamai.steamstatic.com/steam/apps/999/") {
		t.Errorf("no-cache art = %+v, want CDN URLs", art)
	}
}

func TestRootWithoutLibraryFoldersStillListsGames(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "steamapps", "common", "Game"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, "steamapps", "appmanifest_1.acf")
	acf := `"AppState" { "appid" "1" "name" "Game" "installdir" "Game" "StateFlags" "4" }`
	if err := os.WriteFile(manifest, []byte(acf), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := NewWithRoots(root).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].ID != "1" || !games[0].Installed {
		t.Fatalf("games = %+v, want the one installed manifest", games)
	}
}

// Proton builds, the Steam Linux Runtimes and the Steamworks redistributables
// sit in steamapps next to real games but are not games; none may be listed.
func TestSkipsProtonAndRedistributables(t *testing.T) {
	lib := t.TempDir()
	apps := filepath.Join(lib, "steamapps")
	if err := os.MkdirAll(apps, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(id, name, dir string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(apps, "common", dir), 0o755); err != nil {
			t.Fatal(err)
		}
		acf := `"AppState" { "appid" "` + id + `" "name" "` + name + `" "installdir" "` + dir + `" "StateFlags" "4" }`
		if err := os.WriteFile(filepath.Join(apps, "appmanifest_"+id+".acf"), []byte(acf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("546050", "Half-Life 2: Ep One", "HL2")
	write("1493710", "Proton Experimental", "Proton Experimental")
	write("2805730", "Proton 9.0", "Proton 9.0")
	write("1628350", "Steam Linux Runtime 3.0 (sniper)", "sniper")
	write("228980", "Steamworks Common Redistributables", "Steamworks Shared")
	write("250820", "SteamVR", "SteamVR")
	games, err := NewWithRoots(lib).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].ID != "546050" {
		t.Fatalf("games = %+v, want only the real game", games)
	}
}

func TestIsSteamTool(t *testing.T) {
	for _, tc := range []struct {
		id, name string
		want     bool
	}{
		{"228980", "Steamworks Common Redistributables", true},
		{"1493710", "Proton Experimental", true},
		{"9999999", "Proton 10.0", true},
		{"9999998", "Proton Hotfix", true},
		{"9999997", "Proton-GE", true},
		{"1628350", "Steam Linux Runtime 3.0 (sniper)", true},
		{"546050", "Half-Life 2: Ep One", false},
		{"1234", "Proxima", false},
		{"2345", "Proton Pulse", false},
		{"3456", "Proton Bus Simulator", false},
		{"4567", "Proton Wars", false},
	} {
		if got := isSteamTool(tc.id, tc.name); got != tc.want {
			t.Errorf("isSteamTool(%q,%q) = %v, want %v", tc.id, tc.name, got, tc.want)
		}
	}
}

// The same app read through two roots (a symlinked pair, or two libraryfolders
// naming one drive) must appear once.
func TestDedupesAcrossRoots(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "drive")
	apps := filepath.Join(lib, "steamapps")
	if err := os.MkdirAll(filepath.Join(apps, "common", "Game"), 0o755); err != nil {
		t.Fatal(err)
	}
	acf := `"AppState" { "appid" "7" "name" "Game" "installdir" "Game" "StateFlags" "4" }`
	if err := os.WriteFile(filepath.Join(apps, "appmanifest_7.acf"), []byte(acf), 0o600); err != nil {
		t.Fatal(err)
	}
	// A second root that is really the same drive.
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(lib, alias); err != nil {
		t.Fatal(err)
	}
	games, err := NewWithRoots(lib, alias).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].ID != "7" {
		t.Fatalf("games = %+v, want the app once", games)
	}
}

// A corrupt manifest must be skipped without hiding the good games beside it.
func TestCorruptManifestIsSkipped(t *testing.T) {
	lib := t.TempDir()
	apps := filepath.Join(lib, "steamapps")
	if err := os.MkdirAll(filepath.Join(apps, "common", "Game"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := `"AppState" { "appid" "7" "name" "Game" "installdir" "Game" "StateFlags" "4" }`
	if err := os.WriteFile(filepath.Join(apps, "appmanifest_7.acf"), []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(apps, "appmanifest_9.acf"), []byte(`"AppState" { "appid" "9" "name`), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := NewWithRoots(lib).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 1 || games[0].ID != "7" {
		t.Fatalf("games = %+v, want the good game only", games)
	}
}

func TestFoundReportsSteamOnThisPC(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	if NewWithRoots(root).Found() {
		t.Error("Found = true with no Steam root, want false")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if !NewWithRoots(root).Found() {
		t.Error("Found = false with a Steam root present, want true")
	}
}
