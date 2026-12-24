package slsteam

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// SteamProcess is one same-user Steam process from /proc.
type SteamProcess struct {
	PID      int    `json:"pid"`
	Comm     string `json:"comm"`
	Injected bool   `json:"injected"`
}

func steamProcessCommsMatch(name string) bool {
	return name == "steam" || name == "steamwebhelper"
}

// SteamProcesses scans /proc for same-user Steam procs and marks which ones
// have SLSsteam.so injected.
func SteamProcesses() []SteamProcess {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	var out []SteamProcess
	for _, e := range entries {
		if !e.IsDir() || !isDigits(e.Name()) {
			continue
		}
		pid := e.Name()
		info, err := os.Stat("/proc/" + pid)
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid {
			continue
		}
		commB, err := os.ReadFile("/proc/" + pid + "/comm")
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commB))
		if !steamProcessCommsMatch(comm) {
			continue
		}
		out = append(out, SteamProcess{
			PID:      atoi(pid),
			Comm:     comm,
			Injected: processInjected(pid),
		})
	}
	return out
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0
		}
		n = n*10 + int(s[i]-'0')
	}
	return n
}

func processInjected(pid string) bool {
	if env, err := os.ReadFile("/proc/" + pid + "/environ"); err == nil {
		if strings.Contains(string(env), "SLSsteam.so") {
			return true
		}
	}
	if maps, err := os.ReadFile("/proc/" + pid + "/maps"); err == nil {
		if strings.Contains(string(maps), "SLSsteam.so") {
			return true
		}
	}
	return false
}

// parseProcEnviron reads KEY=VALUE from /proc/<pid>/environ. first one wins,
// like libc getenv.
func parseProcEnviron(data []byte) map[string]string {
	vals := make(map[string]string)
	for _, entry := range strings.Split(string(data), "\x00") {
		if entry == "" {
			continue
		}
		key, value, ok := strings.Cut(entry, "=")
		if !ok || key == "" {
			continue
		}
		if _, seen := vals[key]; !seen {
			vals[key] = value
		}
	}
	return vals
}

