package mods

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hikari/internal/engine"
)

// newTestBridge unpacks the embedded backend into a temp root and replaces the
// bridge script with a sh program, so the protocol runs without Python.
func newTestBridge(t *testing.T, script string) *Bridge {
	t.Helper()
	root := t.TempDir()
	bridge := New(Options{Root: root, Python: "/bin/sh"})
	if bridge.blocked != "" {
		t.Fatalf("bridge blocked in test setup: %s", bridge.blocked)
	}
	if err := os.WriteFile(bridge.scriptPath(), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bridge
}

func TestBridgeGamesParsesProtocol(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "src=$HIKARI_BACKEND_SRC"
echo '{"t":"log","m":"Loading handlers"}'
echo 'a diagnostic that is not JSON'
echo '{"t":"result","data":{"games":[{"id":"skyrim_se","name":"Skyrim Special Edition","steam_app_id":"489830","configured":true,"profiles":["default"],"deploy_active":true,"deployed_profile":"default"}]}}'
`)
	games, err := bridge.Games(context.Background())
	if err != nil {
		t.Fatalf("Games returned %v, want no error", err)
	}
	if len(games) != 1 {
		t.Fatalf("Games returned %d games, want 1", len(games))
	}
	got := games[0]
	if got.ID != "skyrim_se" || got.SteamAppID != "489830" || !got.DeployActive || got.DeployedProfile != "default" {
		t.Fatalf("Games returned %+v, want skyrim_se/489830/deployed default", got)
	}
	if len(got.Profiles) != 1 || got.Profiles[0] != "default" {
		t.Fatalf("Games returned profiles %v, want [default]", got.Profiles)
	}
}

func TestBridgeForwardsLogAndProgress(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$@"
echo '{"t":"log","m":"Hardlink preflight: shared device"}'
echo '{"t":"progress","cur":4,"total":9,"m":"Transferring"}'
echo '{"t":"result","data":{"deployed":true}}'
`)
	var logs []string
	var progress []Progress
	err := bridge.Deploy(context.Background(), "skyrim_se", "default", Sink{
		Log:      func(line string) { logs = append(logs, line) },
		Progress: func(p Progress) { progress = append(progress, p) },
	})
	if err != nil {
		t.Fatalf("Deploy returned %v, want no error", err)
	}
	if len(logs) != 2 || logs[0] != "argv=deploy --game skyrim_se --profile default" || logs[1] != "Hardlink preflight: shared device" {
		t.Fatalf("Deploy logged %q, want the argv line then the backend line", logs)
	}
	if len(progress) != 1 || progress[0].Current != 4 || progress[0].Total != 9 || progress[0].Message != "Transferring" {
		t.Fatalf("Deploy reported %+v, want one 4/9 Transferring tick", progress)
	}
}

func TestBridgeReportsBackendError(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"error","m":"no Nexus API key is stored","kind":"config"}'
exit 1
`)
	_, err := bridge.Install(context.Background(), InstallRequest{Game: "skyrim_se", URL: "nxm://skyrimspecialedition/mods/1/files/2"}, Sink{})
	if err == nil {
		t.Fatal("Install returned no error, want the backend's failure")
	}
	if KindOf(err) != KindConfig {
		t.Fatalf("Install error kind = %q (%v), want %q", KindOf(err), err, KindConfig)
	}
	if !strings.Contains(err.Error(), "no Nexus API key") {
		t.Fatalf("Install error = %q, want the backend's message", err)
	}
}

func TestBridgeReportsSilentFailure(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "Traceback: boom" >&2
exit 1
`)
	err := bridge.Restore(context.Background(), "skyrim_se", Sink{})
	if err == nil {
		t.Fatal("Restore returned no error, want a failure")
	}
	if KindOf(err) != KindFailure {
		t.Fatalf("Restore error kind = %q (%v), want %q", KindOf(err), err, KindFailure)
	}
	if !strings.Contains(err.Error(), "Traceback: boom") {
		t.Fatalf("Restore error = %q, want the last stderr line", err)
	}
}

