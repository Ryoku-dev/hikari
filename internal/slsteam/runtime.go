package slsteam

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"hikari/internal/atomicfile"
)

// runtimeBaseFromEnv mirrors upstream RuntimeDir::resolveBase: absolute
// $XDG_RUNTIME_DIR -> $XDG_RUNTIME_DIR/SLSsteam, else $HOME/.cache/SLSsteam.
// never /tmp — every local user shares it.
func runtimeBaseFromEnv(xdg, home string) (string, error) {
	if strings.HasPrefix(xdg, "/") {
		return filepath.Join(xdg, "SLSsteam"), nil
	}
	if !strings.HasPrefix(home, "/") {
		return "", fmt.Errorf("cannot resolve a private runtime directory: HOME is not absolute")
	}
	return filepath.Join(home, ".cache", "SLSsteam"), nil
}

// RuntimeBase is SLSsteam's private runtime dir for this process.
func RuntimeBase() (string, error) {
	home, _ := os.UserHomeDir()
	return runtimeBaseFromEnv(os.Getenv("XDG_RUNTIME_DIR"), home)
}

// ContractTarget is where SLSsteam's API command file lives, relative to the
// process watching it. Root is "" for the host namespace; for a pressure-vessel
// Steam client it's /proc/<pid>/root, because its private /run tmpfs isn't
// reachable from the host.
type ContractTarget struct {
	Root string
	Base string
}

func validProcRoot(root string) bool {
	const prefix, suffix = "/proc/", "/root"
	if !strings.HasPrefix(root, prefix) || !strings.HasSuffix(root, suffix) {
		return false
	}
	pid := strings.TrimSuffix(strings.TrimPrefix(root, prefix), suffix)
	return pid != "" && isDigits(pid)
}

func (t ContractTarget) validate() error {
	if t.Base == "" || !filepath.IsAbs(t.Base) || filepath.Clean(t.Base) != t.Base {
		return fmt.Errorf("invalid SLSsteam runtime directory %q", t.Base)
	}
	if t.Root != "" && !validProcRoot(t.Root) {
		return fmt.Errorf("invalid Steam process root %q", t.Root)
	}
	return nil
}

func (t ContractTarget) basePath() string {
	if t.Root == "" {
		return t.Base
	}
	return filepath.Join(t.Root, t.Base)
}

func (t ContractTarget) contractPath() string {
	return filepath.Join(t.basePath(), "api")
}

// HostContractTarget is the contract target in our own mount namespace.
func HostContractTarget() (ContractTarget, error) {
	base, err := RuntimeBase()
	if err != nil {
		return ContractTarget{}, err
	}
	return ContractTarget{Base: base}, nil
}

// ContractPathFor returns target's contract path without touching disk.
// PrepareContractFor creates it.
func ContractPathFor(t ContractTarget) (string, error) {
	if err := t.validate(); err != nil {
		return "", err
	}
	return t.contractPath(), nil
}

// ContractPath is the host-namespace contract path, without touching disk.
func ContractPath() (string, error) {
	t, err := HostContractTarget()
	if err != nil {
		return "", err
	}
	return ContractPathFor(t)
}

func statOwnership(fi os.FileInfo) (uid uint32, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

func privateMode(fi os.FileInfo) bool {
	uid, ok := statOwnership(fi)
	if !ok {
		return false
	}
	return int(uid) == os.Geteuid() && fi.Mode().Perm()&0o077 == 0
}

func isPrivateDir(fi os.FileInfo) bool {
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false
	}
	return privateMode(fi)
}

func isPrivateFile(fi os.FileInfo) bool {
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return false
	}
	return privateMode(fi)
}

