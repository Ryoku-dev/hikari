package launch

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"hikari/internal/atomicfile"
	"hikari/internal/config"
	"hikari/internal/dxvk"
	"hikari/internal/engine"
	"hikari/internal/providers/common"
)

// PrefixInfo describes the state and health of a Wine or Proton prefix on disk.
type PrefixInfo struct {
	Path             string            `json:"path"`
	Exists           bool              `json:"exists"`
	Proton           bool              `json:"proton"`
	Root             string            `json:"root,omitempty"` // actual WINEPREFIX root (path or path/pfx)
	HasSystemReg     bool              `json:"has_system_reg"`
	HasUserReg       bool              `json:"has_user_reg"`
	HasSysWOW64      bool              `json:"has_syswow64"`
	WinVersion       string            `json:"win_version,omitempty"`
	VirtualDesktop   string            `json:"virtual_desktop,omitempty"`
	DXVK             string            `json:"dxvk,omitempty"`
	VKD3D            string            `json:"vkd3d,omitempty"`
	NVAPI            string            `json:"nvapi,omitempty"`
	Overrides        map[string]string `json:"overrides,omitempty"`
	FontReplacements map[string]string `json:"font_replacements,omitempty"`
	InstalledVerbs   []string          `json:"installed_verbs,omitempty"`
	SizeBytes        int64             `json:"size_bytes,omitempty"`
	FileCount        int               `json:"file_count,omitempty"`
	Truncated        bool              `json:"truncated,omitempty"`
	Backups          []string          `json:"backups,omitempty"`
	Issues           []string          `json:"issues,omitempty"`
}

const prefixWalkLimit = 10000

// InspectPrefix reads a prefix's structure, installed DXVK/VKD3D/NVAPI
// markers, registry DLL overrides, and basic health issues.
func InspectPrefix(prefix string, wineBin string, wineType string) PrefixInfo {
	info := PrefixInfo{Path: prefix}
	if prefix == "" {
		info.Issues = append(info.Issues, "no wine prefix path configured")
		return info
	}
	st, err := os.Stat(prefix)
	if err != nil || !st.IsDir() {
		info.Issues = append(info.Issues, "prefix directory does not exist yet")
		return info
	}
	info.Exists = true

	root := prefix
	if isDir(filepath.Join(prefix, "pfx")) || wineType == WineProtonUmu || wineType == WineProtonDirect {
		if isDir(filepath.Join(prefix, "pfx")) {
			info.Proton = true
			root = filepath.Join(prefix, "pfx")
		} else if wineType == WineProtonUmu || wineType == WineProtonDirect {
			info.Proton = true
			root = filepath.Join(prefix, "pfx")
		}
	}
	info.Root = root

	_, sysErr := os.Stat(filepath.Join(root, "system.reg"))
	info.HasSystemReg = sysErr == nil
	_, usrErr := os.Stat(filepath.Join(root, "user.reg"))
	info.HasUserReg = usrErr == nil
	info.HasSysWOW64 = isDir(filepath.Join(root, "drive_c", "windows", "syswow64"))

	// Check DXVK/VKD3D/NVAPI version markers in both prefix and pfx root.
	info.DXVK = firstVersion(dxvk.DXVK, prefix, root)
	info.VKD3D = firstVersion(dxvk.VKD3D, prefix, root)
	info.NVAPI = firstVersion(dxvk.NVAPI, prefix, root)

	if info.HasUserReg {
		if overrides, err := ReadPrefixDLLOverrides(root); err == nil && len(overrides) > 0 {
			info.Overrides = overrides
		}
		if wineSec, err := ReadPrefixRegSection(root, `Software\\Wine`); err == nil {
			info.WinVersion = wineSec["version"]
		}
		if expSec, err := ReadPrefixRegSection(root, `Software\\Wine\\Explorer`); err == nil && expSec["desktop"] != "" {
			if desks, err := ReadPrefixRegSection(root, `Software\\Wine\\Explorer\\Desktops`); err == nil {
				info.VirtualDesktop = desks[strings.ToLower(expSec["desktop"])]
			}
		}
		if fonts, err := ReadPrefixRegSection(root, `Software\\Wine\\Fonts\\Replacements`); err == nil && len(fonts) > 0 {
			info.FontReplacements = fonts
		}
	}
	if verbs := ReadInstalledWinetricks(root); len(verbs) > 0 {
		info.InstalledVerbs = verbs
	}

	// Bounded walk so huge prefixes never block an inspect call.
	var files int
	var bytes int64
	truncated := false
	_ = filepath.WalkDir(prefix, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		files++
		if files > prefixWalkLimit {
			truncated = true
			return fs.SkipAll
		}
		if !d.IsDir() {
			if fi, err := d.Info(); err == nil {
				bytes += fi.Size()
			}
		}
		return nil
	})
	info.FileCount = files
	info.SizeBytes = bytes
	info.Truncated = truncated

	// Look for backup siblings created by prefix resets.
	parent := filepath.Dir(prefix)
	base := filepath.Base(prefix) + ".bak-"
	if entries, err := os.ReadDir(parent); err == nil {
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), base) {
				info.Backups = append(info.Backups, filepath.Join(parent, e.Name()))
			}
		}
		sort.Strings(info.Backups)
	}

	if !info.HasSystemReg {
		info.Issues = append(info.Issues, "system.reg is missing; prefix is uninitialized or incomplete")
	}
	if !info.HasUserReg {
		info.Issues = append(info.Issues, "user.reg is missing; prefix registry is incomplete")
	}
	if wineType == WinePlain && !prefixHasArch(prefix, wineBin, wineType) {
		info.Issues = append(info.Issues, "32-bit syswow64 directory is missing; 32-bit Windows executables will fail with c0000135")
	}
	return info
}

