package slsteam

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Steam app state bits (EAppState). only what's needed to tell done from
// downloading/updating.
const (
	StateUninstalled    uint32 = 0x1
	StateUpdateRequired uint32 = 0x2
	StateFullyInstalled uint32 = 0x4
	StateUpdateQueued   uint32 = 0x8
	StateFilesMissing   uint32 = 0x20
	StateUpdateRunning  uint32 = 0x100
	StateUpdatePaused   uint32 = 0x200
	StateUpdateStarted  uint32 = 0x400
	StateUninstalling   uint32 = 0x800
)

// ErrAppManifestNotFound means no library has appmanifest_<id>.acf.
var ErrAppManifestNotFound = errors.New("Steam appmanifest not found")

// AppManifest is the bit of appmanifest_<appid>.acf Hikari follows to track a
// real Steam content download.
type AppManifest struct {
	AppID           string            `json:"app_id"`
	Name            string            `json:"name,omitempty"`
	InstallDir      string            `json:"install_dir,omitempty"`
	LibraryPath     string            `json:"library_path,omitempty"`
	Path            string            `json:"path,omitempty"`
	StateFlags      uint32            `json:"state_flags"`
	BytesToDownload int64             `json:"bytes_to_download"`
	BytesDownloaded int64             `json:"bytes_downloaded"`
	BytesToStage    int64             `json:"bytes_to_stage,omitempty"`
	BytesStaged     int64             `json:"bytes_staged,omitempty"`
	SizeOnDisk      int64             `json:"size_on_disk"`
	InstalledDepots map[string]string `json:"installed_depots,omitempty"` // depot id -> manifest gid
}

// InstallPath is <library>/steamapps/common/<installdir>.
func (m AppManifest) InstallPath() string {
	if m.LibraryPath == "" || m.InstallDir == "" {
		return ""
	}
	return filepath.Join(m.LibraryPath, "steamapps", "common", m.InstallDir)
}

// Installed is Steam's flags saying fully installed and idle (not queued,
// updating, paused, missing files or uninstalling).
func (m AppManifest) Installed() bool {
	if m.StateFlags&StateFullyInstalled == 0 {
		return false
	}
	return m.StateFlags&(StateUninstalled|StateUpdateRequired|StateUpdateQueued|StateUpdateRunning|
		StateUpdatePaused|StateUpdateStarted|StateFilesMissing|StateUninstalling) == 0
}

// ContentReady checks flags plus actual content on disk. "fully installed"
// alone lies — Steam sets it on an empty app dir when nothing ever mounted.
func (m AppManifest) ContentReady() bool {
	if !m.Installed() {
		return false
	}
	if len(m.InstalledDepots) == 0 || m.SizeOnDisk <= 0 {
		return false
	}
	if m.BytesToDownload > 0 && m.BytesDownloaded < m.BytesToDownload {
		return false
	}
	if m.BytesToStage > 0 && m.BytesStaged < m.BytesToStage {
		return false
	}
	dir := m.InstallPath()
	if dir == "" {
		return false
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	return dirHasEntries(dir)
}

func dirHasEntries(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) > 0
}

// Percent is install progress in [0, 100], from bytes when Steam reports them,
// flags otherwise.
func (m AppManifest) Percent() float64 {
	if m.ContentReady() {
		return 100
	}
	if m.BytesToDownload > 0 {
		pct := float64(m.BytesDownloaded) * 100 / float64(m.BytesToDownload)
		if pct < 0 || math.IsNaN(pct) {
			return 0
		}
		if pct > 99.9 {
			return 99.9
		}
		return pct
	}
	switch {
	case m.StateFlags&StateUninstalled != 0:
		return 0
	case m.StateFlags&(StateUpdateRunning|StateUpdateStarted|StateUpdateRequired) != 0:
		return 0
	case m.StateFlags&StateUpdatePaused != 0:
		return 0
	case m.Installed():
		return 99.9
	}
	return 0
}

