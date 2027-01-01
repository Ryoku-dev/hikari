// Package slsteam bootstraps slsteam-moon (the SLSsteam fork that reads
// community .lua manifests) from its release mirror. no LuaTools/Lumen, no
// Discord account, no root.
//
// Install resolves the current release, checks sha256 and ELF class against
// the local Steam client, and runs the release's setup.sh install user-local
// under $HOME.
package slsteam

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"hikari/internal/ryoget"
)

// DefaultManifestURL is the slsteam-moon release manifest.
const DefaultManifestURL = "https://git.salamithecat.com/luatools-linux/jsdelivr/raw/branch/main/manifest.json"

// FallbackManifestURL is a second mirror of the same thing.
const FallbackManifestURL = "https://gitlab.com/rafiekun-lab/jsdelivr/-/raw/main/manifest.json"

// Release is one component of the mirror manifest. Path is relative to the
// manifest host, used to retry a failed asset download on the fallback mirror.
type Release struct {
	Tag    string `json:"tag"`
	Path   string `json:"path"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is the published release manifest.
type Manifest struct {
	Components map[string]Release `json:"components"`
}

// Status is the local slsteam-moon installation.
type Status struct {
	Installed       bool   `json:"installed"`
	Version         string `json:"version,omitempty"`
	Latest          string `json:"latest,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	SteamFound      bool   `json:"steam_found"`
	SteamRoot       string `json:"steam_root,omitempty"`
	DataDir         string `json:"data_dir"`
	ConfigDir       string `json:"config_dir"`
	Wrapper         string `json:"wrapper,omitempty"`
}

// Client resolves and installs slsteam-moon releases.
type Client struct {
	ManifestURL string
	FallbackURL string
	HTTP        *http.Client
	// SetupRunner overrides setup.sh (tests).
	SetupRunner func(ctx context.Context, setupPath, setupDir string, onLine func(string)) error
}

func New() *Client {
	return &Client{
		ManifestURL: DefaultManifestURL,
		FallbackURL: FallbackManifestURL,
		HTTP:        &http.Client{Timeout: 10 * time.Minute},
	}
}

// DataDir is ~/.local/share/SLSsteam, matching setup.sh's SLSDIR.
func DataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if v := os.Getenv("SLSSTEAM_DATA_HOME"); v != "" {
		return v, nil
	}
	return filepath.Join(home, ".local", "share", "SLSsteam"), nil
}

// ConfigDir is the SLSsteam profile dir (~/.config/SLSsteam). honours
// SLSSTEAM_CONFIG_HOME, then the running Steam client's own env (SLSsteam
// resolves its config from XDG_CONFIG_HOME/HOME there), then plain XDG.
func ConfigDir() (string, error) {
	if v := os.Getenv("SLSSTEAM_CONFIG_HOME"); v != "" {
		return v, nil
	}
	if dir, ok := steamProcessConfigDir(); ok {
		return dir, nil
	}
	if dir, ok := slsteamConfigDir(os.Getenv("XDG_CONFIG_HOME"), os.Getenv("HOME")); ok {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("cannot resolve SLSsteam config directory: HOME is not set")
	}
	return filepath.Join(home, ".config", "SLSsteam"), nil
}

// slsteamConfigDir mirrors upstream ConfigPath::slsteamConfigDir: nonempty
// XDG_CONFIG_HOME wins, else HOME/.config. an empty XDG must not become a
// root-level /SLSsteam.
func slsteamConfigDir(xdg, home string) (string, bool) {
	if xdg != "" {
		return filepath.Join(xdg, "SLSsteam"), true
	}
	if home != "" {
		return filepath.Join(home, ".config", "SLSsteam"), true
	}
	return "", false
}

type steamProcEnv struct {
	Comm     string
	Injected bool
	Env      map[string]string
}

// selectSteamProcessConfigDir picks the config dir the active client will read:
// main steam beats steamwebhelper, injected beats not.
func selectSteamProcessConfigDir(procs []steamProcEnv) (string, bool) {
	bestRank := -1
	bestDir := ""
	for _, p := range procs {
		if p.Comm != "steam" && p.Comm != "steamwebhelper" {
			continue
		}
		dir, ok := slsteamConfigDir(p.Env["XDG_CONFIG_HOME"], p.Env["HOME"])
		if !ok {
			continue
		}
		rank := 0
		if p.Comm == "steam" {
			rank += 2
		}
		if p.Injected {
			rank++
		}
		if rank > bestRank {
			bestRank = rank
			bestDir = dir
		}
	}
	if bestRank < 0 {
		return "", false
	}
	return bestDir, true
}

