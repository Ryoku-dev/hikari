package slsteam

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestParseProcEnviron(t *testing.T) {
	raw := []byte("HOME=/home/u\x00XDG_RUNTIME_DIR=/run/user/1000\x00EMPTY=\x00BROKEN\x00=noname\x00HOME=/second\x00WITH=eq=sign")
	env := parseProcEnviron(raw)
	if env["HOME"] != "/home/u" {
		t.Fatalf("HOME = %q, want first entry to win", env["HOME"])
	}
	if env["XDG_RUNTIME_DIR"] != "/run/user/1000" {
		t.Fatalf("XDG_RUNTIME_DIR = %q", env["XDG_RUNTIME_DIR"])
	}
	if env["EMPTY"] != "" {
		t.Fatalf("EMPTY = %q", env["EMPTY"])
	}
	if env["WITH"] != "eq=sign" {
		t.Fatalf("WITH = %q", env["WITH"])
	}
	if _, ok := env["BROKEN"]; ok {
		t.Fatal("malformed entry without '=' accepted")
	}
	if _, ok := env[""]; ok {
		t.Fatal("empty key accepted")
	}
}

func TestRuntimeBaseFromEnv(t *testing.T) {
	got, err := runtimeBaseFromEnv("/run/user/1000", "/home/u")
	if err != nil || got != "/run/user/1000/SLSsteam" {
		t.Fatalf("absolute XDG: %q, %v", got, err)
	}
	// trailing slash gets cleaned
	got, err = runtimeBaseFromEnv("/run/user/1000/", "/home/u")
	if err != nil || got != "/run/user/1000/SLSsteam" {
		t.Fatalf("XDG with slash: %q, %v", got, err)
	}
	got, err = runtimeBaseFromEnv("relative", "/home/u")
	if err != nil || got != "/home/u/.cache/SLSsteam" {
		t.Fatalf("relative XDG fallback: %q, %v", got, err)
	}
	if _, err := runtimeBaseFromEnv("", "relative-home"); err == nil {
		t.Fatal("relative HOME accepted with relative XDG")
	}
}

func TestSelectSandboxedContractTarget(t *testing.T) {
	procs := []SteamProcess{
		{PID: 10, Comm: "steam", Injected: false},         // not injected
		{PID: 11, Comm: "steam", Injected: true},          // host namespace
		{PID: 12, Comm: "steamwebhelper", Injected: true}, // sandbox helper
		{PID: 13, Comm: "steam", Injected: true},          // sandbox client
		{PID: 14, Comm: "srt-launcher-service", Injected: true},
	}
	sameNS := func(pid int) bool { return pid == 11 || pid == 14 }
	environ := func(pid int) ([]byte, bool) {
		switch pid {
		case 11:
			return []byte("XDG_RUNTIME_DIR=/run/user/1000\x00HOME=/home/u"), true
		case 12:
			return []byte("XDG_RUNTIME_DIR=/run/user/1000\x00HOME=/home/u"), true
		case 13:
			return []byte("XDG_RUNTIME_DIR=\x00HOME=/home/u"), true
		default:
			return nil, false
		}
	}
	rootOK := func(root string) bool { return root == "/proc/13/root" || root == "/proc/12/root" }

	target, ok := selectSandboxedContractTarget(procs, sameNS, environ, rootOK)
	if !ok {
		t.Fatal("sandboxed injected client not selected")
	}
	if target.Root != "/proc/13/root" {
		t.Fatalf("root = %q, want main steam process /proc/13/root", target.Root)
	}
	if target.Base != "/home/u/.cache/SLSsteam" {
		t.Fatalf("base = %q, want process HOME fallback", target.Base)
	}

	// no main steam client: steamwebhelper still counts
	noMain := []SteamProcess{procs[2]}
	sameNS = func(int) bool { return false }
	environ = func(pid int) ([]byte, bool) {
		return []byte("XDG_RUNTIME_DIR=/run/user/1000\x00HOME=/home/u"), pid == 12
	}
	rootOK = func(root string) bool { return root == "/proc/12/root" }
	target, ok = selectSandboxedContractTarget(noMain, sameNS, environ, rootOK)
	if !ok || target.Root != "/proc/12/root" || target.Base != "/run/user/1000/SLSsteam" {
		t.Fatalf("helper target = %+v, ok=%v", target, ok)
	}

	// same-namespace or inaccessible roots resolve to nothing
	if _, ok := selectSandboxedContractTarget(procs[:2], sameNS, environ, rootOK); ok {
		t.Fatal("same-namespace or uninjected process selected as sandboxed")
	}
}