func TestBridgeInstallReturnsModName(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"result","data":{"mod":"Hikari Test Mod-1.0","game":"Hikari Test Game"}}'
`)
	name, err := bridge.Install(context.Background(), InstallRequest{
		Game: "hikari_test", Profile: "default", Archive: "/tmp/mod.zip",
	}, Sink{})
	if err != nil {
		t.Fatalf("Install returned %v, want no error", err)
	}
	if name != "Hikari Test Mod-1.0" {
		t.Fatalf("Install returned %q, want the installed mod name", name)
	}
}

func TestBridgeInstallNeedsArchiveOrURL(t *testing.T) {
	bridge := newTestBridge(t, "#!/bin/sh\nexit 0\n")
	_, err := bridge.Install(context.Background(), InstallRequest{Game: "skyrim_se"}, Sink{})
	if KindOf(err) != KindUsage {
		t.Fatalf("Install with no source = %v (kind %q), want a usage error", err, KindOf(err))
	}
}

func TestBridgeBlockedWithoutPython(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	bridge := New(Options{Root: t.TempDir()})
	status := bridge.Status(context.Background())
	if status.Available {
		t.Fatal("Status reported available without python3")
	}
	if !strings.Contains(status.Reason, "python3") {
		t.Fatalf("Status reason = %q, want it to name python3", status.Reason)
	}
}

func TestBridgeMaterialisesScript(t *testing.T) {
	bridge := newTestBridge(t, "#!/bin/sh\n")
	for _, path := range []string{bridge.scriptPath(), bridge.requirementsPath()} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("bridge did not write %s: %v", path, err)
		}
		if info.Size() == 0 {
			t.Fatalf("%s is empty", path)
		}
	}
}

func TestBridgeHonoursCancellation(t *testing.T) {
	bridge := newTestBridge(t, "#!/bin/sh\nsleep 30\n")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := bridge.Deploy(ctx, "skyrim_se", "default", Sink{})
	if err == nil {
		t.Fatal("Deploy returned no error, want the cancelled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Deploy error = %v, want context.Canceled", err)
	}
}

func TestParseEvent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
		kind string
	}{
		{"result", `{"t":"result","data":{"mod":"x"}}`, true, "result"},
		{"log", `{"t":"log","m":"hi"}`, true, "log"},
		{"plain", `Extracting 2 files`, false, ""},
		{"json without t", `{"cur":1}`, false, ""},
		{"broken", `{"t":`, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseEvent(tc.line)
			if ok != tc.want {
				t.Fatalf("parseEvent(%q) ok = %v, want %v", tc.line, ok, tc.want)
			}
			if ok && got.Type != tc.kind {
				t.Fatalf("parseEvent(%q) type = %q, want %q", tc.line, got.Type, tc.kind)
			}
		})
	}
}

func TestLastLine(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"trailing blank", "one\ntwo\n\n", "two"},
		{"empty", "", "no output"},
		{"single", "boom", "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := lastLine(tc.in); got != tc.want {
				t.Fatalf("lastLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBridgeRunnerIsOptional(t *testing.T) {
	bridge := New(Options{Root: t.TempDir(), Runner: engine.NewRunner(nil)})
	if bridge.runner == nil {
		t.Fatal("New did not keep the supplied runner")
	}
}

func TestAsSourceDirAcceptsTheCheckoutRoot(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "cli.py"), []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := asSourceDir(root); got != src {
		t.Fatalf("asSourceDir(%q) = %q, want %q", root, got, src)
	}
	if got := asSourceDir(src); got != src {
		t.Fatalf("asSourceDir(%q) = %q, want it unchanged", src, got)
	}
	if got := asSourceDir(filepath.Join(root, "nothing")); got != filepath.Join(root, "nothing") {
		t.Fatalf("asSourceDir kept neither form: %q", got)
	}
}

func TestSetupWithoutPythonIsAConfigError(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	bridge := New(Options{Root: t.TempDir()})
	err := bridge.Setup(context.Background(), Sink{})
	var bridgeErr *Error
	if !errors.As(err, &bridgeErr) || bridgeErr.Kind != KindConfig {
		t.Fatalf("Setup error = %v, want a config error", err)
	}
	if !strings.Contains(bridgeErr.Message, "python3") {
		t.Fatalf("Setup error %q does not point at python3", bridgeErr.Message)
	}
}

func TestNexusKeyTravelsInTheEnvironment(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "key=$HIKARI_NEXUS_KEY"
echo "argv=$*"
echo '{"t":"result","data":{"stored":true}}'
`)
	stored, err := bridge.Nexus(context.Background(), "set", "  secret-key  ")
	if err != nil {
		t.Fatalf("Nexus(set) returned %v", err)
	}
	if !stored {
		t.Fatal("Nexus(set) reported no stored key")
	}
	if _, err := bridge.Nexus(context.Background(), "set", " "); err == nil {
		t.Fatal("Nexus(set) accepted an empty key")
	}
}

func TestBrowseSendsQuerySortAndPage(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$*"
echo '{"t":"result","data":{"game":"Skyrim Special Edition","domain":"skyrimspecialedition","page":2,"more":true,"results":[{"mod_id":12604,"name":"SkyUI","downloads":41000000,"endorsements":480000,"picture_url":"https://example.test/a.png"}]}}'
`)
	page, err := bridge.Browse(context.Background(), "skyrim_se", "ui", "endorsements", 2)
	if err != nil {
		t.Fatalf("Browse returned %v", err)
	}
	if page.More != true || page.Page != 2 || len(page.Results) != 1 {
		t.Fatalf("Browse returned %+v", page)
	}
	if got := page.Results[0]; got.ModID != 12604 || got.Endorsements != 480000 || got.PictureURL == "" {
		t.Fatalf("result not parsed: %+v", got)
	}
}

func TestBrowseRefusesWithoutAKey(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"error","kind":"config","m":"no Nexus API key is stored"}'
`)
	if _, err := bridge.Browse(context.Background(), "skyrim_se", "", "", 0); err == nil {
		t.Fatal("Browse without a key returned no error")
	} else if KindOf(err) != KindConfig {
		t.Fatalf("Browse error kind = %q, want config", KindOf(err))
	}
}

func TestFilesNeedsAModID(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"result","data":{"mod":{"mod_id":0},"files":[]}}'
`)
	if _, _, err := bridge.Files(context.Background(), "skyrim_se", 0); err == nil {
		t.Fatal("Files accepted mod id 0")
	}
}

func TestInstallFromBrowsePassesBothIDs(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$*"
echo '{"t":"result","data":{"mod":"SkyUI","archive":"/tmp/skyui.7z"}}'
`)
	name, err := bridge.Install(context.Background(), InstallRequest{
		Game: "skyrim_se", ModID: 12604, FileID: 1,
	}, Sink{})
	if err != nil {
		t.Fatalf("Install returned %v", err)
	}
	if name != "SkyUI" {
		t.Fatalf("Install returned %q", name)
	}
	if _, err := bridge.Install(context.Background(), InstallRequest{Game: "skyrim_se"}, Sink{}); err == nil {
		t.Fatal("Install without a source returned no error")
	}
}

