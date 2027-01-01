package launch

import (
	"reflect"
	"testing"

	"hikari/internal/config"
	"hikari/internal/library"
)

// Local game args are stored as a JSON list now; space-joined values from older
// registries must keep working, and a quoted legacy value has to survive.
func TestLocalArgsFormats(t *testing.T) {
	cases := []struct {
		raw  string
		want []string
	}{
		{`["-name","My Game"]`, []string{"-name", "My Game"}},
		{`-windowed -name "My Game"`, []string{"-windowed", "-name", "My Game"}},
		{`[""]`, []string{""}},
	}
	for _, c := range cases {
		game := library.Game{Metadata: map[string]string{"args": c.raw}}
		got, ok := localArgs(game)
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("localArgs(%q) = %q, %v; want %q", c.raw, got, ok, c.want)
		}
	}
	if _, ok := localArgs(library.Game{}); ok {
		t.Error("no args must report false")
	}
}

func TestBuildPopulatesHookScripts(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary")
	eng, paths := testManager(t)
	s := protonSettings()
	s.BeforeScript = "  echo before  "
	s.AfterScript = "  echo after  "
	plan, err := Build(epicGame(), s, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.BeforeScript != "echo before" || plan.AfterScript != "echo after" {
		t.Fatalf("hook scripts = (%q, %q), want (echo before, echo after)", plan.BeforeScript, plan.AfterScript)
	}
	_ = config.GameSettings{}
}

func TestBuildSuppressesProtonWaylandUnderGamescope(t *testing.T) {
	withFakeBins(t, "umu-run", "legendary", "gamescope")
	eng, paths := testManager(t)

	s := protonSettings()
	s.EnableWineWayland = true
	s.EnableHDR = true
	s.Gamescope = &config.GamescopeSettings{EnableLimiter: true, FpsLimiter: "60"}
	plan, err := Build(epicGame(), s, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plan.Env["PROTON_ENABLE_WAYLAND"]; ok {
		t.Fatalf("PROTON_ENABLE_WAYLAND should be suppressed under gamescope without --expose-wayland")
	}
	if _, ok := plan.Env["PROTON_ENABLE_HDR"]; ok {
		t.Fatalf("PROTON_ENABLE_HDR should be suppressed under gamescope without --expose-wayland")
	}

	s.Gamescope.AdditionalOptions = "--expose-wayland"
	plan2, err := Build(epicGame(), s, paths, eng, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if plan2.Env["PROTON_ENABLE_WAYLAND"] != "1" || plan2.Env["PROTON_ENABLE_HDR"] != "1" {
		t.Fatalf("expected PROTON_ENABLE_WAYLAND/HDR preserved with --expose-wayland, got %v", plan2.Env)
	}
}
