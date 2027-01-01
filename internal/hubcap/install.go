package hubcap

import (
	"archive/zip"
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

// maxZipEntryBytes and maxZipTotalBytes bound zip extraction size. Vars so
// tests can shrink them cheaply.
var (
	maxZipEntryBytes int64 = 64 << 20
	maxZipTotalBytes int64 = 64 << 20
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
	Content   string            // "basegame" or "dlc"; empty means basegame
	ExtraPins map[string]string // optional depot pins from registry to clean up on Uninstall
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
	var luaPaths []string
	var manifests []string
	for _, name := range entries {
		switch {
		case strings.HasSuffix(name, ".lua"):
			luaPaths = append(luaPaths, filepath.Join(tmp, name))
		case strings.HasSuffix(name, ".manifest"):
			manifests = append(manifests, filepath.Join(tmp, name))
		}
	}
	luaPath, err := selectLuaFile(appID, luaPaths)
	if err != nil {
		return res, err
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
	isDLC := opts.Content == "dlc"
	if isDLC {
		res.LuaPath = filepath.Join(stplugDir, appID+"_dlc.lua")
	} else {
		res.LuaPath = filepath.Join(stplugDir, appID+".lua")
	}
	if err := copyFile(luaPath, res.LuaPath); err != nil {
		return res, err
	}
	res.ManifestDir = manifestDir

	pinDepots := make(map[string]string, len(depots))
	if !isDLC {
		// Preserve any installed DLC depots when reinstalling/updating basegame.
		if dlcBytes, err := os.ReadFile(filepath.Join(stplugDir, appID+"_dlc.lua")); err == nil {
			for d, gid := range ParseManifests(string(dlcBytes)) {
				pinDepots[d] = gid
			}
		}
	}
	for d, gid := range depots {
		pinDepots[d] = gid
	}
	configPath := filepath.Join(slsDir, "config.yaml")
	if err := pinManifestsWithMerge(configPath, appID, pinDepots, isDLC); err != nil {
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
	stplugDir := filepath.Join(steamRoot, "config", "stplug-in")
	luaPaths := []string{
		filepath.Join(stplugDir, appID+".lua"),
		filepath.Join(stplugDir, appID+"_dlc.lua"),
	}
	removedDepots := map[string]bool{}
	for d := range opts.ExtraPins {
		removedDepots[d] = true
	}
	removedSet := map[string]bool{}
	var removeErr error
	for _, lp := range luaPaths {
		removedSet[filepath.Clean(lp)] = true
		if b, err := os.ReadFile(lp); err == nil {
			for depot := range ParseManifests(string(b)) {
				removedDepots[depot] = true
			}
		} else if !os.IsNotExist(err) && removeErr == nil {
			removeErr = err
		}
		if err := os.Remove(lp); err != nil && !os.IsNotExist(err) && removeErr == nil {
			removeErr = err
		}
	}

	// Always unpin from config.yaml even if the .lua was manually deleted.
	if err := unpinManifests(filepath.Join(slsDir, "config.yaml"), appID); err != nil && removeErr == nil {
		removeErr = err
	}

	// another installed .lua (dlc, shared depot) may still need a pin
	stillReferenced := map[string]bool{}
	if entries, err := os.ReadDir(stplugDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lua") {
				continue
			}
			other := filepath.Join(stplugDir, entry.Name())
			if removedSet[filepath.Clean(other)] {
				continue
			}
			if ob, err := os.ReadFile(other); err == nil {
				for depot := range ParseManifests(string(ob)) {
					stillReferenced[depot] = true
				}
			}
		}
	}
	for depot := range removedDepots {
		if !stillReferenced[depot] {
			_ = os.Remove(filepath.Join(slsDir, "manifests", ".preferred_"+depot))
		}
	}
	return removeErr
}

var setManifestIDRe = regexp.MustCompile(`setManifestid\s*\(\s*(\d+)\s*,\s*['"](\d+)['"]`)

// stripLuaComments strips Lua line comments (`-- ...`) and long-bracket block
// comments (`--[[ ... ]]`, `--[=[ ... ]=]`) while preserving string literals.
func stripLuaComments(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	n := len(s)
	for i := 0; i < n; {
		c := s[i]
		if c == '"' || c == '\'' {
			quote := c
			b.WriteByte(c)
			i++
			for i < n {
				ch := s[i]
				b.WriteByte(ch)
				i++
				if ch == '\\' && i < n {
					b.WriteByte(s[i])
					i++
					continue
				}
				if ch == quote {
					break
				}
			}
			continue
		}
		if c == '-' && i+1 < n && s[i+1] == '-' {
			// Check for long-bracket block comment: --[=*\[
			if i+2 < n && s[i+2] == '[' {
				eq := 0
				j := i + 3
				for j < n && s[j] == '=' {
					eq++
					j++
				}
				if j < n && s[j] == '[' {
					closePat := "]" + strings.Repeat("=", eq) + "]"
					j++
					if end := strings.Index(s[j:], closePat); end >= 0 {
						// Preserve newlines inside block comments so line matching stays sane.
						for _, ch := range s[j : j+end] {
							if ch == '\n' {
								b.WriteByte('\n')
							}
						}
						i = j + end + len(closePat)
						continue
					}
					// Unclosed block comment runs to EOF.
					break
				}
			}
			// Line comment: skip until newline.
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// ParseManifests pulls depot -> manifest gid out of active setManifestid lines
// in a hubcapDB .lua, ignoring commented-out lines and block comments.
func ParseManifests(luaText string) map[string]string {
	out := map[string]string{}
	cleaned := stripLuaComments(luaText)
	for _, line := range strings.Split(cleaned, "\n") {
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
	return pinManifestsWithMerge(configPath, appID, depots, false)
}

func pinManifestsWithMerge(configPath string, appID string, depots map[string]string, mergeExisting bool) error {
	lines, header := readPins(configPath)
	appIndent := detectAppIndent(lines, header)
	merged := make(map[string]string, len(depots))
	if mergeExisting {
		for d, gid := range readExistingAppDepots(lines, header, appID, appIndent) {
			merged[d] = gid
		}
	}
	for d, gid := range depots {
		merged[d] = gid
	}

	lines = removeAppBlock(lines, header, appID)
	header = findHeader(lines)

	depotIDs := make([]string, 0, len(merged))
	for d := range merged {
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
		// turn inline `ManifestPins: {}` / `null` / `~` into a block header before hanging depots off it
		lines[header] = "ManifestPins:"
	}

	step := appIndent
	if step == "" {
		step = "  "
	}
	block := []string{
		step + appID + ":",
		step + step + "locked: true",
		step + step + "depots:",
	}
	for _, d := range depotIDs {
		block = append(block, fmt.Sprintf("%s%s: \"%s\"", step+step+step, d, merged[d]))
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
		if isManifestPinsHeader(line) {
			return i
		}
	}
	return -1
}

func isManifestPinsHeader(line string) bool {
	if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
		return false
	}
	if !strings.HasPrefix(line, "ManifestPins:") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "ManifestPins:"))
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		rest = strings.TrimSpace(rest[:i])
	}
	switch rest {
	case "", "{}", "[]", "null", "~":
		return true
	}
	return false
}

var (
	appHeaderRe = regexp.MustCompile(`^([ \t]+)['"]?(\d+)['"]?\s*:\s*(?:#.*)?$`)
	depotLineRe = regexp.MustCompile(`^[ \t]+['"]?(\d+)['"]?\s*:\s*['"]?(\d+)['"]?\s*(?:#.*)?$`)
)

func leadingIndent(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
}

func detectAppIndent(lines []string, header int) string {
	if header < 0 {
		return "  "
	}
	end := blockEnd(lines, header)
	for i := header + 1; i <= end; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if m := appHeaderRe.FindStringSubmatch(lines[i]); m != nil {
			return m[1]
		}
		break
	}
	return "  "
}