func firstVersion(tool dxvk.Tool, dirs ...string) string {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		if v := currentVersion(dir, tool); v != "" {
			return v
		}
	}
	return ""
}

// PrefixRoot returns the actual WINEPREFIX directory holding user.reg and
// drive_c (prefix/pfx for Proton prefixes, prefix itself otherwise).
func PrefixRoot(prefix string, wineType string) string {
	if isDir(filepath.Join(prefix, "pfx")) {
		return filepath.Join(prefix, "pfx")
	}
	if wineType == WineProtonUmu || wineType == WineProtonDirect {
		return filepath.Join(prefix, "pfx")
	}
	return prefix
}

// ReadInstalledWinetricks returns the sorted, deduplicated verbs recorded in
// <prefixRoot>/winetricks.log (written by winetricks after each successful verb).
func ReadInstalledWinetricks(prefixRoot string) []string {
	raw, err := os.ReadFile(filepath.Join(prefixRoot, "winetricks.log"))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		v := strings.TrimSpace(line)
		if v == "" || strings.HasPrefix(v, "#") || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// ReadPrefixRegSection parses string key=value pairs from one [section] in user.reg.
// Returned keys are lowercased for consistent lookup.
func ReadPrefixRegSection(prefixRoot, section string) (map[string]string, error) {
	path := filepath.Join(prefixRoot, "user.reg")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := map[string]string{}
	inSection := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inSection = isRegSectionHeader(line, section)
			continue
		}
		if !inSection || line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if key, val, ok := parseRegStringPair(line); ok {
			out[strings.ToLower(key)] = val
		}
	}
	return out, sc.Err()
}

// SetPrefixRegSection atomically updates string values inside a safe
// [Software\\Wine...] section of user.reg, returning previous values for Undo.
// An empty value deletes the key.
func SetPrefixRegSection(prefixRoot, section string, updates map[string]string) (map[string]string, error) {
	if len(updates) == 0 {
		return map[string]string{}, nil
	}
	section = normalizeRegSection(section)
	if !isAllowedRegSection(section) {
		return nil, fmt.Errorf("registry section %q is not allowed (must be under Software\\\\Wine)", section)
	}
	path := filepath.Join(prefixRoot, "user.reg")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}

	// Preserve caller's key casing for writing, match case-insensitively.
	type entry struct {
		origKey string
		val     string
	}
	want := make(map[string]entry, len(updates))
	prev := make(map[string]string, len(updates))
	for k, v := range updates {
		tk := strings.TrimSpace(k)
		if tk == "" || strings.ContainsAny(tk, "\"\r\n\\") {
			return nil, fmt.Errorf("invalid registry key %q", k)
		}
		if strings.ContainsAny(v, "\"\r\n") {
			return nil, fmt.Errorf("invalid registry value for %q", tk)
		}
		// wine expects doubled backslashes in user.reg
		escapedVal := escapeRegStringValue(v)
		low := strings.ToLower(tk)
		want[low] = entry{origKey: tk, val: escapedVal}
		prev[tk] = ""
	}
	handled := map[string]bool{}

	lines := strings.Split(string(raw), "\n")
	var out []string
	inSection := false
	foundSection := false

	flushRemaining := func() {
		keys := make([]string, 0, len(want))
		for k := range want {
			if !handled[k] && want[k].val != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			e := want[k]
			// %q double-escapes backslashes, quote manually
			out = append(out, fmt.Sprintf(`"%s"="%s"`, e.origKey, e.val))
			handled[k] = true
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			if inSection {
				flushRemaining()
			}
			inSection = isRegSectionHeader(trimmed, section)
			if inSection {
				foundSection = true
			}
			out = append(out, line)
			continue
		}
		if inSection {
			if key, val, ok := parseRegStringPair(trimmed); ok {
				low := strings.ToLower(key)
				if e, targeted := want[low]; targeted {
					// Record the last occurrence (the value Wine actually applies).
					prev[e.origKey] = val
					if !handled[low] {
						handled[low] = true
						if e.val != "" {
							// %q double-escapes backslashes, quote manually
							out = append(out, fmt.Sprintf(`"%s"="%s"`, e.origKey, e.val))
						}
					}
					continue
				}
			}
		}
		out = append(out, line)
	}
	if inSection {
		flushRemaining()
	}
	if !foundSection {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, fmt.Sprintf("[%s] %d", section, time.Now().Unix()))
		flushRemaining()
		out = append(out, "")
	}

	content := strings.Join(out, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := atomicfile.Write(path, []byte(content)); err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", path, err)
	}
	return prev, nil
}

