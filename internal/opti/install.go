package opti

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

var InjectionDLLs = []string{
	"dxgi.dll", "winmm.dll", "version.dll", "dbghelp.dll",
	"d3d12.dll", "wininet.dll", "winhttp.dll", "OptiScaler.asi",
}

var releaseJunk = []string{
	"!! EXTRACT ALL FILES TO GAME FOLDER !!",
	"!! README_EXTRACT ALL FILES TO GAME FOLDER !!.txt",
	"setup_windows.bat",
	"setup_linux.sh",
}

const BackupDir = "OptiScalerBackup"

const ManifestFile = "hikari-optiscaler.json"

type Manifest struct {
	Version      string `json:"version"`
	InjectionDLL string `json:"injection_dll"`
	// HookSHA256 is the hash of the hook Hikari wrote. It tells a game that
	// replaced the hook apart from our own payload, including across a Hikari
	// upgrade where the payload we shipped last time is not the one on disk now.
	HookSHA256 string `json:"hook_sha256,omitempty"`
	// Files lists every relative path copied into the game directory (excluding
	// the hook DLL, which is backed up and restored separately) so uninstall
	// removes exactly what this release installed.
	Files []string `json:"files,omitempty"`
	// BackedUpFiles lists non-hook pre-existing game files that were backed up
	// into OptiScalerBackup/ before being overwritten, so uninstall restores them
	// instead of deleting game-shipped DLLs/mods.
	BackedUpFiles []string `json:"backed_up_files,omitempty"`
}

func HookName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "dxgi.dll"
	}
	if strings.Contains(name, ".") {
		return name
	}
	return name + ".dll"
}

func ValidInjection(name string) bool {
	for _, d := range InjectionDLLs {
		if strings.EqualFold(d, name) {
			return true
		}
	}
	return false
}

func findEntryCaseInsensitive(dir, name string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return e.Name(), true
		}
	}
	return "", false
}