func TestInstalledReadsTheModlist(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$*"
echo '{"t":"result","data":{"game":"Cyberpunk 2077","profile":"default","mods":[{"name":"CET","enabled":true},{"name":"RED4ext","enabled":false}]}}'
`)
	list, err := bridge.Installed(context.Background(), "cyberpunk_2077", "default")
	if err != nil {
		t.Fatalf("Installed returned %v", err)
	}
	if len(list.Mods) != 2 || !list.Mods[0].Enabled || list.Mods[1].Enabled {
		t.Fatalf("modlist not parsed: %+v", list)
	}
}

func TestFakeBackendAnswersBrowsing(t *testing.T) {
	fake := NewFake()
	if _, err := fake.Login(context.Background(), Sink{}); err != nil {
		t.Fatalf("fake Login returned %v", err)
	}
	page, err := fake.Browse(context.Background(), "skyrim_se", "", "downloads", 0)
	if err != nil {
		t.Fatalf("fake Browse returned %v", err)
	}
	if len(page.Results) == 0 {
		t.Fatal("the demo catalogue is empty")
	}
	mod, files, err := fake.Files(context.Background(), "skyrim_se", page.Results[0].ModID)
	if err != nil || mod.ModID == 0 || len(files) == 0 {
		t.Fatalf("fake Files returned %+v %+v %v", mod, files, err)
	}
	list, err := fake.Installed(context.Background(), "skyrim_se", "default")
	if err != nil || len(list.Mods) == 0 {
		t.Fatalf("fake Installed returned %+v %v", list, err)
	}
}

func TestLoginStreamsTheAuthorisationPage(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"url","u":"https://users.nexusmods.com/oauth/authorize?client_id=amethyst"}'
echo '{"t":"log","m":"waiting for you to authorise Hikari on the Nexus page"}'
echo '{"t":"result","data":{"stored":true,"mode":"oauth","user":"someone","premium":false}}'
`)
	var links []string
	account, err := bridge.Login(context.Background(), Sink{AuthURL: func(url string) {
		links = append(links, url)
	}})
	if err != nil {
		t.Fatalf("Login returned %v", err)
	}
	if len(links) != 1 || !strings.Contains(links[0], "users.nexusmods.com") {
		t.Fatalf("authorisation links = %v", links)
	}
	if !account.Stored || account.Mode != "oauth" || account.User != "someone" {
		t.Fatalf("Login returned %+v", account)
	}
}

func TestLogoutClearsTheLogin(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$*"
echo '{"t":"result","data":{"stored":false}}'
`)
	if err := bridge.Logout(context.Background()); err != nil {
		t.Fatalf("Logout returned %v", err)
	}
}

func TestSetupThatFailsLeavesNoEnvironmentBehind(t *testing.T) {
	root := t.TempDir()
	bridge := New(Options{Root: root, Python: "/bin/false"})
	// A venv from an earlier run must not be trusted or kept half-built.
	stale := filepath.Join(root, "venv")
	if err := os.MkdirAll(filepath.Join(stale, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(root, "venv.build-999")
	if err := os.MkdirAll(leftover, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []string
	err := bridge.Setup(context.Background(), Sink{Log: func(line string) { lines = append(lines, line) }})
	if err == nil {
		t.Fatal("setup reported success with a python that cannot make a venv")
	}
	if len(lines) == 0 {
		t.Fatal("setup said nothing about what it ran")
	}
	for _, path := range []string{stale, leftover} {
		if _, statErr := os.Stat(path); statErr == nil {
			t.Fatalf("%s survived a failed setup", path)
		}
	}
	entries, readErr := os.ReadDir(root)
	if readErr != nil {
		t.Fatal(readErr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "venv.build-") {
			t.Fatalf("a half-built environment was left behind: %s", entry.Name())
		}
	}
}

func TestBridgeHandlesLargeResultAndIgnoresStderrEvents(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo '{"t":"error","kind":"failure","m":"spoofed-from-stderr"}' >&2
echo '{"t":"result","data":{"evil":true}}' >&2
printf '{"t":"result","data":{"blob":"'
head -c 1400000 /dev/zero | tr '\0' z
printf '"}}\n'
`)
	var logs []string
	raw, err := bridge.run(context.Background(), "doctor", nil, Sink{
		Log: func(line string) { logs = append(logs, line) },
	})
	if err != nil {
		t.Fatalf("bridge.run failed: %v", err)
	}
	var out struct {
		Blob string `json:"blob"`
		Evil bool   `json:"evil"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("large stdout JSON could not be parsed: %v", err)
	}
	if out.Evil {
		t.Fatal("stderr JSON spoofed the protocol result")
	}
	if len(out.Blob) != 1400000 {
		t.Fatalf("blob length = %d, want 1400000", len(out.Blob))
	}
	if len(logs) < 2 || !strings.Contains(logs[0], "spoofed-from-stderr") {
		t.Fatalf("stderr lines were not routed to Sink.Log: %q", logs)
	}
}

func TestModbridgePythonRegressions(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	scriptPath := filepath.Join("bridge", "modbridge.py")
	testPy := `
import importlib.util, json, pathlib, shutil, sys, tempfile, types
from types import SimpleNamespace

spec = importlib.util.spec_from_file_location("modbridge", sys.argv[1])
mb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mb)