func readExistingAppDepots(lines []string, header int, appID, appIndent string) map[string]string {
	out := map[string]string{}
	if header < 0 {
		return out
	}
	end := blockEnd(lines, header)
	start := -1
	appEnd := end
	for i := header + 1; i <= end; i++ {
		if m := appHeaderRe.FindStringSubmatch(lines[i]); m != nil && m[1] == appIndent {
			if start >= 0 {
				appEnd = i - 1
				break
			}
			if m[2] == appID {
				start = i
			}
		}
	}
	if start < 0 {
		return out
	}
	inDepots := false
	depotsIndent := ""
	for i := start + 1; i <= appEnd; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := leadingIndent(lines[i])
		if !inDepots {
			if strings.HasPrefix(trimmed, "depots:") {
				inDepots = true
				depotsIndent = indent
			}
			continue
		}
		if len(indent) <= len(depotsIndent) {
			break
		}
		if m := depotLineRe.FindStringSubmatch(lines[i]); m != nil {
			out[m[1]] = m[2]
		}
	}
	return out
}

func removeAppBlock(lines []string, header int, appID string) []string {
	if header < 0 {
		return lines
	}
	end := blockEnd(lines, header)
	appIndent := detectAppIndent(lines, header)
	for i := header + 1; i <= end; i++ {
		if m := appHeaderRe.FindStringSubmatch(lines[i]); m != nil && m[1] == appIndent && m[2] == appID {
			appEnd := end
			for j := i + 1; j <= end; j++ {
				trimmed := strings.TrimSpace(lines[j])
				if trimmed == "" {
					continue
				}
				if strings.HasPrefix(trimmed, "#") && len(leadingIndent(lines[j])) <= len(appIndent) {
					appEnd = j - 1
					break
				}
				if next := appHeaderRe.FindStringSubmatch(lines[j]); next != nil && next[1] == appIndent {
					appEnd = j - 1
					break
				}
			}
			// Trim trailing blank lines from the removed span so spacing around
			// unrelated comments/sections is preserved.
			for appEnd >= i && strings.TrimSpace(lines[appEnd]) == "" {
				appEnd--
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
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	return atomicfile.WriteMode(path, []byte(strings.Join(lines, "\n")+"\n"), mode)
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
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

func unzip(zipPath, dest string) ([]string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	var names []string
	seen := map[string]bool{}
	var totalBytes int64
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// hubcapDB zips are flat; strip dirs so a traversal name can't escape dest.
		name := filepath.Base(f.Name)
		if name == "." || name == "/" {
			continue
		}
		if seen[name] {
			return nil, fmt.Errorf("hubcapDB zip contains duplicate entry %q", name)
		}
		seen[name] = true
		remaining := maxZipTotalBytes - totalBytes
		if remaining <= 0 {
			return nil, fmt.Errorf("hubcapDB zip exceeds maximum extracted size (%d bytes)", maxZipTotalBytes)
		}
		limit := maxZipEntryBytes
		if remaining < limit {
			limit = remaining
		}
		outPath := filepath.Join(dest, name)
		written, err := func() (int64, error) {
			rc, err := f.Open()
			if err != nil {
				return 0, err
			}
			defer rc.Close()
			out, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			if err != nil {
				return 0, err
			}
			n, copyErr := io.Copy(out, io.LimitReader(rc, limit+1))
			closeErr := out.Close()
			if copyErr != nil {
				_ = os.Remove(outPath)
				return 0, copyErr
			}
			if closeErr != nil {
				_ = os.Remove(outPath)
				return 0, closeErr
			}
			if n > limit {
				_ = os.Remove(outPath)
				return 0, fmt.Errorf("hubcapDB zip entry %q exceeds size limit (%d bytes)", name, limit)
			}
			return n, nil
		}()
		if err != nil {
			return nil, err
		}
		totalBytes += written
		names = append(names, name)
	}
	return names, nil
}

func selectLuaFile(appID string, paths []string) (string, error) {
	if len(paths) == 0 {
		return "", fmt.Errorf("hubcapDB zip for %s has no .lua file", appID)
	}
	if len(paths) == 1 {
		return paths[0], nil
	}
	want := appID + ".lua"
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		base := filepath.Base(p)
		if base == want {
			return p, nil
		}
		names = append(names, base)
	}
	return "", fmt.Errorf("hubcapDB zip for %s has multiple .lua files (%s) and none named %s", appID, strings.Join(names, ", "), want)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return atomicfile.WriteMode(dst, data, 0o644)
}