func normalizeRegSection(sec string) string {
	sec = strings.TrimSpace(sec)
	sec = strings.TrimPrefix(sec, "[")
	sec = strings.TrimSuffix(sec, "]")
	// Convert single backslashes to Wine user.reg's doubled-backslash format.
	var b strings.Builder
	for i := 0; i < len(sec); i++ {
		if sec[i] == '\\' {
			b.WriteString(`\\`)
			if i+1 < len(sec) && sec[i+1] == '\\' {
				i++
			}
		} else {
			b.WriteByte(sec[i])
		}
	}
	return b.String()
}

func escapeRegStringValue(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' {
			b.WriteString(`\\`)
			if i+1 < len(v) && v[i+1] == '\\' {
				i++
			}
		} else {
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

func isAllowedRegSection(sec string) bool {
	if sec == "" || strings.ContainsAny(sec, "[]\r\n") {
		return false
	}
	low := strings.ToLower(sec)
	return low == `software\\wine` || strings.HasPrefix(low, `software\\wine\\`)
}

func isRegSectionHeader(line, want string) bool {
	end := strings.IndexByte(line, ']')
	if end <= 1 {
		return false
	}
	return strings.EqualFold(line[1:end], want)
}

// SetPrefixWinVersion sets Wine's emulated Windows version directly in user.reg.
func SetPrefixWinVersion(prefixRoot, version string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(version))
	switch v {
	case "", "win11", "win10", "win81", "win8", "win7", "winxp":
	default:
		return "", fmt.Errorf("unsupported Windows version %q (use win11, win10, win81, win7, or winxp)", version)
	}
	prev, err := SetPrefixRegSection(prefixRoot, `Software\\Wine`, map[string]string{"Version": v})
	if err != nil {
		return "", err
	}
	return prev["Version"], nil
}

var virtualDesktopResRe = regexp.MustCompile(`^[0-9]{3,5}x[0-9]{3,5}$`)

// SetPrefixVirtualDesktop enables or disables Wine's virtual desktop directly in user.reg.
// Pass "off" or "" to disable, or "WxH" (e.g. "1280x720") to enable.
// Returns the previous active resolution (empty when disabled) for compatibility.
func SetPrefixVirtualDesktop(prefixRoot, resolution string) (string, error) {
	_, prevRes, err := SetPrefixVirtualDesktopWithName(prefixRoot, "", resolution)
	return prevRes, err
}