func TestContractTargetValidation(t *testing.T) {
	good := ContractTarget{Base: "/run/user/1000/SLSsteam"}
	if err := good.validate(); err != nil {
		t.Fatalf("host target rejected: %v", err)
	}
	sandboxed := ContractTarget{Root: "/proc/158095/root", Base: "/home/u/.cache/SLSsteam"}
	if err := sandboxed.validate(); err != nil {
		t.Fatalf("sandbox target rejected: %v", err)
	}
	bad := []ContractTarget{
		{Base: ""},
		{Base: "relative/path"},
		{Base: "/run/../etc"},
		{Base: "/run/user/1000/SLSsteam/"},
		{Root: "/tmp/root", Base: "/run/user/1000/SLSsteam"},
		{Root: "/proc/self/root", Base: "/run/user/1000/SLSsteam"},
		{Root: "/proc//root", Base: "/run/user/1000/SLSsteam"},
		{Root: "/proc/12/root/extra", Base: "/run/user/1000/SLSsteam"},
	}
	for _, target := range bad {
		if err := target.validate(); err == nil {
			t.Fatalf("invalid target accepted: %+v", target)
		}
		if _, err := ContractPathFor(target); err == nil {
			t.Fatalf("ContractPathFor accepted invalid target: %+v", target)
		}
	}
}

func TestPrepareAndWriteContractThroughProcessRoot(t *testing.T) {
	isolateRuntime(t)
	// /proc/<pid>/root is how the host reaches a sandboxed client's private
	// runtime dir; use our own root so no mount namespace is needed.
	dir := t.TempDir()
	root := "/proc/" + strconv.Itoa(os.Getpid()) + "/root"
	target := ContractTarget{Root: root, Base: filepath.Join(dir, "SLSsteam")}
	path, err := PrepareContractFor(target)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := root + filepath.Join(dir, "SLSsteam") + "/api"
	if path != filepath.Clean(wantPrefix) {
		t.Fatalf("contract path = %q, want %q", path, filepath.Clean(wantPrefix))
	}
	if err := WriteInstallFor(target, "1002"); err != nil {
		t.Fatal(err)
	}
	// /proc/self/root lands on the same host-visible file
	hostPath := filepath.Join(dir, "SLSsteam", "api")
	b, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "install|1002|0\n" {
		t.Fatalf("contract = %q", b)
	}
	if err := ClearContractFor(target); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(b)) != "" {
		t.Fatalf("cleared contract = %q", b)
	}
	// non-private replacement still applies through the process root
	if err := os.Chmod(hostPath, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareContractFor(target); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("recreated contract mode = %v, want 0600", fi.Mode())
	}
}

func TestContractBaseFromLink(t *testing.T) {
	base, ok := contractBaseFromLink("/run/user/1000/SLSsteam/api")
	if !ok || base != "/run/user/1000/SLSsteam" {
		t.Fatalf("base = %q ok=%v", base, ok)
	}
	base, ok = contractBaseFromLink("/home/u/.cache/SLSsteam/api")
	if !ok || base != "/home/u/.cache/SLSsteam" {
		t.Fatalf("fallback base = %q ok=%v", base, ok)
	}
	for _, link := range []string{
		"/run/user/1000/SLSsteam/api (deleted)",
		"relative/SLSsteam/api",
		"/run/user/1000/SLSsteam/other",
		"/run/user/1000/Other/api",
		"/run/user/1000/SLSsteam/../SLSsteam/api",
	} {
		if _, ok := contractBaseFromLink(link); ok {
			t.Fatalf("invalid contract link accepted: %q", link)
		}
	}
}