// steamProcessConfigDir scans /proc for a running same-user steam client and
// reads its config dir from its env. a 64-bit launcher can use a private
// XDG_CONFIG_HOME, and ~/.config/SLSsteam would be invisible to it.
func steamProcessConfigDir() (string, bool) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", false
	}
	uid := uint32(os.Getuid())
	var procs []steamProcEnv
	for _, e := range entries {
		if !e.IsDir() || !isDigits(e.Name()) {
			continue
		}
		pid := e.Name()
		info, err := os.Stat("/proc/" + pid)
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != uid {
			continue
		}
		commB, err := os.ReadFile("/proc/" + pid + "/comm")
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commB))
		if comm != "steam" && comm != "steamwebhelper" {
			continue
		}
		raw, err := os.ReadFile("/proc/" + pid + "/environ")
		if err != nil {
			continue
		}
		procs = append(procs, steamProcEnv{
			Comm:     comm,
			Injected: processInjected(pid),
			Env:      parseProcEnviron(raw),
		})
	}
	return selectSteamProcessConfigDir(procs)
}

// Wrapper is the slsteam-moon Steam launcher path, if installed.
func Wrapper() (string, bool) {
	dataDir, err := DataDir()
	if err != nil {
		return "", false
	}
	wrapper := filepath.Join(dataDir, "path", "steam")
	if st, err := os.Stat(wrapper); err == nil && !st.IsDir() {
		return wrapper, true
	}
	home, err := os.UserHomeDir()
	if err == nil {
		link := filepath.Join(home, ".local", "bin", "steam")
		if resolved, err := filepath.EvalSymlinks(link); err == nil && resolved == wrapper {
			return link, true
		}
	}
	return "", false
}

// SteamBinary returns the slsteam-moon wrapper when installed, else `steam`
// on PATH.
func SteamBinary() (string, error) {
	if w, ok := Wrapper(); ok {
		return w, nil
	}
	return exec.LookPath("steam")
}

// SteamRoot finds a native Steam install, including Debian's
// ~/.steam/debian-installation. like slsteam-moon's findSteamRootForConfig it
// wants steam.sh (or an existing steamapps for partial installs), never
// Flatpak/snap trees — slsteam-moon can't inject there.
func SteamRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	roots, err := steamRootCandidates()
	if err != nil {
		return "", err
	}
	for _, c := range roots {
		if st, err := os.Stat(filepath.Join(c, "steam.sh")); err == nil && !st.IsDir() {
			return c, nil
		}
	}
	if len(roots) > 0 {
		return roots[0], nil
	}
	return "", noNativeSteamError(home)
}

// FetchManifest downloads the release manifest, fallback mirror second.
func (c *Client) FetchManifest(ctx context.Context) (*Manifest, error) {
	urls := []string{c.ManifestURL, c.FallbackURL}
	if c.ManifestURL == "" {
		urls = []string{DefaultManifestURL, FallbackManifestURL}
	}
	var lastErr error
	for _, u := range urls {
		if u == "" {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("manifest HTTP %d from %s", resp.StatusCode, u)
			continue
		}
		var mf Manifest
		err = json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&mf)
		resp.Body.Close()
		if err == nil {
			if _, ok := mf.Components["slsteam-moon"]; ok {
				return &mf, nil
			}
			err = fmt.Errorf("manifest has no slsteam-moon component")
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no release manifest available")
	}
	return nil, lastErr
}

// Status reports what's installed and whether a newer release exists.
func (c *Client) Status(ctx context.Context) (Status, error) {
	dataDir, err := DataDir()
	if err != nil {
		return Status{}, err
	}
	configDir, err := ConfigDir()
	if err != nil {
		return Status{}, err
	}
	st := Status{
		DataDir:   dataDir,
		ConfigDir: configDir,
	}
	if root, err := SteamRoot(); err == nil {
		st.SteamFound = true
		st.SteamRoot = root
	}
	if wrapper, ok := Wrapper(); ok {
		st.Wrapper = wrapper
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "SLSsteam.so")); err == nil && len(b) > 0 {
		st.Installed = true
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "version")); err == nil {
		st.Version = strings.TrimSpace(string(b))
	}
	mfCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	mf, err := c.FetchManifest(mfCtx)
	cancel()
	if err == nil {
		if rel, ok := mf.Components["slsteam-moon"]; ok {
			st.Latest = rel.Tag
			st.UpdateAvailable = st.Installed && normalizeVersion(rel.Tag) != "" &&
				st.Version != "" && normalizeVersion(st.Version) != normalizeVersion(rel.Tag)
		}
	}
	return st, nil
}