// ensurePrivateDir makes path a 0700 dir owned by us. a symlink, foreign owner
// or looser mode gets refused, not reused — whatever's inside might not be ours.
func ensurePrivateDir(path string) error {
	if path == "" {
		return errors.New("private runtime directory path is empty")
	}
	fi, err := os.Lstat(path)
	if err == nil {
		if !isPrivateDir(fi) {
			return fmt.Errorf("runtime directory %s is not a private directory owned by this user", path)
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	// best-effort parent: only ~/.cache usually needs creating, XDG_RUNTIME_DIR
	// exists already.
	if parent := filepath.Dir(path); parent != "" && parent != "." && parent != "/" {
		_ = os.Mkdir(parent, 0o700)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return err
	}
	// mkdir gets umasked, so chmod again.
	if err := os.Chmod(path, 0o700); err != nil {
		return err
	}
	fi, err = os.Lstat(path)
	if err != nil {
		return err
	}
	if !isPrivateDir(fi) {
		return fmt.Errorf("runtime directory %s is not private after creation", path)
	}
	return nil
}

func openNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	fd, err := syscall.Open(path, flag|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func fdIsPrivate(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	// f.Stat follows the fd, so a symlink can't be sitting here; still demand
	// a regular 0600 file of ours.
	return isPrivateFile(fi)
}

// PrepareContract prepares the host-namespace API command dir and file.
func PrepareContract() (string, error) {
	t, err := HostContractTarget()
	if err != nil {
		return "", err
	}
	return PrepareContractFor(t)
}

// PrepareContractFor makes the private API command dir and file for target:
// 0700 dir, 0600 regular file via O_EXCL|O_NOFOLLOW. an existing private file
// is reused; anything else gets replaced. the returned path is visible from
// our namespace (so it may carry a /proc/<pid>/root prefix).
func PrepareContractFor(t ContractTarget) (string, error) {
	if err := t.validate(); err != nil {
		return "", err
	}
	base := t.basePath()
	if err := ensurePrivateDir(base); err != nil {
		return "", err
	}
	path := filepath.Join(base, "api")

	f, err := openNoFollow(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL, 0o600)
	if err != nil && errors.Is(err, os.ErrExist) {
		f, err = openNoFollow(path, syscall.O_RDWR, 0)
		if err != nil {
			return "", fmt.Errorf("SLSsteam API contract file: %w", err)
		}
		if !fdIsPrivate(f) {
			_ = f.Close()
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return "", err
			}
			f, err = openNoFollow(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL, 0o600)
		}
	}
	if err != nil {
		return "", fmt.Errorf("cannot open SLSsteam API contract file: %w", err)
	}
	if !fdIsPrivate(f) {
		_ = f.Close()
		return "", fmt.Errorf("SLSsteam API contract file is not private")
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	return path, nil
}

func writeContractLineFor(t ContractTarget, line string) error {
	path, err := PrepareContractFor(t)
	if err != nil {
		return err
	}
	f, err := openNoFollow(path, syscall.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("cannot open SLSsteam API contract file: %w", err)
	}
	defer f.Close()
	if !fdIsPrivate(f) {
		return fmt.Errorf("SLSsteam API contract file is not private")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := f.WriteString(line); err != nil {
		return err
	}
	// truncate after writing: the watcher reads in place, and a shorter command
	// must not leave old bytes behind.
	if err := f.Truncate(int64(len(line))); err != nil {
		return err
	}
	return f.Sync()
}

// ClearContract blanks the host-namespace API command file.
func ClearContract() error {
	t, err := HostContractTarget()
	if err != nil {
		return err
	}
	return ClearContractFor(t)
}

// ClearContractFor blanks the file in target's namespace. upstream treats a
// blank line as a safe no-op, so this never launches or cancels anything.
func ClearContractFor(t ContractTarget) error {
	return writeContractLineFor(t, "\n")
}

// WriteInstall asks a host-namespace slsteam-moon client to install appID into
// its primary library (index 0).
func WriteInstall(appID string) error {
	return WriteInstallTo(appID, 0)
}

// WriteInstallTo writes install|<appID>|<library>\n to the host contract.
func WriteInstallTo(appID string, library int) error {
	t, err := HostContractTarget()
	if err != nil {
		return err
	}
	return WriteInstallToFor(t, appID, library)
}

// WriteInstallFor asks the client owning target's contract to install appID
// into library 0. written in place (no rename) — the upstream watcher watches
// the path.
func WriteInstallFor(t ContractTarget, appID string) error {
	return WriteInstallToFor(t, appID, 0)
}

// WriteInstallToFor writes install|<appID>|<library>\n to target's contract file.
func WriteInstallToFor(t ContractTarget, appID string, library int) error {
	appID = strings.TrimSpace(appID)
	if !isDigits(appID) {
		return fmt.Errorf("invalid Steam app id %q", appID)
	}
	if n, err := strconv.ParseUint(appID, 10, 32); err != nil || n == 0 {
		return fmt.Errorf("invalid Steam app id %q", appID)
	}
	if library < 0 {
		return fmt.Errorf("invalid Steam library index %d", library)
	}
	line := fmt.Sprintf("install|%s|%d\n", appID, library)
	return writeContractLineFor(t, line)
}

// EnableAPI turns on the API control channel in the active config.yaml and
// leaves every other line (ManifestPins included) alone.
func EnableAPI() (string, error) {
	cfgDir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(cfgDir, "config.yaml")
	if err := enableAPIAt(path); err != nil {
		return "", err
	}
	return path, nil
}

func enableAPIAt(path string) error {
	var lines []string
	if data, err := os.ReadFile(path); err == nil {
		content := string(data)
		if content != "" {
			content = strings.TrimSuffix(content, "\n")
			lines = strings.Split(content, "\n")
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	found := false
	for i, line := range lines {
		if isTopLevelAPI(line) {
			lines[i] = "API: yes"
			found = true
			break
		}
	}
	if !found {
		lines = append(lines, "API: yes")
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.Write(path, []byte(content))
}

func isTopLevelAPI(line string) bool {
	if line == "" || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
		return false
	}
	if !strings.HasPrefix(line, "API") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "API"))
	return strings.HasPrefix(rest, ":")
}

// SteamlessTools is the SteamStub (Steamless) helper presence. upstream probes
// <data>/tools/... and <data>/... for both the release layout and user-local
// mirror.
type SteamlessTools struct {
	Ready  bool   `json:"ready"`
	Script string `json:"script,omitempty"`
	Binary string `json:"binary,omitempty"`
}

func SteamlessStatus() SteamlessTools {
	var out SteamlessTools
	dataDir, err := DataDir()
	if err != nil {
		return out
	}
	for _, script := range []string{
		filepath.Join(dataDir, "tools", "steamstub-bypass", "run-steamless.sh"),
		filepath.Join(dataDir, "steamstub-bypass", "run-steamless.sh"),
	} {
		if st, err := os.Stat(script); err == nil && !st.IsDir() {
			out.Script = script
			break
		}
	}
	for _, dir := range []string{
		filepath.Join(dataDir, "tools", "steamless-bin"),
		filepath.Join(dataDir, "steamless-bin"),
	} {
		bin := filepath.Join(dir, "Steamless.CLI.exe")
		if st, err := os.Stat(bin); err == nil && !st.IsDir() {
			out.Binary = bin
			break
		}
	}
	out.Ready = out.Script != "" && out.Binary != ""
	return out
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