// SetPrefixVirtualDesktopWithName preserves the active desktop name (defaulting to
// "Default") so undoing an edit restores custom desktop names verbatim.
func SetPrefixVirtualDesktopWithName(prefixRoot, desktopName, resolution string) (prevName, prevRes string, err error) {
	res := strings.ToLower(strings.TrimSpace(resolution))
	if res == "off" || res == "none" || res == "false" {
		res = ""
	}
	if res != "" && !virtualDesktopResRe.MatchString(res) {
		return "", "", fmt.Errorf("invalid virtual desktop resolution %q (use WxH like 1280x720, or off)", resolution)
	}
	prevExp, err := ReadPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer`)
	if err != nil {
		return "", "", err
	}
	prevName = prevExp["desktop"]
	if prevName != "" {
		if desks, dErr := ReadPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer\\Desktops`); dErr == nil {
			prevRes = desks[strings.ToLower(prevName)]
		}
	}
	name := strings.TrimSpace(desktopName)
	if name == "" {
		if prevName != "" {
			name = prevName
		} else {
			name = "Default"
		}
	}
	if res == "" {
		if _, err := SetPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer`, map[string]string{"Desktop": ""}); err != nil {
			return "", "", err
		}
		if _, err := SetPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer\\Desktops`, map[string]string{name: ""}); err != nil {
			return "", "", err
		}
		return prevName, prevRes, nil
	}
	if _, err := SetPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer`, map[string]string{"Desktop": name}); err != nil {
		return "", "", err
	}
	if _, err := SetPrefixRegSection(prefixRoot, `Software\\Wine\\Explorer\\Desktops`, map[string]string{name: res}); err != nil {
		return "", "", err
	}
	return prevName, prevRes, nil
}

// DetectSystemCJKFont finds the best installed Japanese/CJK font family on the host
// so Japanese Visual Novels can map MS Gothic / MS Mincho instantly without winetricks.
func DetectSystemCJKFont(ctx context.Context) string {
	bin, err := exec.LookPath("fc-list")
	if err != nil {
		return ""
	}
	c, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(c, bin, ":lang=ja", "family").Output()
	if err != nil {
		return ""
	}
	var found []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		for _, part := range strings.Split(line, ",") {
			fam := strings.TrimSpace(part)
			if fam == "" || seen[strings.ToLower(fam)] {
				continue
			}
			seen[strings.ToLower(fam)] = true
			found = append(found, fam)
		}
	}
	preferred := []string{
		"Noto Sans CJK JP", "IPAexGothic", "IPAGothic", "IPAMonaGothic",
		"VL Gothic", "TakaoPGothic", "Source Han Sans JP", "BIZ UDGothic",
		"Hiragino Kaku Gothic ProN", "Droid Sans Fallback",
	}
	for _, want := range preferred {
		for _, fam := range found {
			if strings.EqualFold(fam, want) {
				return fam
			}
		}
	}
	if len(found) > 0 {
		return found[0]
	}
	return ""
}

// JapaneseFontSubstituteKeys lists the hardcoded Windows Japanese font families
// requested by Kirikiri, SiglusEngine, Nitroplus, BGI, AdvHD, YU-RIS, and RPG Maker.
var JapaneseFontSubstituteKeys = []string{
	"MS Gothic",
	"MS PGothic",
	"MS UI Gothic",
	"MS Mincho",
	"MS PMincho",
	"Meiryo",
	"Meiryo UI",
	"Yu Gothic",
	"Yu Gothic UI",
	"Yu Mincho",
}

// SetPrefixFontSubstitutes writes [Software\\Wine\\Fonts\\Replacements] directly in
// user.reg — an instant (~2ms), non-hanging replacement for `winetricks fakejapanese*`.
func SetPrefixFontSubstitutes(prefixRoot, fontFamily string) (map[string]string, error) {
	fontFamily = strings.TrimSpace(fontFamily)
	if fontFamily == "" {
		return nil, fmt.Errorf("a target font family is required for font_substitutes")
	}
	updates := make(map[string]string, len(JapaneseFontSubstituteKeys))
	for _, k := range JapaneseFontSubstituteKeys {
		updates[k] = fontFamily
	}
	return SetPrefixRegSection(prefixRoot, `Software\\Wine\\Fonts\\Replacements`, updates)
}

// ReadPrefixDLLOverrides parses [Software\\Wine\\DllOverrides] from user.reg.
func ReadPrefixDLLOverrides(prefixRoot string) (map[string]string, error) {
	path := filepath.Join(prefixRoot, "user.reg")
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := map[string]string{}
	inSection := false
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inSection = isDllOverridesHeader(line)
			continue
		}
		if !inSection || line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		key, val, ok := parseRegStringPair(line)
		if ok {
			out[strings.ToLower(key)] = val
		}
	}
	return out, sc.Err()
}

// SetPrefixDLLOverrides updates [Software\\Wine\\DllOverrides] inside user.reg
// atomically. An empty value deletes the entry. It returns the previous value
// for every key touched (empty string when the key was absent) so the edit can
// be undone exactly.
func SetPrefixDLLOverrides(prefixRoot string, updates map[string]string) (map[string]string, error) {
	if len(updates) == 0 {
		return map[string]string{}, nil
	}
	path := filepath.Join(prefixRoot, "user.reg")
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}

	normalized := make(map[string]string, len(updates))
	for k, v := range updates {
		name := normalizeDLLName(k)
		if name == "" {
			return nil, fmt.Errorf("invalid DLL name %q", k)
		}
		v = strings.TrimSpace(v)
		if v != "" && !validDLLOverrideValue(v) {
			return nil, fmt.Errorf("invalid DLL override mode %q for %s", v, name)
		}
		normalized[name] = v
	}

	prev := make(map[string]string, len(normalized))
	for k := range normalized {
		prev[k] = ""
	}
	recordedPrev := map[string]bool{}

	lines := strings.Split(string(raw), "\n")
	var out []string
	inSection := false
	foundSection := false
	handled := map[string]bool{}

	flushRemaining := func() {
		keys := make([]string, 0, len(normalized))
		for k := range normalized {
			if !handled[k] && normalized[k] != "" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = append(out, fmt.Sprintf("%q=%q", k, normalized[k]))
			handled[k] = true
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") {
			if inSection {
				flushRemaining()
			}
			inSection = isDllOverridesHeader(trimmed)
			if inSection {
				foundSection = true
			}
			out = append(out, line)
			continue
		}
		if inSection {
			if key, val, ok := parseRegStringPair(trimmed); ok {
				low := normalizeDLLName(strings.TrimPrefix(key, "*"))
				if want, targeted := normalized[low]; targeted {
					if !recordedPrev[low] {
						prev[low] = val
						recordedPrev[low] = true
					}
					if !handled[low] {
						handled[low] = true
						if want != "" {
							out = append(out, fmt.Sprintf("%q=%q", low, want))
						}
					}
					continue
				}
			}
		}
		out = append(out, line)
	}
	if inSection {
		flushRemaining()
	}
	if !foundSection {
		if len(out) > 0 && out[len(out)-1] != "" {
			out = append(out, "")
		}
		out = append(out, fmt.Sprintf("[Software\\\\Wine\\\\DllOverrides] %d", time.Now().Unix()))
		flushRemaining()
		out = append(out, "")
	}

	content := strings.Join(out, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := atomicfile.Write(path, []byte(content)); err != nil {
		return nil, fmt.Errorf("cannot write %s: %w", path, err)
	}
	return prev, nil
}

func isDllOverridesHeader(line string) bool {
	end := strings.IndexByte(line, ']')
	if end <= 1 {
		return false
	}
	return strings.EqualFold(line[1:end], `Software\\Wine\\DllOverrides`)
}

func parseRegStringPair(line string) (string, string, bool) {
	if !strings.HasPrefix(line, `"`) {
		return "", "", false
	}
	eq := strings.Index(line, `"="`)
	if eq < 1 {
		return "", "", false
	}
	if !strings.HasSuffix(line, `"`) || len(line) < eq+4 {
		return "", "", false
	}
	key := line[1:eq]
	val := line[eq+3 : len(line)-1]
	return key, val, true
}

var dllNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func normalizeDLLName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.TrimPrefix(name, "*")
	name = strings.TrimSuffix(name, ".dll")
	if name == "" || !dllNamePattern.MatchString(name) {
		return ""
	}
	return name
}

func validDLLOverrideValue(val string) bool {
	switch strings.ToLower(val) {
	case "native", "builtin", "native,builtin", "builtin,native", "n", "b", "n,b", "b,n", "disabled", "d":
		return true
	}
	return false
}

func isWinePrefixDir(dir string) bool {
	for _, marker := range []string{"system.reg", "user.reg", "drive_c", filepath.Join("pfx", "system.reg"), filepath.Join("pfx", "drive_c")} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

func validateSafePrefixPath(prefix string, requireExistingMarker bool) (string, error) {
	if strings.TrimSpace(prefix) == "" {
		return "", fmt.Errorf("no wine prefix configured")
	}
	clean := filepath.Clean(prefix)
	if !filepath.IsAbs(clean) || clean == "/" || clean == "." {
		return "", fmt.Errorf("refusing unsafe prefix path %q", prefix)
	}
	// Reject symlinks so a symlink cannot redirect rename/RemoveAll outside the prefix tree.
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to operate on symlink prefix %q", prefix)
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	home := userHomeDir()
	forbidden := []string{"/", "/home", "/etc", "/usr", "/var", "/tmp", "/opt", "/root", "/bin", "/lib"}
	if home != "" {
		forbidden = append(forbidden, filepath.Clean(home))
		if xdgData := os.Getenv("XDG_DATA_HOME"); xdgData != "" {
			forbidden = append(forbidden, filepath.Clean(xdgData), filepath.Join(filepath.Clean(xdgData), "hikari"))
		} else {
			forbidden = append(forbidden, filepath.Join(home, ".local", "share"), filepath.Join(home, ".local", "share", "hikari"))
		}
		if xdgCfg := os.Getenv("XDG_CONFIG_HOME"); xdgCfg != "" {
			forbidden = append(forbidden, filepath.Clean(xdgCfg), filepath.Join(filepath.Clean(xdgCfg), "hikari"))
		} else {
			forbidden = append(forbidden, filepath.Join(home, ".config"), filepath.Join(home, ".config", "hikari"))
		}
	}
	for _, f := range forbidden {
		if clean == f || strings.HasPrefix(f, clean+string(filepath.Separator)) {
			return "", fmt.Errorf("refusing to modify protected directory %q", prefix)
		}
	}
	if requireExistingMarker {
		if _, err := os.Lstat(clean); err == nil {
			defaultRoot := filepath.Clean(DefaultPrefixDir())
			underDefault := defaultRoot != "" && strings.HasPrefix(clean, defaultRoot+string(filepath.Separator))
			if !underDefault && !isWinePrefixDir(clean) {
				return "", fmt.Errorf("refusing to modify %q: directory does not look like a Wine prefix", prefix)
			}
		}
	}
	return clean, nil
}

// ResetPrefixBackup moves an existing prefix aside to a sibling backup folder
// instead of deleting it, so the reset can be undone cleanly without losing
// save files or installed runtimes.
func ResetPrefixBackup(prefix string) (string, error) {
	clean, err := validateSafePrefixPath(prefix, true)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(clean); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	stamp := time.Now().Format("20060102-150405")
	backup := fmt.Sprintf("%s.bak-%s", clean, stamp)
	for i := 1; i < 100; i++ {
		if _, err := os.Lstat(backup); os.IsNotExist(err) {
			break
		}
		backup = fmt.Sprintf("%s.bak-%s-%d", clean, stamp, i)
	}
	if err := os.Rename(clean, backup); err != nil {
		return "", fmt.Errorf("cannot move prefix to backup %s: %w", backup, err)
	}
	return backup, nil
}

// RestorePrefixBackup swaps a previously backed-up prefix back into place.
func RestorePrefixBackup(prefix, backup string) error {
	cleanPrefix, err := validateSafePrefixPath(prefix, true)
	if err != nil {
		return err
	}
	cleanBackup := filepath.Clean(backup)
	if cleanBackup == "" {
		return fmt.Errorf("prefix and backup paths are required")
	}
	if filepath.Dir(cleanPrefix) != filepath.Dir(cleanBackup) ||
		!strings.HasPrefix(filepath.Base(cleanBackup), filepath.Base(cleanPrefix)+".bak-") {
		return fmt.Errorf("backup %s does not belong to prefix %s", backup, prefix)
	}
	bInfo, err := os.Lstat(cleanBackup)
	if err != nil {
		return fmt.Errorf("backup %s no longer exists", backup)
	}
	if bInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to restore symlink backup %s", backup)
	}
	if _, err := os.Lstat(cleanPrefix); err == nil {
		if err := os.RemoveAll(cleanPrefix); err != nil {
			return fmt.Errorf("cannot replace recreated prefix %s: %w", cleanPrefix, err)
		}
	}
	return os.Rename(cleanBackup, cleanPrefix)
}

