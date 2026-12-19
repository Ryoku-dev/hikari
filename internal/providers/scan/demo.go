package scan

import "hikari/internal/library"

// demoGames are sample scanned titles for the demo daemon, so the Library and
// the Settings row show what a real scan produces without touching any real
// launcher files.
func demoGames() []library.Game {
	return []library.Game{
		{
			Store:         library.StoreLocal,
			ID:            "lutris-1",
			Title:         "OpenTTD (Lutris)",
			Installed:     true,
			InstallPath:   "/opt/demo-games/openttd",
			Platform:      "Linux",
			Executable:    "lutris",
			Runner:        library.RunnerLocal,
			Source:        library.SourceDemo,
			CanRunOffline: true,
			Metadata:      map[string]string{"args": `["lutris:rungameid/1"]`, "lutris_slug": "openttd"},
		},
		{
			Store:         library.StoreLocal,
			ID:            "twintail-demo",
			Title:         "Genshin Impact (TwinTail)",
			Installed:     true,
			InstallPath:   "/opt/demo-games/genshin",
			Platform:      "Windows",
			Executable:    "/opt/demo-games/genshin/GenshinImpact.exe",
			Runner:        library.RunnerLocal,
			Source:        library.SourceDemo,
			CanRunOffline: true,
			Metadata:      map[string]string{"wine_prefix": "/opt/demo-games/genshin-prefix/pfx"},
		},
	}
}

func demoSources() []SourceInfo {
	return []SourceInfo{
		{ID: SourceSteam, Name: "Steam", Found: true, Enabled: true},
		{ID: SourceHeroic, Name: "Heroic", Found: true, Enabled: true},
		{ID: SourceLegendary, Name: "legendary", Found: false, Enabled: true},
		{ID: SourceTwinTail, Name: "TwinTail", Found: true, Enabled: true},
		{ID: SourceLutris, Name: "Lutris", Found: true, Enabled: true},
		{ID: SourceBottles, Name: "Bottles", Found: false, Enabled: true},
	}
}