// steamRootCandidates lists existing native Steam roots in slsteam-moon's
// order. flatpak/snap are left out on purpose: slsteam-moon can't inject there.
func steamRootCandidates() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	candidates := []string{
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".steam", "debian-installation"),
		filepath.Join(home, ".local", "share", "Steam"),
	}
	var out []string
	for _, c := range candidates {
		if st, err := os.Stat(filepath.Join(c, "steam.sh")); err == nil && !st.IsDir() {
			out = append(out, c)
			continue
		}
		if st, err := os.Stat(filepath.Join(c, "steamapps")); err == nil && st.IsDir() {
			out = append(out, c)
		}
	}
	return out, nil
}

// noNativeSteamError calls out a Flatpak/snap-only setup so the user knows why
// slsteam-moon can't run there.
func noNativeSteamError(home string) error {
	for _, p := range []string{
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam"),
		filepath.Join(home, "snap", "steam"),
	} {
		if _, err := os.Stat(p); err == nil {
			return fmt.Errorf("no native Steam installation found; Flatpak or snap Steam is not supported by slsteam-moon")
		}
	}
	return fmt.Errorf("no native Steam installation found")
}

// SteamLibraries returns the known roots plus every path in each root's
// libraryfolders.vdf.
func SteamLibraries() ([]string, error) {
	roots, err := steamRootCandidates()
	if err != nil {
		return nil, err
	}
	var libs []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		clean := filepath.Clean(p)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = resolved
		}
		if seen[clean] {
			return
		}
		st, err := os.Stat(clean)
		if err != nil || !st.IsDir() {
			return
		}
		seen[clean] = true
		libs = append(libs, clean)
	}
	for _, root := range roots {
		add(root)
	}
	for _, root := range roots {
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			continue
		}
		vdfPath := filepath.Join(root, "steamapps", "libraryfolders.vdf")
		b, err := os.ReadFile(vdfPath)
		if err != nil {
			continue
		}
		node, err := parseVDF(string(b))
		if err != nil {
			continue
		}
		for _, p := range libraryPathsFromVDF(node) {
			add(p)
		}
	}
	if len(libs) == 0 {
		home, _ := os.UserHomeDir()
		return nil, noNativeSteamError(home)
	}
	return libs, nil
}

// FindAppManifest looks for appmanifest_<appID>.acf across Steam libraries;
// missing returns ErrAppManifestNotFound.
func FindAppManifest(appID string) (AppManifest, error) {
	if !isDigits(appID) {
		return AppManifest{}, fmt.Errorf("invalid Steam app id %q", appID)
	}
	libs, err := SteamLibraries()
	if err != nil {
		return AppManifest{}, err
	}
	name := "appmanifest_" + appID + ".acf"
	for _, lib := range libs {
		path := filepath.Join(lib, "steamapps", name)
		b, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return AppManifest{}, err
		}
		node, err := parseVDF(string(b))
		if err != nil {
			return AppManifest{}, fmt.Errorf("parse %s: %w", path, err)
		}
		stateAny, ok := node["appstate"]
		if !ok {
			return AppManifest{}, fmt.Errorf("%s has no AppState", path)
		}
		state, ok := stateAny.(map[string]any)
		if !ok {
			return AppManifest{}, fmt.Errorf("%s AppState is not an object", path)
		}
		m := AppManifest{
			AppID:       appID,
			LibraryPath: lib,
			Path:        path,
		}
		if v := vdfString(state, "appid"); v != "" {
			m.AppID = v
		}
		m.Name = vdfString(state, "name")
		m.InstallDir = vdfString(state, "installdir")
		m.StateFlags = uint32(parseVDFUint(state, "stateflags"))
		m.BytesToDownload = parseVDFInt(state, "bytestodownload")
		m.BytesDownloaded = parseVDFInt(state, "bytesdownloaded")
		m.BytesToStage = parseVDFInt(state, "bytestostage")
		m.BytesStaged = parseVDFInt(state, "bytesstaged")
		m.SizeOnDisk = parseVDFInt(state, "sizeondisk")
		m.InstalledDepots = parseInstalledDepots(state["installeddepots"])
		return m, nil
	}
	return AppManifest{}, ErrAppManifestNotFound
}