func normalizeVersion(s string) string {
	return strings.TrimPrefix(strings.TrimSpace(s), "v")
}

// Install downloads, verifies and runs the published slsteam-moon setup.
// onLine gets each progress line from the downloader and setup script.
func (c *Client) Install(ctx context.Context, onLine func(string)) (Status, error) {
	var st Status
	mf, err := c.FetchManifest(ctx)
	if err != nil {
		return st, err
	}
	rel, ok := mf.Components["slsteam-moon"]
	if !ok || rel.SHA256 == "" || (rel.URL == "" && rel.Path == "") {
		return st, fmt.Errorf("slsteam-moon release manifest is incomplete")
	}
	if err := requireNativeSteam(); err != nil {
		return st, err
	}

	tmp, err := os.MkdirTemp("", "hikari-slsteam-*")
	if err != nil {
		return st, err
	}
	defer os.RemoveAll(tmp)

	zipPath := filepath.Join(tmp, "slsteam-moon.zip")
	if err := c.download(ctx, rel, zipPath, onLine); err != nil {
		return st, err
	}
	extractRoot, err := extractRelease(zipPath, tmp)
	if err != nil {
		return st, err
	}
	if err := checkELFClass(extractRoot); err != nil {
		return st, err
	}
	setup := filepath.Join(extractRoot, "setup.sh")
	if info, err := os.Stat(setup); err != nil || info.IsDir() {
		return st, fmt.Errorf("release archive has no setup.sh")
	}

	run := c.SetupRunner
	if run == nil {
		run = runSetup
	}
	if err := run(ctx, setup, extractRoot, onLine); err != nil {
		return st, fmt.Errorf("slsteam-moon setup failed: %w", err)
	}
	seedConfig(extractRoot)
	return c.Status(ctx)
}

func requireNativeSteam() error {
	root, err := SteamRoot()
	if err != nil {
		return err
	}
	for _, client := range []string{
		filepath.Join(root, "steamrt64", "steamclient.so"),
		filepath.Join(root, "ubuntu12_32", "steamclient.so"),
	} {
		if _, err := os.Stat(client); err == nil {
			return nil
		}
	}
	return fmt.Errorf("Steam is installed at %s but no steamclient.so was found; start Steam once first", root)
}

func (c *Client) download(ctx context.Context, rel Release, dest string, onLine func(string)) error {
	if onLine != nil {
		onLine(fmt.Sprintf("Downloading slsteam-moon %s", rel.Tag))
	}
	var urls []string
	addURL := func(u string) {
		if u == "" {
			return
		}
		for _, existing := range urls {
			if existing == u {
				return
			}
		}
		urls = append(urls, u)
	}
	addURL(rel.URL)
	if base := manifestBase(c.FallbackURL); base != "" {
		// fallback mirror: the manifest's asset URL still points at the primary
		// host, so Path (not URL) identifies the mirror copy.
		relPath := strings.TrimLeft(rel.Path, "/")
		if relPath != "" && !strings.Contains(relPath, "..") {
			addURL(base + relPath)
		} else if rel.Tag != "" && rel.URL != "" {
			addURL(base + "releases/" + rel.Tag + "/" + filepath.Base(rel.URL))
		}
	}
	if len(urls) == 0 {
		return fmt.Errorf("slsteam-moon release has no download URL")
	}
	var lastErr error
	for _, u := range urls {
		if ryoget.ShouldUse(c.HTTP) {
			if err := ryoget.DownloadFile(ctx, u, dest, 512<<20, nil); err == nil {
				sum, serr := sha256File(dest)
				if serr != nil {
					return serr
				}
				if !strings.EqualFold(sum, rel.SHA256) {
					_ = os.Remove(dest)
					return fmt.Errorf("slsteam-moon payload sha256 mismatch: got %s, want %s", sum, rel.SHA256)
				}
				if onLine != nil {
					onLine("Verified slsteam-moon sha256")
				}
				return nil
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d from %s", resp.StatusCode, u)
			continue
		}
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
		if err != nil {
			resp.Body.Close()
			return err
		}
		_, err = io.Copy(f, io.LimitReader(resp.Body, 512<<20))
		resp.Body.Close()
		closeErr := f.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if closeErr != nil {
			return closeErr
		}
		sum, err := sha256File(dest)
		if err != nil {
			return err
		}
		if !strings.EqualFold(sum, rel.SHA256) {
			_ = os.Remove(dest)
			return fmt.Errorf("slsteam-moon payload sha256 mismatch: got %s, want %s", sum, rel.SHA256)
		}
		if onLine != nil {
			onLine("Verified slsteam-moon sha256")
		}
		return nil
	}
	return lastErr
}

func manifestBase(u string) string {
	if i := strings.LastIndex(u, "/"); i >= 0 {
		return u[:i+1]
	}
	return ""
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func extractRelease(zipPath, dest string) (string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer r.Close()
	root := ""
	outDir := filepath.Join(dest, "extracted")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	for _, f := range r.File {
		clean := filepath.Clean(f.Name)
		if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
			return "", fmt.Errorf("unsafe path in release archive: %q", f.Name)
		}
		target := filepath.Join(outDir, clean)
		cleanOutDir := filepath.Clean(outDir)
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return "", err
			}
			continue
		}
		if root == "" {
			if parts := strings.Split(clean, string(filepath.Separator)); len(parts) > 1 {
				root = parts[0]
			}
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return "", err
		}
		if f.Mode()&os.ModeSymlink != 0 {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			raw, err := io.ReadAll(io.LimitReader(rc, 4096))
			rc.Close()
			if err != nil {
				return "", err
			}
			linkTarget := string(raw)
			if linkTarget == "" || strings.IndexByte(linkTarget, 0) >= 0 || filepath.IsAbs(linkTarget) {
				return "", fmt.Errorf("unsafe symlink target %q in release archive", linkTarget)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), linkTarget))
			rel, err := filepath.Rel(cleanOutDir, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return "", fmt.Errorf("symlink %q escapes release archive: %q", f.Name, linkTarget)
			}
			_ = os.Remove(target)
			if err := os.Symlink(linkTarget, target); err != nil {
				return "", err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, err = io.Copy(out, io.LimitReader(rc, 256<<20))
		rc.Close()
		closeErr := out.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if f.Mode()&0o111 != 0 {
			_ = os.Chmod(target, 0o755)
		}
	}
	if root == "" {
		return "", fmt.Errorf("release archive has no top-level directory")
	}
	return filepath.Join(outDir, root), nil
}