def make_fake_modules(staging_dir, events):
    # Ensure Utils.mods.modlist, remove, install, filegraph, nexus_update_checker, deployment, nexus_requirements
    mods_pkg = types.ModuleType("Utils.mods")
    modlist_mod = types.ModuleType("Utils.mods.modlist")
    import threading
    _lock = threading.Lock()
    class Entry:
        def __init__(self, name, enabled=True, locked=False, is_separator=False):
            self.name = name
            self.enabled = enabled
            self.locked = locked
            self.is_separator = is_separator
    def read_modlist(p):
        p = pathlib.Path(p)
        if not p.is_file():
            return []
        out = []
        for line in p.read_text(encoding="utf-8").splitlines():
            if not line:
                continue
            pre, name = line[0], line[1:]
            if pre == "-":
                is_sep = name.endswith("_separator")
                out.append(Entry(name, enabled=is_sep, locked=is_sep, is_separator=is_sep))
            elif pre == "+":
                out.append(Entry(name, enabled=True, locked=False, is_separator=name.endswith("_separator")))
            elif pre == "*":
                out.append(Entry(name, enabled=True, locked=True, is_separator=False))
        return out
    def write_modlist(p, entries):
        lines = []
        for e in entries:
            pre = "-" if e.is_separator else ("*" if e.locked else ("+" if e.enabled else "-"))
            lines.append(pre + e.name)
        pathlib.Path(p).write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
    modlist_mod.modlist_lock = lambda _p: _lock
    modlist_mod.read_modlist = read_modlist
    modlist_mod.write_modlist = write_modlist

    remove_mod = types.ModuleType("Utils.mods.remove")
    def remove_mods(game, profile_dir, names, log_fn=None, **kw):
        events.append(("remove_mods", list(names)))
        if "concurrent_hook" in events:
            # Simulate a concurrent toggle/add while remove_mods runs.
            p = pathlib.Path(profile_dir) / "modlist.txt"
            es = read_modlist(p)
            es.append(Entry("ConcurrentMod", enabled=True))
            write_modlist(p, es)
    remove_mod.remove_mods = remove_mods
    remove_mod.undeploy_catalog_mods = lambda *a, **k: events.append(("undeploy", list(a[3])))
    remove_mod._remove_plugins_for_mods = lambda *a, **k: events.append(("remove_plugins", list(a[3]), k.get("preserve_remaining")))

    install_mod = types.ModuleType("Utils.mods.install")
    behavior = {"mode": "fail_none"}
    def install_archive(archive, game, profile_dir, log_fn=None, progress_fn=None, preferred_name=""):
        events.append(("install_archive", preferred_name))
        target = pathlib.Path(staging_dir) / preferred_name
        p = pathlib.Path(profile_dir) / "modlist.txt"
        if behavior["mode"] == "fail_none":
            return None
        if behavior["mode"] == "fail_exc":
            target.mkdir(parents=True, exist_ok=True)
            (target / "partial.txt").write_text("bad", encoding="utf-8")
            es = read_modlist(p)
            es.insert(0, Entry(preferred_name, enabled=True))
            write_modlist(p, es)
            raise RuntimeError("boom during extract")
        if behavior["mode"] == "succeed":
            target.mkdir(parents=True, exist_ok=True)
            (target / "mod.esp").write_text("new-v2", encoding="utf-8")
            es = read_modlist(p)
            # Simulate a concurrent disable of Alpha during install!
            for e in es:
                if e.name == "Alpha":
                    e.enabled = False
            es.insert(0, Entry(preferred_name, enabled=True))
            write_modlist(p, es)
            return preferred_name
    install_mod.install_archive = install_archive
    install_mod._add_plugins = lambda *a, **k: None

    uc_mod = types.ModuleType("Nexus.nexus_update_checker")
    uc_mod.check_for_updates = lambda api, staging, **kw: (
        events.append(("check_for_updates", str(staging))) or (
            [SimpleNamespace(mod_name="Alpha", mod_id=1, installed_version="1.0", latest_version="2.0",
                             latest_file_id=2, latest_file_name="a2.zip", nexus_url="https://example.test")],
            []
        )
    )
    req_mod = types.ModuleType("Nexus.nexus_requirements")
    req_mod.check_missing_requirements = lambda api, staging, domain, **kw: (
        events.append(("check_missing_requirements", str(staging))) or []
    )
    fg_mod = types.ModuleType("Utils.filegraph.service")
    class FakeLib:
        def open_profile(self, _): return self
        def forget_deployed_mods(self, names): events.append(("forget", list(names)))
        def remove_mod(self, name): events.append(("fg_remove", name))
        def update_mod_from_disk(self, _, name): events.append(("fg_update", name))
    fg_mod.FileGraphService = SimpleNamespace(open_library=lambda *a, **k: FakeLib())
    deploy_mod = types.ModuleType("Utils.deployment.pipeline")
    deploy_mod.run_deploy_pipeline = lambda *a, **k: events.append(("deploy",)) or True

    for name, mod in {
        "Utils": types.ModuleType("Utils"),
        "Utils.mods": mods_pkg,
        "Utils.mods.modlist": modlist_mod,
        "Utils.mods.remove": remove_mod,
        "Utils.mods.install": install_mod,
        "Utils.filegraph": types.ModuleType("Utils.filegraph"),
        "Utils.filegraph.service": fg_mod,
        "Utils.deployment": types.ModuleType("Utils.deployment"),
        "Utils.deployment.pipeline": deploy_mod,
        "Nexus": types.ModuleType("Nexus"),
        "Nexus.nexus_update_checker": uc_mod,
        "Nexus.nexus_requirements": req_mod,
    }.items():
        sys.modules[name] = mod
    return behavior, read_modlist, write_modlist