var winetricksVerbPattern = regexp.MustCompile(`^[A-Za-z0-9._=-]{1,64}$`)

// ValidateWinetricksVerbs rejects shell metacharacters and flags.
func ValidateWinetricksVerbs(verbs []string) error {
	if len(verbs) == 0 {
		return fmt.Errorf("at least one winetricks verb is required")
	}
	for _, v := range verbs {
		if strings.HasPrefix(v, "-") || !winetricksVerbPattern.MatchString(v) {
			return fmt.Errorf("invalid winetricks verb %q", v)
		}
	}
	return nil
}

var (
	winetricksPerVerbTimeout   = 5 * time.Minute
	winetricksHeavyVerbTimeout = 10 * time.Minute
	winetricksTotalTimeout     = 20 * time.Minute
)

func verbTimeout(verb string) time.Duration {
	low := strings.ToLower(strings.TrimSpace(verb))
	if strings.HasPrefix(low, "dotnet") || strings.HasPrefix(low, "vcrun") {
		return winetricksHeavyVerbTimeout
	}
	switch low {
	case "lavfilters", "d3dx9", "xact":
		return winetricksHeavyVerbTimeout
	}
	return winetricksPerVerbTimeout
}

// winetricks32OnlyVerbs will happily hang forever on 64-bit/proton prefixes qkx7
var winetricks32OnlyVerbs = map[string]string{
	"wmp11":    "wmp11 is 32-bit only and hangs on 64-bit/Proton prefixes; use GE-Proton or install 'quartz' and 'lavfilters' instead",
	"wmp10":    "wmp10 is 32-bit only and hangs on 64-bit/Proton prefixes; use GE-Proton or install 'quartz' and 'lavfilters' instead",
	"wmp9":     "wmp9 is 32-bit only and hangs on 64-bit/Proton prefixes; use GE-Proton or install 'quartz' and 'lavfilters' instead",
	"ie8":      "ie8 is 32-bit only and fails on 64-bit/Proton prefixes",
	"dotnet35": "dotnet35 frequently hangs on 64-bit/Proton prefixes; try 'dotnet48' or 'dotnet40' instead",
}

