package hubcap

import (
	"archive/zip"
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"hikari/internal/atomicfile"
	"hikari/internal/slsteam"
)

// InstallResult describes what a finished install wrote.
type InstallResult struct {
	AppID         string            `json:"app_id"`
	Name          string            `json:"name"`
	LuaPath       string            `json:"lua_path"`
	ManifestDir   string            `json:"manifest_dir"`
	ConfigPath    string            `json:"config_path"`
	ManifestCount int               `json:"manifest_count"`
	Depots        map[string]string `json:"depots"` // depot id -> manifest gid
}

// InstallOptions overrides the auto-detected slsteam-moon paths (used in tests).
type InstallOptions struct {
	SteamRoot string
	SLSDir    string
	Content   string // "basegame" or "dlc"; empty means basegame
	OnBytes   func(done, total int64)
}

// ValidateAppID ensures appID is a numeric Steam app id so it can never walk
// out of stplug-in/ or turn into a weird filename.
func ValidateAppID(appID string) error {
	if !isDigits(appID) {
		return fmt.Errorf("invalid Steam app id %q", appID)
	}
	return nil
}

// Install pulls appID's manifest ZIP and publishes it where slsteam-moon
// looks: depot manifests and .preferred pins under <slsDir>/manifests/, the
// app's .lua under <steamRoot>/config/stplug-in/, and a ManifestPins block in
// <slsDir>/config.yaml. slsteam-moon picks it up on its next launch;
// `steam -applaunch <appid>` starts it.
func Install(ctx context.Context, client *Client, appID string, opts InstallOptions) (InstallResult, error) {
	var res InstallResult
	res.AppID = appID
	res.Depots = map[string]string{}
	if err := ValidateAppID(appID); err != nil {
		return res, err
	}

	steamRoot := opts.SteamRoot
	if steamRoot == "" {
		var err error
		steamRoot, err = SteamRoot()
		if err != nil {
			return res, err
		}
	}
	slsDir := opts.SLSDir
	if slsDir == "" {
		var err error
		slsDir, err = SLSConfigDir()
		if err != nil {
			return res, err
		}
	}

	tmp, err := os.MkdirTemp("", "hikari-hubcap-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	zipPath := filepath.Join(tmp, appID+".zip")
	zipFile, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return res, err
	}
	err = client.Download(ctx, appID, opts.Content, zipFile, opts.OnBytes)
	closeErr := zipFile.Close()
	if err != nil {
		return res, err
	}
	if closeErr != nil {
		return res, closeErr
	}

	entries, err := unzip(zipPath, tmp)
	if err != nil {
		return res, err
	}
	var luaPath string
	var manifests []string
	for _, name := range entries {
		switch {
		case strings.HasSuffix(name, ".lua"):
			luaPath = filepath.Join(tmp, name)
		case strings.HasSuffix(name, ".manifest"):
			manifests = append(manifests, filepath.Join(tmp, name))
		}
	}
	if luaPath == "" {
		return res, fmt.Errorf("hubcapDB zip for %s has no .lua file", appID)
	}

	luaText, err := os.ReadFile(luaPath)
	if err != nil {
		return res, err
	}
	depots := ParseManifests(string(luaText))
	res.Depots = depots
	res.ManifestCount = len(depots)

	manifestDir := filepath.Join(slsDir, "manifests")
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		return res, err
	}
	for _, src := range manifests {
		dst := filepath.Join(manifestDir, filepath.Base(src))
		if err := copyFile(src, dst); err != nil {
			return res, err
		}
		// <depot>_<gid>.manifest -> .preferred_<depot> holds the gid
		base := strings.TrimSuffix(filepath.Base(src), ".manifest")
		parts := strings.SplitN(base, "_", 2)
		if len(parts) == 2 {
			pin := filepath.Join(manifestDir, ".preferred_"+parts[0])
			if err := atomicfile.WriteMode(pin, []byte(parts[1]+"\n"), 0o644); err != nil {
				return res, err
			}
		}
	}

	stplugDir := filepath.Join(steamRoot, "config", "stplug-in")
	if err := os.MkdirAll(stplugDir, 0o755); err != nil {
		return res, err
	}
	res.LuaPath = filepath.Join(stplugDir, appID+".lua")
	if err := copyFile(luaPath, res.LuaPath); err != nil {
		return res, err
	}
	res.ManifestDir = manifestDir

	configPath := filepath.Join(slsDir, "config.yaml")
	if err := pinManifests(configPath, appID, depots); err != nil {
		return res, err
	}
	res.ConfigPath = configPath
	return res, nil
}