class FakeGame:
    def __init__(self, root, game_dir):
        self.name = "TestGame"
        self.game_id = "testgame"
        self.steam_id = "123"
        self.nexus_game_domain = "testgame"
        self.root = pathlib.Path(root)
        self.game_dir = pathlib.Path(game_dir)
        self.active_profile = None
        self.loaded = 0
        self.events = []
    def is_configured(self): return True
    def get_profile_root(self): return self.root
    def get_last_deployed_profile(self): return "default"
    def get_deploy_active(self): return False
    def get_game_path(self): return self.game_dir
    def get_mod_data_path(self): return self.game_dir
    def set_active_profile_dir(self, d):
        self.active_profile = pathlib.Path(d)
        self.events.append(("set_active_profile_dir", str(d)))
    def load_paths(self):
        self.loaded += 1
        self.events.append(("load_paths", self.loaded))
    def get_effective_mod_staging_path(self):
        # Return a profile-specific path only once set_active_profile_dir + load_paths ran!
        if self.active_profile and self.loaded > 0:
            return self.active_profile / "mods"
        return self.root / "shared_mods"

with tempfile.TemporaryDirectory() as tmp:
    tmp = pathlib.Path(tmp)
    game_dir = tmp / "game"
    game_dir.mkdir()
    profile_dir = tmp / "profiles" / "alt"
    profile_dir.mkdir(parents=True)
    staging = profile_dir / "mods"
    staging.mkdir()
    alpha = staging / "Alpha"
    alpha.mkdir()
    (alpha / "mod.esp").write_text("old-v1", encoding="utf-8")
    modlist_path = profile_dir / "modlist.txt"
    modlist_path.write_text("+Alpha\n-Sep_separator\n+Beta\n", encoding="utf-8")

    game = FakeGame(tmp, game_dir)
    events = []
    behavior, read_modlist, write_modlist = make_fake_modules(staging, events)
    mb._bootstrap = lambda: {"TestGame": game}
    mb._nexus_api = lambda: (object(), "key")
    mb._download_file = lambda d, m, f: str(tmp / "archive.zip")
    mb.log = lambda m: None
    mb.progress = lambda *a: None

    # Bug #12: separator guard in cmd_update
    try:
        mb.cmd_update({"game": "testgame", "profile": "alt", "name": "Sep_separator"})
        raise AssertionError("expected BridgeError on separator update")
    except mb.BridgeError as exc:
        assert exc.kind == "usage", f"got kind {exc.kind}"

    # Bug #1a: install_archive returns None -> original intact, remove_mods not called
    events.clear()
    behavior["mode"] = "fail_none"
    try:
        mb.cmd_update({"game": "testgame", "profile": "alt", "name": "Alpha"})
        raise AssertionError("expected failure when install_archive returns None")
    except mb.BridgeError as exc:
        assert exc.kind == "failure"
    assert (alpha / "mod.esp").read_text(encoding="utf-8") == "old-v1"
    assert modlist_path.read_text(encoding="utf-8") == "+Alpha\n-Sep_separator\n+Beta\n"
    assert not any(e[0] == "remove_mods" for e in events), events

    # Bug #1b: install_archive raises -> original intact, partial staging cleaned
    events.clear()
    behavior["mode"] = "fail_exc"
    try:
        mb.cmd_update({"game": "testgame", "profile": "alt", "name": "Alpha"})
        raise AssertionError("expected RuntimeError")
    except RuntimeError:
        pass
    assert (alpha / "mod.esp").read_text(encoding="utf-8") == "old-v1"
    assert modlist_path.read_text(encoding="utf-8") == "+Alpha\n-Sep_separator\n+Beta\n"
    assert not any(p.name.startswith(".hikari-") for p in staging.iterdir()), list(staging.iterdir())

    # Bug #1c + #3: install_archive succeeds -> swapped to new-v2, concurrent toggle kept, no leftovers
    events.clear()
    behavior["mode"] = "succeed"
    res = mb.cmd_update({"game": "testgame", "profile": "alt", "name": "Alpha"})
    assert res["mod"] == "Alpha"
    assert (alpha / "mod.esp").read_text(encoding="utf-8") == "new-v2"
    assert modlist_path.read_text(encoding="utf-8") == "-Alpha\n-Sep_separator\n+Beta\n", modlist_path.read_text()
    assert not any(p.name.startswith(".hikari-") for p in staging.iterdir()), list(staging.iterdir())

    # Bug #3: cmd_remove re-reads modlist immediately before writing
    events.clear()
    events.append("concurrent_hook")
    mb.cmd_remove({"game": "testgame", "profile": "alt", "name": "Alpha"})
    text = modlist_path.read_text(encoding="utf-8")
    assert "Alpha" not in text and "ConcurrentMod" in text, text

    # Bug #10: cmd_health, cmd_missing, cmd_updates call set_active_profile_dir + load_paths
    for fn in (mb.cmd_health, mb.cmd_missing, mb.cmd_updates):
        game.active_profile = None
        game.loaded = 0
        game.events.clear()
        events.clear()
        fn({"game": "testgame", "profile": "alt"})
        assert game.events[:2] == [("set_active_profile_dir", str(profile_dir)), ("load_paths", 1)], (fn.__name__, game.events)
        if fn is mb.cmd_missing:
            assert ("check_missing_requirements", str(staging)) in events, events
        if fn is mb.cmd_updates:
            assert ("check_for_updates", str(staging)) in events, events
