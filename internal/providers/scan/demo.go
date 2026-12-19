package scan

// demoSources are sample launchers for the demo daemon's Settings row, so the
// source list shows what a real scan reports without touching any real files.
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
