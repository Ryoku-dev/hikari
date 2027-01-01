package launch

import (
	"path/filepath"
	"testing"

	"hikari/internal/config"
	"hikari/internal/library"
)

func TestPlanCarriesEngineConfigPath(t *testing.T) {
	binDir := withFakeBins(t, "wine", "legendary", "gogdl", "nile")
	eng, paths := testManager(t)

	cases := []struct {
		runner string
		key    string
		want   string
	}{
		{library.RunnerLegendary, "LEGENDARY_CONFIG_PATH", paths.EngineEpic},
		{library.RunnerGogdl, "GOGDL_CONFIG_PATH", paths.EngineGOG},
		{library.RunnerNile, "NILE_CONFIG_PATH", paths.EngineAmazon},
	}
	for _, c := range cases {
		g := epicGame()
		g.Runner = c.runner
		s := FactorySettings(config.DefaultsSettings{})
		s.WineVersion.Bin = filepath.Join(binDir, "wine")
		plan, err := Build(g, s, paths, eng, Options{})
		if err != nil {
			t.Fatalf("%s: %v", c.runner, err)
		}
		if got := plan.Env[c.key]; got != c.want {
			t.Errorf("%s: %s = %q, want %q", c.runner, c.key, got, c.want)
		}
	}
}

func TestPlanPointsAtRuntimeDirs(t *testing.T) {
	withFakeBins(t, "legendary")
	eng, paths := testManager(t)
	s := protonSettings()
	s.EacRuntime = true
	s.BattlEyeRuntime = true
	plan, err := Build(epicGame(), s, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := plan.Env["PROTON_EAC_RUNTIME"], paths.DataDir+"/runtimes/eac_runtime"; got != want {
		t.Errorf("PROTON_EAC_RUNTIME = %q, want %q", got, want)
	}
	if got, want := plan.Env["PROTON_BATTLEYE_RUNTIME"], paths.DataDir+"/runtimes/battleye_runtime"; got != want {
		t.Errorf("PROTON_BATTLEYE_RUNTIME = %q, want %q", got, want)
	}
}

func TestPlanEnablesNvapiForPlainWine(t *testing.T) {
	withFakeBins(t, "legendary", "wine")
	eng, paths := testManager(t)
	s := FactorySettings(config.DefaultsSettings{})
	s.WineVersion = config.WineVersion{Bin: "/usr/bin/wine", Type: "wine"}
	s.AutoInstallDxvkNvapi = true
	plan, err := Build(epicGame(), s, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Env["DXVK_ENABLE_NVAPI"] != "1" || plan.Env["DXVK_NVAPI_ALLOW_OTHER_DRIVERS"] != "1" {
		t.Fatalf("nvapi env missing: %v", plan.Env)
	}
}

func TestPlanUsesImportedEngineConfigAndGOGAuth(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary", "gogdl", "nile")
	eng, paths := testManager(t)

	epicDir := t.TempDir()
	eg := epicGame()
	eg.Metadata = map[string]string{"engine_config_dir": epicDir}
	ep, err := Build(eg, protonSettings(), paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if ep.Env["LEGENDARY_CONFIG_PATH"] != epicDir {
		t.Fatalf("LEGENDARY_CONFIG_PATH = %q, want %q", ep.Env["LEGENDARY_CONFIG_PATH"], epicDir)
	}

	gogDir := t.TempDir()
	gogAuth := filepath.Join(gogDir, "heroic-auth.json")
	gg := library.Game{
		Store: library.StoreGOG, ID: "123", Title: "GOG", Platform: "Windows",
		Installed: true, InstallPath: "/games/gog", Runner: library.RunnerGogdl,
		Metadata: map[string]string{"engine_config_dir": gogDir, "gog_auth_config": gogAuth},
	}
	gp, err := Build(gg, protonSettings(), paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if gp.Env["GOGDL_CONFIG_PATH"] != gogDir {
		t.Fatalf("GOGDL_CONFIG_PATH = %q, want %q", gp.Env["GOGDL_CONFIG_PATH"], gogDir)
	}
	foundAuth := false
	for i := 0; i+1 < len(gp.Argv); i++ {
		if gp.Argv[i] == "--auth-config-path" && gp.Argv[i+1] == gogAuth {
			foundAuth = true
			break
		}
	}
	if !foundAuth {
		t.Fatalf("gogdl argv missing imported auth path %q: %v", gogAuth, gp.Argv)
	}

	amazonDir := t.TempDir()
	ag := library.Game{
		Store: library.StoreAmazon, ID: "amzn-1", Title: "Amazon", Platform: "Windows",
		Installed: true, InstallPath: "/games/amzn", Runner: library.RunnerNile,
		Metadata: map[string]string{"engine_config_dir": amazonDir},
	}
	ap, err := Build(ag, protonSettings(), paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if ap.Env["NILE_CONFIG_PATH"] != amazonDir {
		t.Fatalf("NILE_CONFIG_PATH = %q, want %q", ap.Env["NILE_CONFIG_PATH"], amazonDir)
	}
}
