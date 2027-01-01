package launch

import (
	"os"
	"path/filepath"

	"hikari/internal/config"
)

func WineLibs(wineBin string) (lib, lib32 string) {
	if wineBin == "" {
		return "", ""
	}
	dir := filepath.Dir(wineBin)
	if isDir(filepath.Join(dir, "..", "lib")) {
		lib32 = filepath.Clean(filepath.Join(dir, "..", "lib"))
	}
	if isDir(filepath.Join(dir, "..", "lib64")) {
		lib = filepath.Clean(filepath.Join(dir, "..", "lib64"))
	}
	return lib, lib32
}

func SetupWineLibEnv(s config.GameSettings, wineType, wineBin string, env map[string]string) {
	if wineType != WinePlain || s.PreferSystemLibs || wineBin == "" {
		return
	}
	lib, lib32 := WineLibs(wineBin)
	if lib == "" && lib32 == "" {
		return
	}
	// Keep the game's own path (set from per-game settings by SetupEnvVars).
	// Without this the user's LD_LIBRARY_PATH workaround is silently dropped
	// and the daemon's environment is recorded as the "original" one.
	base := env["LD_LIBRARY_PATH"]
	if base == "" {
		base = os.Getenv("LD_LIBRARY_PATH")
	}
	if _, ok := env["ORIG_LD_LIBRARY_PATH"]; !ok {
		env["ORIG_LD_LIBRARY_PATH"] = base
	}
	env["LD_LIBRARY_PATH"] = joinPaths(lib, lib32, base)

	var gstPaths, wineDLLPaths []string
	if lib != "" {
		if gst := filepath.Join(lib, "gstreamer-1.0"); isDir(gst) {
			gstPaths = append(gstPaths, gst)
		}
		if w := filepath.Join(lib, "wine"); isDir(w) {
			wineDLLPaths = append(wineDLLPaths, w)
		}
	}
	if lib32 != "" {
		if gst := filepath.Join(lib32, "gstreamer-1.0"); isDir(gst) {
			gstPaths = append(gstPaths, gst)
		}
		if w := filepath.Join(lib32, "wine"); isDir(w) {
			wineDLLPaths = append(wineDLLPaths, w)
		}
	}
	if len(gstPaths) > 0 {
		env["GST_PLUGIN_SYSTEM_PATH_1_0"] = joinPaths(gstPaths...)
	}
	if len(wineDLLPaths) > 0 {
		env["WINEDLLPATH"] = joinPaths(wineDLLPaths...)
	}
}

func joinPaths(parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out != "" {
			out += ":"
		}
		out += p
	}
	return out
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
