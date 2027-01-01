package heroic

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"hikari/internal/library"
)

const (
	fixture           = "testdata/heroic"
	cacheStoreFixture = "testdata/heroic-cachestore"
	intSizeFixture    = "testdata/heroic-intsize"
)

func game(t *testing.T, games []library.Game, store, id string) library.Game {
	t.Helper()
	for _, g := range games {
		if g.Store == store && g.ID == id {
			return g
		}
	}
	t.Fatalf("game %s/%s not found", store, id)
	return library.Game{}
}

func TestListFromLibraryCaches(t *testing.T) {
	imp := New(fixture)
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 5 {
		t.Fatalf("got %d games, want 5: %+v", len(games), games)
	}

	g := game(t, games, library.StoreEpic, "b1a2c3d4e5f6g7h8i9j0")
	if !g.Installed || g.Title != "Sushi Racer" || g.Runner != library.RunnerLegendary {
		t.Fatalf("bad epic game: %+v", g)
	}
	if g.InstallPath != "/home/tester/Games/Heroic/SushiRacer" || g.Executable != "SushiRacer/Bin/Racer.exe" {
		t.Fatalf("bad install info: %+v", g)
	}
	if g.Artwork.Cover != "https://cdn.example.test/cover.jpg" {
		t.Fatalf("bad artwork: %+v", g.Artwork)
	}
	if !g.CloudSaves || !g.CanRunOffline || g.Metadata["namespace"] != "ns-sushiracer" {
		t.Fatalf("bad flags: %+v %v", g, g.Metadata)
	}

	nori := game(t, games, library.StoreEpic, "c9d8e7f6g5h4i3j2k1l0")
	if nori.Installed {
		t.Error("Nori Puzzles should not be installed")
	}
}

func TestDLCSkipped(t *testing.T) {
	imp := New(fixture)
	games, _ := imp.List(context.Background())
	for _, g := range games {
		if g.ID == "dlc-entry-skip-me" {
			t.Fatal("DLC entry should be skipped")
		}
	}
}

// installed.json lists DLCs too. They are deliberately dropped from the
// library cache; the install merge must not add them back as games titled
// with a raw app id.
func TestInstalledDLCIsNotResurrected(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(root, "legendaryConfig", "legendary", "installed.json")
	b, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	var records map[string]any
	if err := json.Unmarshal(b, &records); err != nil {
		t.Fatal(err)
	}
	records["dlc-entry-skip-me"] = map[string]any{"install_path": "/games/DLC", "platform": "Windows"}
	updated, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(installed, updated, 0o600); err != nil {
		t.Fatal(err)
	}

	games, err := New(root).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range games {
		if g.ID == "dlc-entry-skip-me" {
			t.Fatalf("an installed DLC became a standalone game: %+v", g)
		}
	}
}

func TestInstalledRecordsAugmentCaches(t *testing.T) {
	imp := New(fixture)
	games, _ := imp.List(context.Background())

	g := game(t, games, library.StoreEpic, "z9y8x7w6v5u4")
	if !g.Installed || g.InstallPath != "/home/tester/Games/Heroic/Onigiri" {
		t.Fatalf("legendary installed augmentation failed: %+v", g)
	}
	if g.InstallSize != "5 GiB" {
		t.Fatalf("string install size lost: %q", g.InstallSize)
	}

	wasabi := game(t, games, library.StoreGOG, "1207658919")
	if !wasabi.Installed || wasabi.InstallPath != "/home/tester/Games/Heroic/WasabiWars" {
		t.Fatalf("gog installed augmentation failed: %+v", wasabi)
	}

	tamago := game(t, games, library.StoreAmazon, "amzn-tamago")
	if !tamago.Installed || tamago.InstallPath != "/home/tester/Games/Heroic/TamagoQuest" {
		t.Fatalf("nile installed augmentation failed: %+v", tamago)
	}
}