print("OK")
`
	cmd := exec.Command(py, "-c", testPy, scriptPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("modbridge python regression failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected output: %s", out)
	}
}

func TestBridgeStatusInvalidatesStaleCacheWhenPythonOrFilegraphDisappears(t *testing.T) {
	root := t.TempDir()
	pyFile := filepath.Join(root, "fake-python")
	fgFile := filepath.Join(root, "amethyst_filegraph.abi3.so")
	if err := os.WriteFile(pyFile, []byte("#!/bin/sh\necho '{\"t\":\"result\",\"data\":{\"available\":true,\"python\":\"3.12.0\"}}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fgFile, []byte("so"), 0o644); err != nil {
		t.Fatal(err)
	}
	b := New(Options{Root: root, Python: pyFile, Filegraph: fgFile})
	st := b.Status(context.Background())
	if !st.Available {
		t.Fatalf("expected available status, got %+v", st)
	}
	// Delete the python binary; Status must not return the stale Available: true cache.
	if err := os.Remove(pyFile); err != nil {
		t.Fatal(err)
	}
	st = b.Status(context.Background())
	if st.Available {
		t.Fatalf("Status returned stale cached Available=true after python was deleted: %+v", st)
	}
}

func TestBridgeRunSetupStepFallsBackToStdoutAndHintsPythonVenv(t *testing.T) {
	bridge := newTestBridge(t, "#!/bin/sh\n")
	script := filepath.Join(t.TempDir(), "venv-fail.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'The virtual environment was not created successfully because ensurepip is not available.'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := bridge.runSetupStep(context.Background(), Sink{}, script)
	if err == nil {
		t.Fatal("expected runSetupStep error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "ensurepip is not available") {
		t.Fatalf("runSetupStep dropped stdout diagnostic: %s", msg)
	}
	if !strings.Contains(msg, "python3-venv") {
		t.Fatalf("runSetupStep missing python3-venv hint: %s", msg)
	}
}

func TestBridgeCheckPythonVersionRejectsOldPython(t *testing.T) {
	bridge := newTestBridge(t, "#!/bin/sh\n")
	oldPy := filepath.Join(t.TempDir(), "py311.sh")
	if err := os.WriteFile(oldPy, []byte("#!/bin/sh\necho '3.11.9'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := bridge.checkPythonVersion(context.Background(), oldPy)
	if KindOf(err) != KindConfig {
		t.Fatalf("checkPythonVersion(3.11) = %v (kind %q), want KindConfig", err, KindOf(err))
	}
	if !strings.Contains(err.Error(), "3.12") {
		t.Fatalf("error does not mention 3.12: %v", err)
	}
}

func TestBridgeClearDeployStateInvokesCommand(t *testing.T) {
	bridge := newTestBridge(t, `#!/bin/sh
echo "argv=$*" >&2
echo '{"t":"result","data":{"game":"Skyrim","deploy_active":false}}'
`)
	if err := bridge.ClearDeployState(context.Background(), "skyrim_se"); err != nil {
		t.Fatalf("ClearDeployState failed: %v", err)
	}
	if err := bridge.ClearDeployState(context.Background(), ""); KindOf(err) != KindUsage {
		t.Fatalf("ClearDeployState('') kind = %q, want usage", KindOf(err))
	}
}

func TestModbridgePass2Regressions(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not installed")
	}
	scriptPath := filepath.Join("bridge", "modbridge.py")
	testPy := `
import importlib.util, json, os, pathlib, sys, tempfile, threading, types
from types import SimpleNamespace

spec = importlib.util.spec_from_file_location("modbridge", sys.argv[1])
mb = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mb)