// Uninstall removes the manifest artifacts published by Install.
func Uninstall(appID string, opts InstallOptions) error {
	if err := ValidateAppID(appID); err != nil {
		return err
	}
	steamRoot := opts.SteamRoot
	if steamRoot == "" {
		var err error
		steamRoot, err = SteamRoot()
		if err != nil {
			return err
		}
	}
	slsDir := opts.SLSDir
	if slsDir == "" {
		var err error
		slsDir, err = SLSConfigDir()
		if err != nil {
			return err
		}
	}
	luaPath := filepath.Join(steamRoot, "config", "stplug-in", appID+".lua")
	if b, err := os.ReadFile(luaPath); err == nil {
		_ = unpinManifests(filepath.Join(slsDir, "config.yaml"), appID)
		// another installed .lua (dlc, shared depot) may still need this pin
		stillReferenced := map[string]bool{}
		if entries, err := os.ReadDir(filepath.Dir(luaPath)); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lua") {
					continue
				}
				other := filepath.Join(filepath.Dir(luaPath), entry.Name())
				if filepath.Clean(other) == filepath.Clean(luaPath) {
					continue
				}
				if ob, err := os.ReadFile(other); err == nil {
					for depot := range ParseManifests(string(ob)) {
						stillReferenced[depot] = true
					}
				}
			}
		}
		for depot := range ParseManifests(string(b)) {
			if !stillReferenced[depot] {
				_ = os.Remove(filepath.Join(slsDir, "manifests", ".preferred_"+depot))
			}
		}
	}
	return os.Remove(luaPath)
}

var setManifestIDRe = regexp.MustCompile(`setManifestid\s*\(\s*(\d+)\s*,\s*['"](\d+)['"]`)

// ParseManifests pulls depot -> manifest gid out of setManifestid lines in a
// hubcapDB .lua.
func ParseManifests(luaText string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(luaText, "\n") {
		if m := setManifestIDRe.FindStringSubmatch(line); m != nil {
			out[m[1]] = m[2]
		}
	}
	return out
}

// SteamRoot mirrors the candidates slsteam-moon and Hikari's steam provider
// scan.
func SteamRoot() (string, error) { return slsteam.SteamRoot() }

// SLSConfigDir returns slsteam-moon's active config directory.
func SLSConfigDir() (string, error) { return slsteam.ConfigDir() }

// pinManifests splices a ManifestPins block for appID into config.yaml, same
// shape lua.tools' sync_manifest_pins writes: appid -> locked: true + depot map.
func pinManifests(configPath string, appID string, depots map[string]string) error {
	lines, header := readPins(configPath)
	lines = removeAppBlock(lines, header, appID)
	header = findHeader(lines)

	depotIDs := make([]string, 0, len(depots))
	for d := range depots {
		depotIDs = append(depotIDs, d)
	}
	sort.Slice(depotIDs, func(i, j int) bool {
		a, _ := strconv.ParseUint(depotIDs[i], 10, 64)
		b, _ := strconv.ParseUint(depotIDs[j], 10, 64)
		return a < b
	})

	if len(depotIDs) == 0 {
		return writeLines(configPath, lines)
	}
	if header < 0 {
		if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
			lines = append(lines, "")
		}
		lines = append(lines, "ManifestPins:")
		header = len(lines) - 1
	} else {
		// turn inline `ManifestPins: {}` into a block header before hanging depots off it
		lines[header] = "ManifestPins:"
	}

	block := []string{
		"  " + appID + ":",
		"    locked: true",
		"    depots:",
	}
	for _, d := range depotIDs {
		block = append(block, fmt.Sprintf("      %s: \"%s\"", d, depots[d]))
	}
	insertAt := blockEnd(lines, header) + 1
	lines = append(lines[:insertAt], append(block, lines[insertAt:]...)...)
	return writeLines(configPath, lines)
}

func unpinManifests(configPath, appID string) error {
	lines, header := readPins(configPath)
	if header < 0 {
		return nil
	}
	return writeLines(configPath, removeAppBlock(lines, header, appID))
}

func readPins(configPath string) ([]string, int) {
	var lines []string
	if b, err := os.ReadFile(configPath); err == nil {
		lines = splitLines(string(b))
	}
	return lines, findHeader(lines)
}

func findHeader(lines []string) int {
	for i, line := range lines {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "ManifestPins:" || trimmed == "ManifestPins: {}" || trimmed == "ManifestPins: []" {
			return i
		}
	}
	return -1
}

var appHeaderRe = regexp.MustCompile(`^  (\d+)\s*:\s*$`)

func removeAppBlock(lines []string, header int, appID string) []string {
	if header < 0 {
		return lines
	}
	end := blockEnd(lines, header)
	for i := header + 1; i <= end; i++ {
		if m := appHeaderRe.FindStringSubmatch(lines[i]); m != nil && m[1] == appID {
			appEnd := end
			for j := i + 1; j <= end; j++ {
				if appHeaderRe.MatchString(lines[j]) {
					appEnd = j - 1
					break
				}
			}
			return append(lines[:i], lines[appEnd+1:]...)
		}
	}
	return lines
}

func writeLines(path string, lines []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteMode(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

func blockEnd(lines []string, header int) int {
	last := len(lines) - 1
	for i := header + 1; i < len(lines); i++ {
		if len(lines[i]) > 0 && !strings.HasPrefix(lines[i], " ") && !strings.HasPrefix(lines[i], "\t") {
			last = i - 1
			break
		}
	}
	return last
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	sc := bufio.NewScanner(strings.NewReader(s))
	var out []string
	for sc.Scan() {
		out = append(out, sc.Text())
	}
	return out
}

func unzip(zipPath, dest string) ([]string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var names []string
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// hubcapDB zips are flat; strip dirs so a traversal name can't escape dest.
		name := filepath.Base(f.Name)
		if name == "." || name == "/" {
			continue
		}
		outPath := filepath.Join(dest, name)
		if err := func() error {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()
			out, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(out, rc)
			closeErr := out.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		}(); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return atomicfile.WriteMode(dst, data, 0o644)
}