func TestListFromCacheStoreObject(t *testing.T) {
	imp := New(cacheStoreFixture)
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := game(t, games, library.StoreEpic, "e1f2a3b4c5d6e7f8a9b0")
	if g.Title != "Mochi Master" || g.Developer != "Cache Store Studio" {
		t.Fatalf("CacheStore library entry lost: %+v", g)
	}
	if g.Metadata["namespace"] != "ns-mochi" || g.Metadata["store_url"] != "https://store.example.test/mochimaster" {
		t.Fatalf("CacheStore metadata lost: %+v", g.Metadata)
	}
	if g.Artwork.Cover != "https://cdn.example.test/mochi-cover.jpg" {
		t.Fatalf("CacheStore artwork lost: %+v", g.Artwork)
	}
	if g.InstallSize != "12.00 GiB" {
		t.Fatalf("numeric install size lost: %q", g.InstallSize)
	}
}

func TestListFromCacheStoreGOGGamesKey(t *testing.T) {
	imp := New(cacheStoreFixture)
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := game(t, games, library.StoreGOG, "1553565912")
	if g.Title != "Miso Tactics" || g.Artwork.Cover != "https://cdn.example.test/miso-cover.jpg" {
		t.Fatalf("gog games cache not read: %+v", g)
	}
	for _, other := range games {
		if other.Store == library.StoreAmazon {
			t.Fatalf("empty nile cache should yield no game: %+v", other)
		}
	}
}

func TestEmptyCacheStoreIsEmpty(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "store_cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "store_cache", "legendary_library.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := New(root).List(context.Background())
	if err != nil {
		t.Fatalf("empty cache should not be fatal: %v", err)
	}
	if len(games) != 0 {
		t.Fatalf("want no games, got %+v", games)
	}
}

func TestLegendaryInstalledIntegerSize(t *testing.T) {
	imp := New(intSizeFixture)
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// A cached game is marked installed with its install path.
	merged := game(t, games, library.StoreEpic, "e5f6a7b8c9d0e1f2a3b4")
	if !merged.Installed || merged.InstallPath != "/home/tester/Games/Heroic/MochiMaster" {
		t.Fatalf("integer install_size broke the installed merge: %+v", merged)
	}
	// An installed game with no cache entry is still imported, with its size
	// rendered the way the epic provider renders legendary's byte count.
	stub := game(t, games, library.StoreEpic, "a1b2c3d4e5f6a7b8c9d0")
	if !stub.Installed || stub.InstallPath != "/home/tester/Games/Heroic/UmeRunner" {
		t.Fatalf("installed game without a cache entry lost: %+v", stub)
	}
	if stub.Executable != "UmeRunner/ume.exe" || stub.InstallSize != "5.00 GiB" {
		t.Fatalf("numeric install size lost: %+v", stub)
	}
}

func TestMissingRootIsEmpty(t *testing.T) {
	imp := New(filepath.Join(t.TempDir(), "nope"))
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 0 {
		t.Fatalf("want no games, got %+v", games)
	}
}

func TestCorruptCacheFileIsSkipped(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "store_cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "store_cache", "legendary_library.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := New(root).List(context.Background())
	if err != nil {
		t.Fatalf("corrupt cache should be skipped, not fatal: %v", err)
	}
	if len(games) != 0 {
		t.Fatalf("want no games, got %+v", games)
	}
}

func TestDefaultSettingsFromGamesConfig(t *testing.T) {
	imp := New(fixture)
	g := library.Game{Store: library.StoreEpic, ID: "b1a2c3d4e5f6g7h8i9j0"}
	s, found := imp.DefaultSettings(g)
	if !found {
		t.Fatal("settings not found for fixture game")
	}
	if s.WinePrefix != "/home/tester/Games/Heroic/Prefixes/Sushi Racer" {
		t.Fatalf("bad wine prefix: %q", s.WinePrefix)
	}
	if s.WineVersion.Type != "proton" || s.WineVersion.Name != "proton-fake" {
		t.Fatalf("bad wine version: %+v", s.WineVersion)
	}
	if !s.UseGameMode || !s.ShowMangoHud || !s.EnableEsync || s.MaxSharpness != 2 {
		t.Fatalf("flags lost: %+v", s)
	}
	if len(s.Environment) != 1 || s.Environment[0].Key != "WINEDEBUG" {
		t.Fatalf("env lost: %+v", s.Environment)
	}
	if len(s.Wrappers) != 1 || s.Wrappers[0].Exe != "mangohud" {
		t.Fatalf("wrappers lost: %+v", s.Wrappers)
	}
	if s.LauncherArgs != "-windowed" {
		t.Fatalf("launcher args lost: %q", s.LauncherArgs)
	}

	if _, found := imp.DefaultSettings(library.Game{Store: library.StoreEpic, ID: "unknown"}); found {
		t.Error("unknown game should have no settings")
	}
	if _, found := imp.DefaultSettings(library.Game{Store: library.StoreSteam, ID: "b1a2c3d4e5f6g7h8i9j0"}); found {
		t.Error("steam game should have no heroic settings")
	}
}