func parseInstalledDepots(v any) map[string]string {
	block, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(block))
	for depot, raw := range block {
		entry, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		gid := vdfString(entry, "manifest")
		if depot != "" && gid != "" {
			out[depot] = gid
		}
	}
	return out
}

func vdfString(m map[string]any, key string) string {
	v, ok := m[strings.ToLower(key)]
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}

func parseVDFUint(m map[string]any, key string) uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(vdfString(m, key)), 10, 32)
	return n
}

func parseVDFInt(m map[string]any, key string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(vdfString(m, key)), 10, 64)
	return n
}

func libraryPathsFromVDF(root map[string]any) []string {
	var paths []string
	node, ok := root["libraryfolders"].(map[string]any)
	if !ok {
		return nil
	}
	for _, v := range node {
		switch val := v.(type) {
		case string:
			// old libraryfolders.vdf: numeric index maps straight to a path.
			if strings.HasPrefix(val, "/") {
				paths = append(paths, val)
			}
		case map[string]any:
			if p := vdfString(val, "path"); strings.HasPrefix(p, "/") {
				paths = append(paths, p)
			}
		}
	}
	return paths
}

type vdfToken struct {
	text  string
	punct bool
}

func tokenizeVDF(s string) []vdfToken {
	var toks []vdfToken
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
		case c == '{' || c == '}':
			toks = append(toks, vdfToken{text: string(c), punct: true})
			i++
		case c == '"':
			i++
			var b strings.Builder
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) {
					switch s[i+1] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					default:
						b.WriteByte(s[i+1])
					}
					i += 2
					continue
				}
				b.WriteByte(s[i])
				i++
			}
			if i < len(s) {
				i++
			}
			toks = append(toks, vdfToken{text: b.String()})
		default:
			start := i
			for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' &&
				s[i] != '{' && s[i] != '}' && s[i] != '"' {
				i++
			}
			toks = append(toks, vdfToken{text: s[start:i]})
		}
	}
	return toks
}

// parseVDF parses Valve KeyValues into nested maps with lower-cased keys.
// handles quoted strings (backslash escapes), bare tokens, braces, // comments.
func parseVDF(s string) (map[string]any, error) {
	toks := tokenizeVDF(s)
	i := 0
	root := map[string]any{}
	for i < len(toks) {
		if toks[i].punct && toks[i].text == "}" {
			return nil, fmt.Errorf("unexpected }")
		}
		if toks[i].punct && toks[i].text == "{" {
			return nil, fmt.Errorf("unexpected {")
		}
		key := toks[i].text
		i++
		if i >= len(toks) {
			return nil, fmt.Errorf("missing value for %q", key)
		}
		if toks[i].punct && toks[i].text == "{" {
			i++
			child, err := parseVDFObject(toks, &i)
			if err != nil {
				return nil, err
			}
			root[strings.ToLower(key)] = child
			continue
		}
		if toks[i].punct && toks[i].text == "}" {
			return nil, fmt.Errorf("missing value for %q", key)
		}
		root[strings.ToLower(key)] = toks[i].text
		i++
	}
	return root, nil
}

func parseVDFObject(toks []vdfToken, i *int) (map[string]any, error) {
	m := map[string]any{}
	for *i < len(toks) {
		if toks[*i].punct && toks[*i].text == "}" {
			*i++
			return m, nil
		}
		if toks[*i].punct && toks[*i].text == "{" {
			return nil, fmt.Errorf("unexpected {")
		}
		key := toks[*i].text
		*i++
		if *i >= len(toks) {
			return nil, fmt.Errorf("missing value for %q", key)
		}
		if toks[*i].punct && toks[*i].text == "{" {
			*i++
			child, err := parseVDFObject(toks, i)
			if err != nil {
				return nil, err
			}
			m[strings.ToLower(key)] = child
			continue
		}
		if toks[*i].punct && toks[*i].text == "}" {
			return nil, fmt.Errorf("missing value for %q", key)
		}
		m[strings.ToLower(key)] = toks[*i].text
		*i++
	}
	return nil, fmt.Errorf("unterminated block")
}