// RunWinetricks executes winetricks non-interactively against a prefix, running
// verbs one-by-one with strict timeouts, proper Proton/Wine WINESERVER & PATH
// wiring, already-installed skipping, and headless/no-GUI protection so it
// never hangs the daemon or MCP connection.
func RunWinetricks(ctx context.Context, r *engine.Runner, eng *engine.Manager, settings config.GameSettings, wineType string, verbs []string) (string, error) {
	if err := ValidateWinetricksVerbs(verbs); err != nil {
		return "", err
	}
	bin, err := exec.LookPath("winetricks")
	if err != nil {
		return "", fmt.Errorf("winetricks not found; install winetricks to apply prefix verbs")
	}
	env, err := SetupWineEnvVars(settings, wineType, "winetricks", userHomeDir())
	if err != nil {
		return "", err
	}
	prefixRoot := PrefixRoot(settings.WinePrefix, wineType)
	if wineType == WineProtonUmu || wineType == WineProtonDirect {
		env["WINEPREFIX"] = prefixRoot
	}

	// Determine whether the prefix is 64-bit so we can fail fast on 32-bit-only verbs.
	is64BitPrefix := wineType == WineProtonUmu || wineType == WineProtonDirect ||
		isDir(filepath.Join(prefixRoot, "drive_c", "windows", "syswow64"))

	// without WINESERVER pointing into the same proton/wine dir, winetricks grabs the host one and deadlocks
	wineBin := ""
	if settings.WineVersion.Bin != "" {
		if wineType == WinePlain {
			wineBin = settings.WineVersion.Bin
			SetupWineLibEnv(settings, wineType, wineBin, env)
		} else {
			base := filepath.Dir(settings.WineVersion.Bin)
			for _, rel := range []string{filepath.Join("files", "bin", "wine"), filepath.Join("dist", "bin", "wine")} {
				cand := filepath.Join(base, rel)
				if _, statErr := os.Stat(cand); statErr == nil {
					wineBin = cand
					break
				}
			}
			if wineBin == "" {
				return "", fmt.Errorf("could not locate Proton wine binary under %s", base)
			}
			// Also wire Proton's bundled libs & dlls so wine/wineserver run cleanly.
			lib, lib32 := WineLibs(wineBin)
			if lib != "" || lib32 != "" {
				baseLD := env["LD_LIBRARY_PATH"]
				if baseLD == "" {
					baseLD = os.Getenv("LD_LIBRARY_PATH")
				}
				env["LD_LIBRARY_PATH"] = joinPaths(lib, lib32, baseLD)
				if wine64, wine32 := filepath.Join(lib, "wine"), filepath.Join(lib32, "wine"); isDir(wine64) || isDir(wine32) {
					env["WINEDLLPATH"] = joinPaths(wine64, wine32)
				}
			}
		}
	} else if wineType == WineProtonUmu || wineType == WineProtonDirect {
		return "", fmt.Errorf("proton prefix requires a Proton binary to run winetricks; set wine_version.bin")
	} else if reqBin, reqErr := eng.Require(engine.Wine); reqErr == nil {
		wineBin = reqBin
	}
	if wineBin != "" {
		env["WINE"] = wineBin
		wineDir := filepath.Dir(wineBin)
		if ws := filepath.Join(wineDir, "wineserver"); fileExists(ws) {
			env["WINESERVER"] = ws
		}
		if w64 := filepath.Join(wineDir, "wine64"); fileExists(w64) {
			env["WINE64"] = w64
		}
		env["PATH"] = joinPaths(wineDir, os.Getenv("PATH"))
	}

	// Headless / strictly non-interactive flags so winetricks never spawns a
	// Zenity/KDialog popup or waits for interactive input on stdin.
	env["WINETRICKS_SUPER_QUIET"] = "1"
	env["WINETRICKS_GUI"] = "none"
	env["ZENITY"] = "/bin/true"
	env["KDIALOG"] = "/bin/true"
	env["WINEDEBUG"] = "-all"

	// Skip already-installed verbs and fail fast on known 32-bit-only hangs.
	installedSet := map[string]bool{}
	for _, iv := range ReadInstalledWinetricks(prefixRoot) {
		installedSet[strings.ToLower(iv)] = true
	}
	var toRun []string
	var skipped []string
	seenReq := map[string]bool{}
	for _, v := range verbs {
		low := strings.ToLower(strings.TrimSpace(v))
		if seenReq[low] {
			continue
		}
		seenReq[low] = true
		if installedSet[low] {
			skipped = append(skipped, v)
			continue
		}
		if is64BitPrefix {
			if reason, bad := winetricks32OnlyVerbs[low]; bad {
				return "", fmt.Errorf("skipped %s: %s", v, reason)
			}
		}
		toRun = append(toRun, v)
	}
	if len(toRun) == 0 {
		return fmt.Sprintf("Already installed in prefix: %s", strings.Join(skipped, ", ")), nil
	}

	totalCtx, totalCancel := context.WithTimeout(ctx, winetricksTotalTimeout)
	defer totalCancel()

	var applied []string
	for _, verb := range toRun {
		timeout := verbTimeout(verb)
		verbCtx, verbCancel := context.WithTimeout(totalCtx, timeout)
		res := r.Run(verbCtx, bin, []string{"-q", "-f", verb}, engine.RunOptions{
			Env:   env,
			Stdin: true,
			OnStdin: func(w *os.File) {
				_ = w.Close() // EOF right away or winetricks waits for Enter forever
			},
		})
		verbCancel()
		if res.Canceled || verbCtx.Err() != nil {
			// Kill any lingering wineserver in this prefix so future calls don't hang.
			if ws := env["WINESERVER"]; ws != "" {
				killCtx, killCancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = r.Run(killCtx, ws, []string{"-k"}, engine.RunOptions{Env: env})
				killCancel()
			}
			tail := filterWinetricksError(res.Stderr + "\n" + res.Stdout)
			if len(applied) > 0 {
				return "", fmt.Errorf("winetricks timed out on %q after %s (already installed: %s). Last output: %s",
					verb, timeout, strings.Join(applied, ", "), tail)
			}
			return "", fmt.Errorf("winetricks timed out on %q after %s (likely an interactive installer or stuck wineserver). Last output: %s",
				verb, timeout, tail)
		}
		if res.Err != nil {
			tail := filterWinetricksError(res.Stderr + "\n" + res.Stdout)
			if len(applied) > 0 {
				return "", fmt.Errorf("winetricks failed on %q (already installed: %s): %s", verb, strings.Join(applied, ", "), tail)
			}
			return "", fmt.Errorf("winetricks failed on %q: %s", verb, tail)
		}
		applied = append(applied, verb)
	}

	var parts []string
	if len(applied) > 0 {
		parts = append(parts, "installed "+strings.Join(applied, ", "))
	}
	if len(skipped) > 0 {
		parts = append(parts, "already installed: "+strings.Join(skipped, ", "))
	}
	return strings.Join(parts, "; "), nil
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// filterWinetricksError extracts the meaningful tail of winetricks output,
// skipping boilerplate version banners and horizontal rules so the agent sees
// the actual failure reason instead of "Using winetricks ...".
func filterWinetricksError(raw string) string {
	var kept []string
	for _, line := range strings.Split(raw, "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "----") ||
			strings.HasPrefix(s, "Using winetricks ") ||
			strings.HasPrefix(s, "Executing w_do_call") ||
			strings.HasPrefix(s, "Executing load_") ||
			strings.Contains(s, "latest upstream is") ||
			strings.Contains(s, "You are using a 64-bit WINEPREFIX") ||
			strings.Contains(s, "If you encounter problems, please retest") ||
			strings.Contains(s, "Note that many verbs only install 32-bit") {
			continue
		}
		kept = append(kept, s)
	}
	if len(kept) == 0 {
		return common.FirstLines(raw, 4)
	}
	if len(kept) > 6 {
		kept = kept[len(kept)-6:]
	}
	return strings.Join(kept, " | ")
}

// SelectWineType exposes the wine type resolution for prefix management RPCs.
func SelectWineType(settings config.GameSettings, eng *engine.Manager) (string, error) {
	return selectWine(settings, eng)
}