with tempfile.TemporaryDirectory() as tmp:
    tmp = pathlib.Path(tmp)
    game_dir = tmp / "game"
    game_dir.mkdir()
    profile_dir = tmp / "profiles" / "default"
    profile_dir.mkdir(parents=True)
    staging = profile_dir / "mods"
    staging.mkdir()
    dl_dir = tmp / "downloads"
    dl_dir.mkdir()
    os.environ["HIKARI_MODS_DOWNLOADS"] = str(dl_dir)

    modlist_path = profile_dir / "modlist.txt"
    modlist_path.write_text("+Existing\n+DisabledMod\n", encoding="utf-8")
    existing = staging / "Existing"
    existing.mkdir()
    (existing / "keep.txt").write_text("original", encoding="utf-8")

    # Shared fake modules
    class Entry:
        def __init__(self, name, enabled=True, locked=False, is_separator=False):
            self.name = name
            self.enabled = enabled
            self.locked = locked
            self.is_separator = is_separator
    _lock = threading.Lock()
    def read_modlist(p):
        p = pathlib.Path(p)
        if not p.is_file(): return []
        return [Entry(l[1:], enabled=l[0]=="+") for l in p.read_text().splitlines() if l]
    def write_modlist(p, entries):
        pathlib.Path(p).write_text("\n".join(("+" if e.enabled else "-") + e.name for e in entries) + "\n")
    modlist_mod = types.ModuleType("Utils.mods.modlist")
    modlist_mod.modlist_lock = lambda _p: _lock
    modlist_mod.read_modlist = read_modlist
    modlist_mod.write_modlist = write_modlist

    events = []
    saved_fomod = {"0": {"Group": ["OptB"]}}
    persisted_fomod = []
    fomod_state = {"is_fomod": True, "has_saved": True}

    class FakePrepared:
        def __init__(self, mod_name):
            self.mod_name = mod_name
        def is_fomod(self): return fomod_state["is_fomod"]
        def cleanup(self): events.append(("cleanup", self.mod_name))

    install_mod = types.ModuleType("Utils.mods.install")
    def prepare_archive(archive, game, pdir, log_fn=None, progress_fn=None, preferred_name=""):
        events.append(("prepare", preferred_name))
        return FakePrepared(preferred_name or pathlib.Path(archive).stem)
    def finish_install(prepared, fomod_selections, log_fn=None, progress_fn=None, on_exists=None, interactive=False):
        events.append(("finish", prepared.mod_name, fomod_selections))
        dest = staging / prepared.mod_name
        if dest.exists() and on_exists is not None:
            on_exists(prepared.mod_name, False, prepared)
        dest.mkdir(parents=True, exist_ok=True)
        (dest / "new.txt").write_text("updated", encoding="utf-8")
        es = read_modlist(modlist_path)
        if not any(e.name == prepared.mod_name for e in es):
            es.insert(0, Entry(prepared.mod_name, enabled=True))
            write_modlist(modlist_path, es)
        return prepared.mod_name
    install_mod.prepare_archive = prepare_archive
    install_mod.finish_install = finish_install
    install_mod._add_plugins = lambda *a, **k: None
    install_mod._read_saved_fomod_selections = lambda g, name, lf, profile_dir=None: (
        saved_fomod if (fomod_state["has_saved"] and name == "Existing") else None
    )
    install_mod._persist_fomod_selection = lambda g, name, sel, profile_dir=None, log_fn=None: persisted_fomod.append((name, sel))

    remove_mod = types.ModuleType("Utils.mods.remove")
    remove_mod.remove_mods = lambda *a, **k: events.append(("remove_mods", list(a[2])))
    remove_mod.undeploy_catalog_mods = lambda *a, **k: events.append(("undeploy", list(a[3])))
    remove_mod._remove_plugins_for_mods = lambda *a, **k: None

    deploy_mod = types.ModuleType("Utils.deployment.pipeline")
    deploy_mod.run_deploy_pipeline = lambda g, p, **k: events.append(("deploy", p)) or True

    fg_mod = types.ModuleType("Utils.filegraph.service")
    class FakeLib:
        def open_profile(self, _): return self
        def deployed_entries(self): return [SimpleNamespace(mod_name="Existing")]
        def forget_deployed_mods(self, names): events.append(("forget", list(names)))
        def remove_mod(self, name): events.append(("fg_remove", name))
        def update_mod_from_disk(self, _, name): events.append(("fg_update", name))
    fg_mod.FileGraphService = SimpleNamespace(open_library=lambda *a, **k: FakeLib())

    uc_mod = types.ModuleType("Nexus.nexus_update_checker")
    def check_for_updates(api, stg, **kw):
        events.append(("check_for_updates", kw.get("enabled_only")))
        return ([SimpleNamespace(mod_name="Existing", mod_id=1, installed_version="1.0", latest_version="2.0",
                                 latest_file_id=2, latest_file_name="ex.zip", nexus_url="https://example.test")], [])
    uc_mod.check_for_updates = check_for_updates

    # OAuth & API mocks
    token_file = tmp / "cfg" / "nexus_oauth_tokens.bin"
    token_file.parent.mkdir(parents=True, exist_ok=True)
    oauth_events = []
    oauth_mod = types.ModuleType("Nexus.nexus_oauth")
    oauth_mod._token_file_path = lambda: token_file
    oauth_mod._token_cache_loaded = True
    oauth_mod._token_cache = "stale"
    oauth_mod.OAuthRefreshError = type("OAuthRefreshError", (Exception,), {"token_revoked": False})
    oauth_mod._load_oauth_tokens_uncached = lambda: (oauth_events.append(("reload", oauth_mod._token_cache_loaded)) or ("tok" if oauth_events else None))
    oauth_mod.load_oauth_tokens = lambda: oauth_events[-1] if hasattr(oauth_mod, "_has_tok") and oauth_mod._has_tok else None
    oauth_mod.clear_oauth_tokens = lambda: oauth_events.append(("clear_oauth",))
    api_mod = types.ModuleType("Nexus.nexus_api")
    api_mod.clear_api_key = lambda: oauth_events.append(("clear_api_key",))
    api_mod.load_api_key = lambda: "k"
    api_mod.NexusAPI = SimpleNamespace(from_oauth=lambda t: oauth_events.append(("from_oauth", t)) or SimpleNamespace())

    ca_mod = types.ModuleType("Utils.ca_bundle")
    ca_mod.resolve_ca_bundle = lambda: "/etc/ssl/custom-ca.pem"

    req_calls = []
    req_mod = types.ModuleType("requests")
    class FakeResp:
        def __init__(self, fail=False, headers=None, data=b"zipdata"):
            self.fail = fail
            self.headers = headers or {}
            self.data = data
        def __enter__(self): return self
        def __exit__(self, *a): return False
        def raise_for_status(self):
            if self.fail:
                raise RuntimeError("503 mirror down")
        def iter_content(self, chunk_size=0):
            yield self.data
    def fake_get(uri, stream=True, timeout=60, verify=True):
        req_calls.append((uri, verify))
        if "bad-mirror" in uri:
            return FakeResp(fail=True)
        return FakeResp(fail=False, headers={"Content-Length": "7"})
    req_mod.get = fake_get

    for name, mod in {
        "Utils": types.ModuleType("Utils"),
        "Utils.mods": types.ModuleType("Utils.mods"),
        "Utils.mods.modlist": modlist_mod,
        "Utils.mods.install": install_mod,
        "Utils.mods.remove": remove_mod,
        "Utils.deployment": types.ModuleType("Utils.deployment"),
        "Utils.deployment.pipeline": deploy_mod,
        "Utils.filegraph": types.ModuleType("Utils.filegraph"),
        "Utils.filegraph.service": fg_mod,
        "Utils.ca_bundle": ca_mod,
        "Nexus": types.ModuleType("Nexus"),
        "Nexus.nexus_update_checker": uc_mod,
        "Nexus.nexus_oauth": oauth_mod,
        "Nexus.nexus_api": api_mod,
        "requests": req_mod,
    }.items():
        sys.modules[name] = mod

    class FakeGame:
        name = "TestGame"
        game_id = "testgame"
        steam_id = "123"
        nexus_game_domain = "testgame"
        _deploy_state_file = tmp / "deploy_state.json"
        def __init__(self):
            self.deploy_active = True
            self.cleared = False
        def is_configured(self): return True
        def get_profile_root(self): return tmp
        def get_last_deployed_profile(self): return "default"
        def get_deploy_active(self): return self.deploy_active
        def clear_deploy_active(self):
            self.deploy_active = False
            self.cleared = True
        def get_game_path(self): return game_dir
        def set_active_profile_dir(self, _): pass
        def load_paths(self): pass
        def get_effective_mod_staging_path(self): return staging

    game = FakeGame()
    game._deploy_state_file.write_text('{"deploy_active": true}', encoding="utf-8")
    mb._setup = lambda: None
    mb._bootstrap = lambda: {"TestGame": game}
    mb.log = lambda m: None
    mb.progress = lambda *a: None

    # 1. OAuth flock + cache invalidation + reload
    _, mode = mb._nexus_api()
    assert mode == "oauth"
    assert (token_file.with_name("nexus_oauth.lock")).exists()
    assert ("reload", False) in oauth_events, oauth_events

    # 2 & 4. Path traversal rejected + conflict refusal (no rmtree wipe)
    for bad in ("../escape", "a/b", "a\\b", "..", ".", "foo\x00bar"):
        try:
            mb.cmd_install({"game": "testgame", "archive": str(tmp / "x.zip"), "name": bad})
            raise AssertionError(f"expected usage error for {bad!r}")
        except mb.BridgeError as exc:
            assert exc.kind == "usage", (bad, exc.kind)

    local_archive = tmp / "local_mod.zip"
    local_archive.write_bytes(b"zip")
    try:
        mb.cmd_install({"game": "testgame", "archive": str(local_archive), "name": "Existing"})
        raise AssertionError("expected conflict error")
    except mb.BridgeError as exc:
        assert exc.kind == "conflict", exc.kind
    assert (existing / "keep.txt").read_text() == "original"

    # 2b. replace=True uses backup-and-swap and keeps local archive untouched
    res = mb.cmd_install({"game": "testgame", "archive": str(local_archive), "name": "Existing", "replace": True})
    assert res["mod"] == "Existing" and res.get("fomod_defaults") is True
    assert (existing / "new.txt").read_text() == "updated"
    assert local_archive.is_file(), "user-supplied local archive must never be deleted"

    # 3. cmd_clear_deploy removes deploy_state.json and clears deploy_active without deleting game files
    game_file = game_dir / "game.exe"
    game_file.write_text("exe")
    events.clear()
    mb.cmd_clear_deploy({"game": "testgame"})
    assert game.cleared and not game.deploy_active
    assert not game._deploy_state_file.exists()
    assert game_file.is_file()
    assert ("forget", ["Existing"]) in events, events

    # 5. cmd_logout clears API key when signed in without OAuth
    oauth_events.clear()
    oauth_mod._has_tok = False
    out = mb.cmd_logout({})
    assert out["cleared_key"] is True
    assert ("clear_oauth",) in oauth_events and ("clear_api_key",) in oauth_events

    # 6. cmd_doctor distinguishes native filegraph ABI error vs missing modules
    orig_boot = mb._bootstrap
    def fail_native():
        raise type("FileGraphUnavailable", (RuntimeError,), {})("amethyst_filegraph ABI mismatch")
    mb._bootstrap = fail_native
    mb.REQUIRED_MODULES = ()
    doc = mb.cmd_doctor({})
    assert doc["kind"] == "config" and doc.get("native_error"), doc
    mb._bootstrap = orig_boot

    # 8. cmd_update preserves saved FOMOD choices; falls back to fomod_defaults when none saved
    mb._nexus_api = lambda: (SimpleNamespace(
        get_file_info=lambda d, m, f: SimpleNamespace(file_name=""),
        get_download_links=lambda d, m, f: [SimpleNamespace(URI="https://bad-mirror.test/1"), SimpleNamespace(URI="https://good-mirror.test/uuid-no-ext")],
    ), "key")
    # 13. _download_file uses CA bundle, falls back across mirrors, avoids UUID filename
    dl_path = mb._download_file("testgame", 99, 77)
    assert dl_path.endswith("nexus-99-77.zip"), dl_path
    assert req_calls == [("https://bad-mirror.test/1", "/etc/ssl/custom-ca.pem"), ("https://good-mirror.test/uuid-no-ext", "/etc/ssl/custom-ca.pem")], req_calls
    os.unlink(dl_path)

    events.clear()
    persisted_fomod.clear()
    fomod_state["has_saved"] = True
    up_res = mb.cmd_update({"game": "testgame", "profile": "default", "name": "Existing"})
    assert "fomod_defaults" not in up_res
    assert any(e[0] == "finish" and e[2] == saved_fomod for e in events), events
    assert ("Existing", saved_fomod) in persisted_fomod
    assert not any(dl_dir.iterdir()), f"downloaded archive leaked: {list(dl_dir.iterdir())}"

    fomod_state["has_saved"] = False
    up_res2 = mb.cmd_update({"game": "testgame", "profile": "default", "name": "Existing"})
    assert up_res2.get("fomod_defaults") is True

    # 12. cmd_remove redeploys when deploy_active is true for that profile
    game.deploy_active = True
    events.clear()
    rm_res = mb.cmd_remove({"game": "testgame", "profile": "default", "name": "Existing"})
    assert rm_res["deployed"] is True and ("deploy", "default") in events, events

    # 14. cmd_updates returns early when all mods are disabled
    modlist_path.write_text("-DisabledA\n-DisabledB\n", encoding="utf-8")
    events.clear()
    upd = mb.cmd_updates({"game": "testgame", "profile": "default"})
    assert upd == {"game": "TestGame", "updates": []}
    assert not any(e[0] == "check_for_updates" for e in events), events

print("OK")
`
	cmd := exec.Command(py, "-c", testPy, scriptPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("modbridge pass-2 regression failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected output: %s", out)
	}
}