func readProcEnviron(pid int) ([]byte, bool) {
	data, err := os.ReadFile("/proc/" + itoa(pid) + "/environ")
	if err != nil {
		return nil, false
	}
	return data, true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	if n < 0 {
		return "-" + itoa(-n)
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func sameMountNamespace(pid int) bool {
	self, err := os.Stat("/proc/self/ns/mnt")
	if err != nil {
		return true
	}
	other, err := os.Stat("/proc/" + itoa(pid) + "/ns/mnt")
	if err != nil {
		return true
	}
	return os.SameFile(self, other)
}

func procRootAccessible(root string) bool {
	fi, err := os.Stat(root)
	return err == nil && fi.IsDir()
}

// selectSandboxedContractTarget handles an injected client in another mount
// namespace (pressure-vessel). main steam beats helpers. deps are injected so
// tests don't need a real sandbox.
func selectSandboxedContractTarget(
	procs []SteamProcess,
	sameNS func(int) bool,
	environ func(int) ([]byte, bool),
	rootOK func(string) bool,
) (ContractTarget, bool) {
	var fallback ContractTarget
	haveFallback := false
	for _, p := range procs {
		if !p.Injected || p.Comm != "steam" && p.Comm != "steamwebhelper" {
			continue
		}
		if sameNS(p.PID) {
			continue
		}
		raw, ok := environ(p.PID)
		if !ok {
			continue
		}
		env := parseProcEnviron(raw)
		base, err := runtimeBaseFromEnv(env["XDG_RUNTIME_DIR"], env["HOME"])
		if err != nil {
			continue
		}
		root := "/proc/" + itoa(p.PID) + "/root"
		if !rootOK(root) {
			continue
		}
		target := ContractTarget{Root: root, Base: base}
		if p.Comm == "steam" {
			return target, true
		}
		if !haveFallback {
			fallback = target
			haveFallback = true
		}
	}
	return fallback, haveFallback
}

// contractBaseFromLink pulls the runtime dir from an open fd link like
// /run/user/1000/SLSsteam/api; anything outside an absolute SLSsteam dir is
// rejected.
func contractBaseFromLink(link string) (string, bool) {
	if !filepath.IsAbs(link) || filepath.Clean(link) != link {
		return "", false
	}
	if filepath.Base(link) != "api" || filepath.Base(filepath.Dir(link)) != "SLSsteam" {
		return "", false
	}
	return filepath.Dir(link), true
}

// contractBaseFromProcessFD finds the API contract fd a Steam process holds
// open for the watcher, as seen in its mount namespace.
func contractBaseFromProcessFD(pid int) (string, bool) {
	fdDir := "/proc/" + itoa(pid) + "/fd"
	entries, err := os.ReadDir(fdDir)
	if err != nil {
		return "", false
	}
	for _, entry := range entries {
		link, err := os.Readlink(fdDir + "/" + entry.Name())
		if err != nil {
			continue
		}
		if base, ok := contractBaseFromLink(link); ok {
			return base, true
		}
	}
	return "", false
}

// ActiveAPIContractTarget finds the injected Steam process with the API
// command file open for its watcher. that open fd is the real "ready" signal,
// and the path is relative to its mount namespace.
func ActiveAPIContractTarget() (ContractTarget, bool) {
	var fallback ContractTarget
	haveFallback := false
	for _, p := range SteamProcesses() {
		if !p.Injected || p.Comm != "steam" && p.Comm != "steamwebhelper" {
			continue
		}
		base, ok := contractBaseFromProcessFD(p.PID)
		if !ok {
			continue
		}
		root := ""
		if !sameMountNamespace(p.PID) {
			root = "/proc/" + itoa(p.PID) + "/root"
		}
		target := ContractTarget{Root: root, Base: base}
		if err := target.validate(); err != nil {
			continue
		}
		if p.Comm == "steam" {
			return target, true
		}
		if !haveFallback {
			fallback = target
			haveFallback = true
		}
	}
	return fallback, haveFallback
}

// ActiveContractTarget resolves the contract in the injected client's mount
// namespace. pressure-vessel gives Steam a private /run tmpfs, so the host path
// and the watched path are different files; /proc/<pid>/root reaches the
// client's copy. without a sandboxed client it falls back to our namespace.
func ActiveContractTarget() (ContractTarget, error) {
	if target, ok := ActiveAPIContractTarget(); ok {
		return target, nil
	}
	if target, ok := selectSandboxedContractTarget(
		SteamProcesses(),
		sameMountNamespace,
		readProcEnviron,
		procRootAccessible,
	); ok {
		return target, nil
	}
	return HostContractTarget()
}

// SteamRunning reports whether Steam is running and whether any of it is
// injected.
func SteamRunning() (running, injected bool) {
	procs := SteamProcesses()
	for _, p := range procs {
		running = true
		if p.Injected {
			injected = true
		}
	}
	return running, injected
}

// StartSteam launches Steam detached through the slsteam-moon wrapper (or plain
// steam). caller polls SteamRunning for injection.
func StartSteam(ctx context.Context) error {
	bin, err := SteamBinary()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer devnull.Close()
	cmd := exec.Command(bin)
	cmd.Stdin = devnull
	cmd.Stdout = devnull
	cmd.Stderr = devnull
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start Steam via %s: %w", bin, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

const slsteamShimTag = "# slsteam-moon system launcher shim"

func executableFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode().Perm()&0o111 != 0
}

// isOwnSteamLauncher spots slsteam-moon's wrapper and its re-exec shim.
// shutting Steam down through either recurses or triggers wrapper side effects,
// so StopSteam skips them.
func isOwnSteamLauncher(path, wrapper string) bool {
	clean := filepath.Clean(path)
	if wrapper != "" {
		w := filepath.Clean(wrapper)
		if resolved, err := filepath.EvalSymlinks(w); err == nil {
			w = resolved
		}
		c := clean
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			c = resolved
		}
		if c == w || clean == filepath.Clean(wrapper) {
			return true
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 4096)
	n, _ := f.Read(buf)
	lines := strings.SplitN(string(buf[:n]), "\n", 4)
	for i, line := range lines {
		if i >= 3 {
			break
		}
		if strings.Contains(line, slsteamShimTag) {
			return true
		}
	}
	return false
}

func steamShutdownCandidates() []string {
	var out []string
	out = append(out, "/usr/games/steam", "/usr/bin/steam", "/usr/local/bin/steam", "/usr/lib/steam/steam")
	if p, err := exec.LookPath("steam"); err == nil {
		out = append(out, p)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out,
			filepath.Join(home, ".local", "share", "Steam", "steam.sh"),
			filepath.Join(home, ".steam", "steam", "steam.sh"),
			filepath.Join(home, ".steam", "debian-installation", "steam.sh"),
		)
	}
	return out
}

func selectSteamShutdownLauncher(candidates []string, executable, own func(string) bool) string {
	for _, c := range candidates {
		if !executable(c) || own(c) {
			continue
		}
		return c
	}
	return ""
}

// StopSteam asks Steam to quit, then TERM/KILLs leftovers if it lingers.
func StopSteam(ctx context.Context) error {
	if running, _ := SteamRunning(); !running {
		return nil
	}
	wrapper, _ := Wrapper()
	launcher := selectSteamShutdownLauncher(
		steamShutdownCandidates(),
		executableFile,
		func(p string) bool { return isOwnSteamLauncher(p, wrapper) },
	)
	if launcher != "" {
		shutCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		cmd := exec.CommandContext(shutCtx, launcher, "-shutdown")
		cmd.Stdin = nil
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		_ = cmd.Run()
		cancel()
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if running, _ := SteamRunning(); !running {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
	}
	for _, p := range SteamProcesses() {
		_ = syscall.Kill(p.PID, syscall.SIGTERM)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if running, _ := SteamRunning(); !running {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, p := range SteamProcesses() {
		_ = syscall.Kill(p.PID, syscall.SIGKILL)
	}
	time.Sleep(250 * time.Millisecond)
	if running, _ := SteamRunning(); running {
		return fmt.Errorf("Steam did not stop in time")
	}
	return nil
}