func elfClass(path string) byte {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	var head [5]byte
	if _, err := io.ReadFull(f, head[:]); err != nil {
		return 0
	}
	if head[0] != 0x7f || head[1] != 'E' || head[2] != 'L' || head[3] != 'F' {
		return 0
	}
	return head[4]
}

func checkELFClass(extractRoot string) error {
	payload := elfClass(filepath.Join(extractRoot, "bin", "SLSsteam.so"))
	if payload != 2 {
		return fmt.Errorf("slsteam-moon payload is not a 64-bit ELF (this build requires steamrt64)")
	}
	root, err := SteamRoot()
	if err != nil {
		return err
	}
	client := elfClass(filepath.Join(root, "steamrt64", "steamclient.so"))
	if client == 1 {
		return fmt.Errorf("your Steam client is 32-bit; this slsteam-moon release is 64-bit only")
	}
	return nil
}

func bashPath() (string, error) {
	for _, p := range []string{"/bin/bash", "/usr/bin/bash"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	p, err := exec.LookPath("bash")
	if err != nil {
		return "", fmt.Errorf("bash is required to run the slsteam-moon installer: %w", err)
	}
	return p, nil
}

func runSetup(ctx context.Context, setup, dir string, onLine func(string)) error {
	// strip Hikari's wrapper dirs from PATH: setup.sh resolves the real Steam
	// binary from PATH and would grab the old wrapper on a reinstall.
	path := sanitizedPath()
	bash, err := bashPath()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, bash, setup, "install")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+path)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if onLine != nil {
			onLine(sc.Text())
		}
	}
	err = cmd.Wait()
	if sc.Err() != nil && err == nil {
		err = sc.Err()
	}
	return err
}

func sanitizedPath() string {
	home, _ := os.UserHomeDir()
	var kept []string
	dataDir, _ := DataDir()
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		clean := filepath.Clean(d)
		if home != "" && dataDir != "" {
			if clean == filepath.Join(dataDir, "path") || clean == filepath.Join(home, ".local", "bin") {
				continue
			}
		}
		kept = append(kept, d)
	}
	return strings.Join(kept, string(filepath.ListSeparator))
}

// seedConfig drops the release's default config.yaml into the profile if
// there isn't one yet.
func seedConfig(extractRoot string) {
	src := filepath.Join(extractRoot, "res", "config.yaml")
	b, err := os.ReadFile(src)
	if err != nil {
		return
	}
	cfgDir, err := ConfigDir()
	if err != nil {
		return
	}
	dst := filepath.Join(cfgDir, "config.yaml")
	if _, err := os.Stat(dst); err == nil {
		return
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return
	}
	_ = os.WriteFile(dst, b, 0o644)
}
