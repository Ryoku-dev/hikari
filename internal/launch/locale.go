package launch

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// UserLocalesDir is where we compile per-game glibc locales so we never touch /etc/locale.gen or need sudo.
func UserLocalesDir(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		return ""
	}
	return filepath.Join(dataDir, "locales")
}

var gameLocaleRe = regexp.MustCompile(`^([a-z]{2,3}_[A-Z]{2})\.(UTF-8|utf8|SHIFT_JIS|Shift_JIS|SJIS|sjis|EUC-JP|eucJP|CP932|cp932|GBK|gbk|BIG5|big5|ISO-8859-1|ISO-8859-15)$`)

func ValidateGameLocale(raw string) (source, charmap, canonical string, err error) {
	s := strings.TrimSpace(raw)
	m := gameLocaleRe.FindStringSubmatch(s)
	if len(m) != 3 {
		return "", "", "", fmt.Errorf("unsupported game locale %q (examples: ja_JP.UTF-8, ja_JP.SHIFT_JIS, zh_CN.UTF-8, ko_KR.UTF-8)", raw)
	}
	source = m[1]
	switch strings.ToLower(m[2]) {
	case "utf-8", "utf8":
		charmap = "UTF-8"
	case "shift_jis", "sjis":
		charmap = "SHIFT_JIS"
	case "euc-jp", "eucjp":
		charmap = "EUC-JP"
	case "cp932":
		charmap = "CP932"
	case "gbk":
		charmap = "GBK"
	case "big5":
		charmap = "BIG5"
	case "iso-8859-1":
		charmap = "ISO-8859-1"
	case "iso-8859-15":
		charmap = "ISO-8859-15"
	default:
		charmap = m[2]
	}
	canonical = source + "." + charmap
	return source, charmap, canonical, nil
}

func normalizeLocaleName(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.Trim(s, `"`)
	s = strings.ReplaceAll(s, "-", "")
	s = strings.ReplaceAll(s, "_", "")
	return s
}

// IsLocaleActive runs `locale` with inherited LANG/LC_*/LOCPATH stripped to prove glibc actually loads loc.
func IsLocaleActive(ctx context.Context, loc, locPath string) bool {
	bin, err := exec.LookPath("locale")
	if err != nil {
		return false
	}
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin)
	baseEnv := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "LANG=") || strings.HasPrefix(kv, "LC_") || strings.HasPrefix(kv, "LOCPATH=") {
			continue
		}
		baseEnv = append(baseEnv, kv)
	}
	baseEnv = append(baseEnv, "LANG="+loc, "LC_ALL="+loc)
	if locPath != "" {
		baseEnv = append(baseEnv, "LOCPATH="+locPath)
	}
	cmd.Env = baseEnv
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return false
	}
	errLow := strings.ToLower(stderr.String())
	if strings.Contains(errLow, "cannot set") || strings.Contains(errLow, "no such file") || strings.Contains(errLow, "warning") {
		return false
	}
	want := normalizeLocaleName(loc)
	for _, line := range strings.Split(stdout.String(), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok && k == "LC_CTYPE" {
			return normalizeLocaleName(v) == want
		}
	}
	return false
}

func LocaleStatus(ctx context.Context, loc, userDir string) (hostOK, userOK bool, activeName string) {
	_, _, canonical, err := ValidateGameLocale(loc)
	if err != nil {
		return false, false, ""
	}
	if IsLocaleActive(ctx, canonical, "") {
		return true, false, canonical
	}
	if userDir != "" {
		if IsLocaleActive(ctx, canonical, userDir) {
			return false, true, canonical
		}
		// some glibc builds insist on lowercase .utf8 instead of .UTF-8 vzm4
		if strings.HasSuffix(canonical, ".UTF-8") {
			alt := strings.TrimSuffix(canonical, ".UTF-8") + ".utf8"
			if IsLocaleActive(ctx, alt, userDir) {
				return false, true, alt
			}
		}
	}
	return false, false, ""
}

func EnsureUserLocale(ctx context.Context, userDir, requested string) (activeName string, alreadyReady bool, usedUserDir bool, err error) {
	src, charmap, canonical, err := ValidateGameLocale(requested)
	if err != nil {
		return "", false, false, err
	}
	if userDir == "" {
		return "", false, false, fmt.Errorf("Hikari user locale directory is unavailable")
	}

	hostOK, userOK, found := LocaleStatus(ctx, canonical, userDir)
	if hostOK {
		return found, true, false, nil
	}
	if userOK {
		return found, true, true, nil
	}

	bin, err := exec.LookPath("localedef")
	if err != nil {
		return "", false, false, fmt.Errorf("localedef is not installed on this system (cannot compile per-game locale %s)", canonical)
	}
	if err := os.MkdirAll(userDir, 0o755); err != nil {
		return "", false, false, fmt.Errorf("cannot create per-game locale folder: %w", err)
	}

	outDir := filepath.Join(userDir, canonical)
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// glibc's localedef exits 1 on SHIFT_JIS's "not ASCII compatible" warning even when it worked fine.
	// -c makes it emit the files anyway, then LocaleStatus decides whether it's actually real.
	cmd := exec.CommandContext(runCtx, bin, "-c", "--no-archive", "-i", src, "-f", charmap, outDir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	_, userOK, found = LocaleStatus(ctx, canonical, userDir)
	if !userOK {
		_ = os.RemoveAll(outDir)
		if runErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if first, _, ok := strings.Cut(msg, "\n"); ok {
				msg = first
			}
			if msg == "" {
				msg = runErr.Error()
			}
			return "", false, false, fmt.Errorf("could not compile isolated locale %s (no system files were touched): %s", canonical, msg)
		}
		return "", false, false, fmt.Errorf("compiled %s into %s, but glibc did not activate it via LOCPATH", canonical, userDir)
	}
	return found, false, true, nil
}

func ApplyGameLocaleEnv(ctx context.Context, env map[string]string, userDir string) {
	if env == nil || userDir == "" {
		return
	}
	var want string
	for _, k := range []string{"LC_ALL", "LANG", "HOST_LC_ALL"} {
		if v := strings.TrimSpace(env[k]); v != "" && !strings.EqualFold(v, "C") && !strings.EqualFold(v, "POSIX") {
			want = v
			break
		}
	}
	if want == "" {
		return
	}
	// skip spawning `locale` if nobody ever compiled a custom one
	if len(ListUserLocales(userDir)) == 0 {
		return
	}
	hostOK, userOK, _ := LocaleStatus(ctx, want, userDir)
	if hostOK || !userOK {
		return
	}
	if cur := strings.TrimSpace(env["LOCPATH"]); cur != "" {
		for _, part := range strings.Split(cur, string(os.PathListSeparator)) {
			if filepath.Clean(part) == filepath.Clean(userDir) {
				return
			}
		}
		env["LOCPATH"] = userDir + string(os.PathListSeparator) + cur
		return
	}
	env["LOCPATH"] = userDir
}

func ListUserLocales(userDir string) []string {
	if userDir == "" {
		return nil
	}
	entries, err := os.ReadDir(userDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}