func CopyVersionTree(versionDir, gameDir, injectionDLL string) error {
	if !ValidInjection(injectionDLL) {
		return fmt.Errorf("%q is not an OptiScaler hook name", injectionDLL)
	}
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		return err
	}

	prevManifest, hasPrev := ReadManifest(gameDir)
	prevFiles := make(map[string]bool, len(prevManifest.Files))
	for _, rel := range prevManifest.Files {
		prevFiles[strings.ToLower(filepath.ToSlash(rel))] = true
	}
	backedUpSet := map[string]bool{}
	for _, rel := range prevManifest.BackedUpFiles {
		if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
			continue
		}
		if _, err := os.Lstat(filepath.Join(gameDir, BackupDir, filepath.FromSlash(rel))); err == nil {
			backedUpSet[filepath.ToSlash(rel)] = true
		}
	}

	hook := filepath.Join(gameDir, injectionDLL)
	existingHookName := injectionDLL
	existingHookPath := hook
	foundExistingHook := false
	if _, err := os.Lstat(hook); err == nil {
		foundExistingHook = true
	} else if actual, ok := findEntryCaseInsensitive(gameDir, injectionDLL); ok {
		existingHookName = actual
		existingHookPath = filepath.Join(gameDir, actual)
		foundExistingHook = true
	}
	if foundExistingHook {
		backup := filepath.Join(gameDir, BackupDir)
		if err := os.MkdirAll(backup, 0o755); err != nil {
			return err
		}
		bakTarget := filepath.Join(backup, injectionDLL)
		hasBackup := false
		if _, err := os.Lstat(bakTarget); err == nil {
			hasBackup = true
		} else if actualBak, ok := findEntryCaseInsensitive(backup, injectionDLL); ok {
			bakTarget = filepath.Join(backup, actualBak)
			hasBackup = true
		}
		if !hasBackup {
			if err := os.Rename(existingHookPath, bakTarget); err != nil {
				return fmt.Errorf("cannot back up existing %s: %w", existingHookName, err)
			}
		} else if hookReplacedByGame(gameDir, existingHookPath, filepath.Join(versionDir, "OptiScaler.dll")) {
			// The game updated its own hook DLL after our first install: keep
			// the newest game copy as the backup so uninstall restores it.
			if err := os.Rename(existingHookPath, bakTarget); err != nil {
				return fmt.Errorf("cannot back up existing %s: %w", existingHookName, err)
			}
		} else if existingHookPath != hook {
			// Remove mixed-case copy of our own payload so we don't leave duplicates on Linux.
			_ = os.Remove(existingHookPath)
		}
	}

	var files []string
	err := filepath.Walk(versionDir, func(src string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(versionDir, src)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		name := strings.ToLower(info.Name())
		for _, junk := range releaseJunk {
			if strings.EqualFold(info.Name(), junk) {
				if info.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		dst := filepath.Join(gameDir, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if name == "optiscaler.dll" {
			return copyFile(src, hook)
		}
		relSlash := filepath.ToSlash(rel)
		if !hasPrev || !prevFiles[strings.ToLower(relSlash)] {
			if st, statErr := os.Lstat(dst); statErr == nil && st.Mode().IsRegular() {
				bakPath := filepath.Join(gameDir, BackupDir, filepath.FromSlash(relSlash))
				if _, bakErr := os.Lstat(bakPath); bakErr != nil {
					if err := copyFile(dst, bakPath); err != nil {
						return fmt.Errorf("cannot back up existing %s: %w", relSlash, err)
					}
				}
				backedUpSet[relSlash] = true
			}
		}
		if err := copyFile(src, dst); err != nil {
			return err
		}
		files = append(files, relSlash)
		return nil
	})
	if err != nil {
		return err
	}
	sort.Strings(files)
	backedUp := make([]string, 0, len(backedUpSet))
	for rel := range backedUpSet {
		backedUp = append(backedUp, rel)
	}
	sort.Strings(backedUp)
	manifest := Manifest{
		Version:       filepath.Base(versionDir),
		InjectionDLL:  injectionDLL,
		Files:         files,
		BackedUpFiles: backedUp,
	}
	if sum, err := fileSHA256(hook); err == nil {
		manifest.HookSHA256 = sum
	}
	m, _ := json.MarshalIndent(manifest, "", "  ")
	return atomicWrite(filepath.Join(gameDir, ManifestFile), m)
}

// hookReplacedByGame reports whether the hook DLL in the game directory is no
// longer the payload Hikari installed. The manifest records the hash of that
// payload; a difference means the game (or its updater) wrote its own DLL and
// the newest game copy must replace the stale backup. Manifests written before
// the hash existed fall back to comparing against the release payload about to
// be copied. If nothing can be read the backup is kept.
func hookReplacedByGame(gameDir, hook, payload string) bool {
	if m, ok := ReadManifest(gameDir); ok && m.HookSHA256 != "" {
		got, err := fileSHA256(hook)
		if err != nil {
			return false
		}
		return got != m.HookSHA256
	}
	cur, err := os.ReadFile(hook)
	if err != nil {
		return false
	}
	rel, err := os.ReadFile(payload)
	if err != nil {
		return false
	}
	return !bytes.Equal(cur, rel)
}

func fileSHA256(path string) (string, error) {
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

func ReadManifest(gameDir string) (Manifest, bool) {
	b, err := os.ReadFile(filepath.Join(gameDir, ManifestFile))
	if err != nil {
		return Manifest{}, false
	}
	var m Manifest
	if json.Unmarshal(b, &m) != nil {
		return Manifest{}, false
	}
	return m, true
}

func RemoveFromGameDir(gameDir string) error {
	if _, ok := ReadManifest(gameDir); !ok {
		return fmt.Errorf("no Hikari OptiScaler install found in %s", gameDir)
	}
	m, _ := ReadManifest(gameDir)
	// The manifest lives in the game folder, so it can be edited or damaged.
	// Never join an unchecked name onto the game directory: an empty or
	// traversing value would rename or remove something outside the install.
	if !ValidInjection(m.InjectionDLL) {
		return fmt.Errorf("%s names %q, which is not an OptiScaler hook", ManifestFile, m.InjectionDLL)
	}

	hook := filepath.Join(gameDir, m.InjectionDLL)
	hookPath := hook
	if _, err := os.Lstat(hookPath); err != nil {
		if actual, ok := findEntryCaseInsensitive(gameDir, m.InjectionDLL); ok {
			hookPath = filepath.Join(gameDir, actual)
		}
	}
	backup := filepath.Join(gameDir, BackupDir, m.InjectionDLL)
	backupExists := false
	if _, err := os.Lstat(backup); err == nil {
		backupExists = true
	} else if actualBak, ok := findEntryCaseInsensitive(filepath.Join(gameDir, BackupDir), m.InjectionDLL); ok {
		backup = filepath.Join(gameDir, BackupDir, actualBak)
		backupExists = true
	}
	if backupExists {
		if hookPath != hook {
			_ = os.Remove(hookPath)
		}
		if err := os.Rename(backup, hook); err != nil {
			return err
		}
	} else if _, err := os.Lstat(hookPath); err == nil {
		if err := os.Remove(hookPath); err != nil {
			return err
		}
	}

	restoredSet := map[string]bool{}
	cleanGameDir := filepath.Clean(gameDir)
	prefix := cleanGameDir + string(filepath.Separator)
	for _, rel := range m.BackedUpFiles {
		if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
			continue
		}
		bakPath := filepath.Join(cleanGameDir, BackupDir, filepath.FromSlash(rel))
		target := filepath.Join(cleanGameDir, filepath.FromSlash(rel))
		if !strings.HasPrefix(target, prefix) {
			continue
		}
		if _, err := os.Lstat(bakPath); err == nil {
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Rename(bakPath, target); err != nil {
				return err
			}
			restoredSet[strings.ToLower(filepath.ToSlash(rel))] = true
		}
	}

	if len(m.Files) > 0 {
		dirs := map[string]bool{}
		for _, rel := range m.Files {
			if rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
				continue
			}
			if restoredSet[strings.ToLower(filepath.ToSlash(rel))] {
				continue
			}
			target := filepath.Join(cleanGameDir, filepath.FromSlash(rel))
			if !strings.HasPrefix(target, prefix) {
				continue
			}
			if strings.EqualFold(filepath.Clean(target), filepath.Clean(hook)) {
				continue
			}
			_ = os.Remove(target)
			for d := filepath.Dir(target); d != cleanGameDir && strings.HasPrefix(d, prefix); d = filepath.Dir(d) {
				dirs[d] = true
			}
		}
		sortedDirs := make([]string, 0, len(dirs))
		for d := range dirs {
			sortedDirs = append(sortedDirs, d)
		}
		sort.Slice(sortedDirs, func(i, j int) bool {
			return len(sortedDirs[i]) > len(sortedDirs[j])
		})
		for _, d := range sortedDirs {
			_ = os.Remove(d)
		}
		for _, name := range []string{"OptiScaler.log", "OptiScaler.log.old", "fakenvapi.log", ManifestFile} {
			_ = os.Remove(filepath.Join(gameDir, name))
		}
		_ = os.RemoveAll(filepath.Join(gameDir, BackupDir))
		return nil
	}

	extras := []string{
		"OptiScaler.ini", "OptiScaler.log", "OptiScaler.log.old",
		"fakenvapi.dll", "fakenvapi.ini", "fakenvapi.log",
		"dlssg_to_fsr3_amd_is_better.dll", "dlss-enabler-headless.dll",
		"dlss-enabler-upscaler.dll", "GenFSR_DLSS",
		ManifestFile,
	}
	for _, name := range extras {
		_ = os.Remove(filepath.Join(gameDir, name))
	}
	for _, dir := range []string{"D3D12_Optiscaler", "DlssOverrides", "Licenses", BackupDir} {
		_ = os.RemoveAll(filepath.Join(gameDir, dir))
	}
	_ = os.Remove(filepath.Join(gameDir, "GenFSR_DLSS.dll"))
	return nil
}

func ConfigureINI(gameDir string, o InstallOptions, gpu GPU) error {
	ini := filepath.Join(gameDir, "OptiScaler.ini")
	if _, err := os.Stat(ini); err != nil {
		return fmt.Errorf("OptiScaler.ini missing; the release tree was not copied")
	}

	dx11, dx12, vulkan := "fsr22", "xess", "fsr21"
	switch gpu.Architecture {
	case "rtx":
		dx11, dx12, vulkan = "dlss", "dlss", "dlss"
	case "gtx", "intel-arc":
		dx11, dx12, vulkan = "xess", "xess", "fsr21"
	case "rdna4", "rdna1-3":
		dx11, dx12, vulkan = "fsr22_12", "fsr31", "fsr31"
	}
	if o.Upscaler == "fsr" {
		dx11, dx12, vulkan = "fsr22_12", "fsr31", "fsr31"
	} else if o.Upscaler == "xess" {
		dx11, dx12, vulkan = "xess", "xess", "fsr21"
	} else if o.Upscaler == "dlss" {
		dx11, dx12, vulkan = "dlss", "dlss", "dlss"
	}
	for _, kv := range [][2]string{
		{"Dx11Upscaler", dx11}, {"Dx12Upscaler", dx12}, {"VulkanUpscaler", vulkan},
	} {
		if err := IniSet(ini, "Upscalers", kv[0], kv[1]); err != nil {
			return err
		}
	}

	if gpu.Vendor == "NVIDIA" {
	} else if o.SpoofDLSS {
		if err := IniSet(ini, "Spoofing", "Dxgi", "auto"); err != nil {
			return err
		}
	} else {
		if err := IniSet(ini, "Spoofing", "Dxgi", "false"); err != nil {
			return err
		}
	}

	if o.FrameGen {
		fgIn := orStr(o.FGInput, "fsrfg")
		if err := IniSet(ini, "FrameGen", "Enabled", "true"); err != nil {
			return err
		}
		if err := IniSet(ini, "FrameGen", "FGInput", fgIn); err != nil {
			return err
		}
		if o.FGOutput != "" {
			if err := IniSet(ini, "FrameGen", "FGOutput", o.FGOutput); err != nil {
				return err
			}
		}
	}
	return nil
}

func defaultSpoof(gpu GPU) bool {
	return gpu.Vendor != "NVIDIA"
}

func orStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func GameDirFor(installPath, exePath string) string {
	if exePath != "" {
		if abs, err := filepath.Abs(exePath); err == nil {
			return filepath.Dir(abs)
		}
	}
	return installPath
}

func LocalVersions(storeDir string) []string {
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out
}