// Sideloaded games have no store; they import as local games with the exe and
// the Wine prefix Heroic records for them.
func TestSideloadImportedAsLocal(t *testing.T) {
	imp := New("testdata/heroic-sideload")
	games, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := game(t, games, library.StoreLocal, "sPZQ5kmzYj5KnZKdxE2bR1")
	if !g.Installed || g.Title != "Sideload Sampler" || g.Runner != library.RunnerLocal {
		t.Fatalf("bad sideload game: %+v", g)
	}
	if g.Executable != "Sampler/Bin/Sampler.exe" || g.InstallPath != "/home/tester/Games/Sideload/Sampler" {
		t.Fatalf("bad sideload install info: %+v", g)
	}
	if g.Source != library.SourceHeroicImport {
		t.Fatalf("sideload source: %q", g.Source)
	}
	s, found := imp.DefaultSettings(g)
	if !found || s.WinePrefix != "/home/tester/Games/Heroic/Prefixes/Sideload Sampler" {
		t.Fatalf("sideload prefix lost: %+v %v", s, found)
	}
}

// The same title in the native and the Flatpak root appears once, and a game
// only in the second root is still imported.
func TestMultipleRootsMergeAndDedupe(t *testing.T) {
	writeCache := func(root, app, title string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, "store_cache"), 0o755); err != nil {
			t.Fatal(err)
		}
		cache := `[{"app_name":"` + app + `","runner":"legendary","title":"` + title + `","is_installed":true,"install":{"install_path":"/games/` + app + `","platform":"Windows"}}]`
		if err := os.WriteFile(filepath.Join(root, "store_cache", "legendary_library.json"), []byte(cache), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	native := t.TempDir()
	flatpak := t.TempDir()
	writeCache(native, "sharedapp", "Shared Game")
	writeCache(flatpak, "sharedapp", "Shared Game")
	writeCache(flatpak, "flatpakonly", "Flatpak Only")

	games, err := New(native, flatpak).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 {
		t.Fatalf("want 2 games (shared once + flatpak-only), got %+v", games)
	}
	game(t, games, library.StoreEpic, "sharedapp")
	game(t, games, library.StoreEpic, "flatpakonly")
}

// A corrupt sideload file is skipped without hiding the store caches.
func TestCorruptSideloadIsSkipped(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sideload_apps"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sideload_apps", "library.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	games, err := New(root).List(context.Background())
	if err != nil {
		t.Fatalf("corrupt sideload must not be fatal: %v", err)
	}
	if len(games) != 5 {
		t.Fatalf("store caches lost after corrupt sideload: %d games", len(games))
	}
}

func TestFoundReportsHeroicOnThisPC(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	if New(root).Found() {
		t.Error("Found = true with no Heroic config, want false")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if !New(root).Found() {
		t.Error("Found = false with a Heroic config present, want true")
	}
}

func TestSecondRootDoesNotOverwriteInstalledWithUninstalled(t *testing.T) {
	writeCache := func(root, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, "store_cache"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "store_cache", "legendary_library.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	native := t.TempDir()
	flatpak := t.TempDir()
	writeCache(native, `[{"app_name":"app1","runner":"legendary","title":"App 1","is_installed":true,"install":{"install_path":"/games/app1","platform":"Windows"}}]`)
	writeCache(flatpak, `[{"app_name":"app1","runner":"legendary","title":"App 1","is_installed":false}]`)

	games, err := New(native, flatpak).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := game(t, games, library.StoreEpic, "app1")
	if !g.Installed || g.InstallPath != "/games/app1" {
		t.Fatalf("second root overwrote installed game: %+v", g)
	}
}

func TestInstalledMergePopulatesEmptyMetadataFields(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "store_cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "legendaryConfig", "legendary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "store_cache", "legendary_library.json"),
		[]byte(`[{"app_name":"app1","runner":"legendary","title":"App 1","is_installed":false}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "legendaryConfig", "legendary", "installed.json"),
		[]byte(`{"app1":{"install_path":"/games/app1","executable":"bin/app.exe","platform":"Windows","version":"1.2.3","install_size":1073741824}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	games, err := New(root).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	g := game(t, games, library.StoreEpic, "app1")
	if !g.Installed || g.InstallPath != "/games/app1" || g.Executable != "bin/app.exe" || g.Platform != "Windows" || g.Version != "1.2.3" || g.InstallSize != "1.00 GiB" {
		t.Fatalf("installed.json metadata dropped on merge: %+v", g)
	}
	if g.Metadata["engine_config_dir"] != filepath.Join(root, "legendaryConfig", "legendary") {
		t.Fatalf("missing epic engine_config_dir: %+v", g.Metadata)
	}
}

func TestEngineConfigDirMetadataPopulated(t *testing.T) {
	games, err := New(fixture).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	epicGame := game(t, games, library.StoreEpic, "b1a2c3d4e5f6g7h8i9j0")
	if want := filepath.Join(fixture, "legendaryConfig", "legendary"); epicGame.Metadata["engine_config_dir"] != want {
		t.Fatalf("epic engine_config_dir = %q, want %q", epicGame.Metadata["engine_config_dir"], want)
	}
	gogGame := game(t, games, library.StoreGOG, "1207658919")
	if want := filepath.Join(fixture, "gog_store"); gogGame.Metadata["engine_config_dir"] != want {
		t.Fatalf("gog engine_config_dir = %q, want %q", gogGame.Metadata["engine_config_dir"], want)
	}
	if want := filepath.Join(fixture, "gog_store", "auth.json"); gogGame.Metadata["gog_auth_config"] != want {
		t.Fatalf("gog gog_auth_config = %q, want %q", gogGame.Metadata["gog_auth_config"], want)
	}
	amznGame := game(t, games, library.StoreAmazon, "amzn-tamago")
	if want := filepath.Join(fixture, "nile_config", "nile"); amznGame.Metadata["engine_config_dir"] != want {
		t.Fatalf("amazon engine_config_dir = %q, want %q", amznGame.Metadata["engine_config_dir"], want)
	}
}

func TestListCachesStoreAndInstalledFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	imp := New(root)
	games, err := imp.List(context.Background())
	if err != nil || len(games) != 5 {
		t.Fatalf("first List = %d games, %v", len(games), err)
	}
	imp.mu.Lock()
	cacheEntries := len(imp.fileCache)
	imp.mu.Unlock()
	if cacheEntries == 0 {
		t.Fatal("expected fileCache to be populated after List")
	}

	// Second List reuses cached parsed entries.
	again, err := imp.List(context.Background())
	if err != nil || len(again) != 5 {
		t.Fatalf("second List = %d games, %v", len(again), err)
	}

	// Removing store_cache invalidates the cache entry cleanly.
	if err := os.Remove(filepath.Join(root, "store_cache", "gog_library.json")); err != nil {
		t.Fatal(err)
	}
	after, err := imp.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(after) >= len(games) {
		// gog game still appears from installed.json without its title.
		for _, g := range after {
			if g.Store == library.StoreGOG && g.ID == "1207658919" && g.Title != "1207658919" {
				t.Fatalf("stale cached GOG store_cache title remained: %+v", g)
			}
		}
	}
}
