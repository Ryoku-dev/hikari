package launch

import (
	"debug/pe"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// DependencyReport summarizes Windows PE architecture, imported DLLs,
// missing runtime dependencies (mapped to winetricks verbs), unregistered
// mod-loader proxy DLLs in the game folder, and engine/locale hints.
type DependencyReport struct {
	ExePath              string   `json:"exe_path,omitempty"`
	Arch                 string   `json:"arch,omitempty"` // "x86", "x64", or "unknown"
	GraphicsAPIs         []string `json:"graphics_apis,omitempty"`
	EngineHints          []string `json:"engine_hints,omitempty"`
	AntiCheat            []string `json:"anti_cheat,omitempty"`
	LocaleHints          []string `json:"locale_hints,omitempty"`
	MissingDLLs          []string `json:"missing_dlls,omitempty"`
	RecommendedVerbs     []string `json:"recommended_verbs,omitempty"`
	UnregisteredProxyDLL []string `json:"unregistered_proxy_dlls,omitempty"`
	ProxyDLLsFound       []string `json:"proxy_dlls_found,omitempty"`
	ScannedFiles         int      `json:"scanned_files"`
}

// Known proxy DLL names commonly used by mod loaders, OptiScaler, ReShade,
// Special K, BepInEx, RED4ext, UE4SS, ASI loaders, etc.
var knownProxyDLLs = map[string]bool{
	"version.dll":   true,
	"winmm.dll":     true,
	"dinput8.dll":   true,
	"dxgi.dll":      true,
	"d3d11.dll":     true,
	"d3d9.dll":      true,
	"d3d12.dll":     true,
	"dsound.dll":    true,
	"winhttp.dll":   true,
	"xinput1_3.dll": true,
	"xinput1_4.dll": true,
	"dwmapi.dll":    true,
	"dbghelp.dll":   true,
	"iphlpapi.dll":  true,
	"msimg32.dll":   true,
	"opengl32.dll":  true,
}

type dllVerbRule struct {
	prefixes []string
	verb     string
	reason   string
}

var dllVerbRules = []dllVerbRule{
	{prefixes: []string{"msvcp140", "vcruntime140", "concrt140", "vccorlib140", "vcomp140"}, verb: "vcrun2022", reason: "Visual C++ 2015-2022 runtime"},
	{prefixes: []string{"msvcp120", "msvcr120", "vcomp120"}, verb: "vcrun2013", reason: "Visual C++ 2013 runtime"},
	{prefixes: []string{"msvcp110", "msvcr110", "vcomp110"}, verb: "vcrun2012", reason: "Visual C++ 2012 runtime"},
	{prefixes: []string{"msvcp100", "msvcr100", "vcomp100"}, verb: "vcrun2010", reason: "Visual C++ 2010 runtime"},
	{prefixes: []string{"msvcp90", "msvcr90"}, verb: "vcrun2008", reason: "Visual C++ 2008 runtime"},
	{prefixes: []string{"msvcp80", "msvcr80"}, verb: "vcrun2005", reason: "Visual C++ 2005 runtime"},
	{prefixes: []string{"d3dx9_"}, verb: "d3dx9", reason: "DirectX 9 helper DLLs"},
	{prefixes: []string{"d3dx10_"}, verb: "d3dx10", reason: "DirectX 10 helper DLLs"},
	{prefixes: []string{"d3dx11_"}, verb: "d3dx11_43", reason: "DirectX 11 helper DLLs"},
	{prefixes: []string{"d3dcompiler_47"}, verb: "d3dcompiler_47", reason: "Direct3D HLSL shader compiler 47"},
	{prefixes: []string{"d3dcompiler_43"}, verb: "d3dcompiler_43", reason: "Direct3D HLSL shader compiler 43"},
	{prefixes: []string{"xaudio2_", "x3daudio", "xapofx"}, verb: "xact", reason: "XAudio2 / XACT audio runtime"},
	{prefixes: []string{"mfplat", "mfreadwrite", "mf.dll", "evr.dll"}, verb: "mf", reason: "Windows Media Foundation"},
	{prefixes: []string{"quartz.dll", "wmvcore"}, verb: "quartz", reason: "DirectShow / WMV video playback"},
	{prefixes: []string{"mscoree.dll"}, verb: "dotnet48", reason: ".NET Framework runtime"},
	{prefixes: []string{"microsoft.xna"}, verb: "xna40", reason: "Microsoft XNA Framework 4.0"},
	{prefixes: []string{"physx", "physxloader"}, verb: "physx", reason: "NVIDIA PhysX runtime"},
	{prefixes: []string{"openal32"}, verb: "openal", reason: "OpenAL audio runtime"},
	{prefixes: []string{"dmusic"}, verb: "directmusic", reason: "DirectMusic legacy audio runtime"},
}

// AnalyzeDependencies inspects a Windows game executable, nearby DLLs, and its
// Wine prefix to detect binary architecture, missing runtime DLLs, suggested
// winetricks verbs, unregistered mod-loader proxy DLLs, and engine/locale hints.
func AnalyzeDependencies(exePath, gameDir, prefixPath, wineType string, activeOverrides map[string]string) DependencyReport {
	rep := DependencyReport{ExePath: exePath}
	if gameDir == "" && exePath != "" {
		gameDir = filepath.Dir(exePath)
	}

	// Build separate sets of DLLs available for 64-bit (system32) and 32-bit (syswow64)
	// alongside game-folder DLLs so 32-bit PE binaries don't falsely satisfy imports from 64-bit system32.
	avail64 := map[string]bool{}
	avail32 := map[string]bool{}
	scanDirs := []string{}
	if gameDir != "" {
		scanDirs = append(scanDirs, gameDir)
	}
	if exePath != "" {
		ed := filepath.Dir(exePath)
		if ed != "" && ed != gameDir {
			scanDirs = append(scanDirs, ed)
		}
	}

	var peTargets []string
	if exePath != "" {
		peTargets = append(peTargets, exePath)
	}

	for _, dir := range scanDirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			low := strings.ToLower(name)
			if e.IsDir() {
				switch low {
				case "bepinex":
					rep.EngineHints = appendUnique(rep.EngineHints, "BepInEx mod loader")
				case "red4ext", "r6":
					rep.EngineHints = appendUnique(rep.EngineHints, "REDengine / Cyberpunk")
				case "engine":
					rep.EngineHints = appendUnique(rep.EngineHints, "Unreal Engine")
				case "renpy":
					rep.EngineHints = appendUnique(rep.EngineHints, "Ren'Py")
				case "easyanticheat":
					rep.AntiCheat = appendUnique(rep.AntiCheat, "Easy Anti-Cheat")
				case "battleye":
					rep.AntiCheat = appendUnique(rep.AntiCheat, "BattlEye")
				case "gameguard":
					rep.AntiCheat = appendUnique(rep.AntiCheat, "nProtect GameGuard")
				}
				if strings.HasSuffix(low, "_data") {
					rep.EngineHints = appendUnique(rep.EngineHints, "Unity")
				}
				continue
			}
			if strings.HasSuffix(low, ".dll") {
				avail64[low] = true
				avail32[low] = true
				if knownProxyDLLs[low] {
					rep.ProxyDLLsFound = appendUnique(rep.ProxyDLLsFound, name)
				}
				if len(peTargets) < 25 {
					peTargets = append(peTargets, filepath.Join(dir, name))
				}
			}
			switch {
			case low == "unityplayer.dll" || low == "mono-2.0-bdwgc.dll" || low == "gameassembly.dll":
				rep.EngineHints = appendUnique(rep.EngineHints, "Unity")
			case strings.HasSuffix(low, "-win64-shipping.exe") || strings.Contains(low, "ue4prereq"):
				rep.EngineHints = appendUnique(rep.EngineHints, "Unreal Engine")
			case low == "re_chunk_000.pak":
				rep.EngineHints = appendUnique(rep.EngineHints, "RE Engine (Capcom)")
			case strings.HasPrefix(low, "libgodot") || (strings.Contains(low, "godot") && strings.HasSuffix(low, ".exe")):
				rep.EngineHints = appendUnique(rep.EngineHints, "Godot")
			case low == "nw.dll" || low == "nw_elf.dll":
				rep.EngineHints = appendUnique(rep.EngineHints, "RPG Maker MV/MZ (NW.js)")
			case low == "rpg_rt.exe" || strings.HasPrefix(low, "rgss") || strings.Contains(low, ".rgss"):
				rep.EngineHints = appendUnique(rep.EngineHints, "RPG Maker (Classic/RGSS)")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and directmusic/cjkfonts may be needed for JP RPG Maker titles")
			case strings.Contains(low, "saya") || strings.HasSuffix(low, ".npk") || strings.HasSuffix(low, ".npa"):
				rep.EngineHints = appendUnique(rep.EngineHints, "Nitroplus / Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8), fakejapanese_ipamona, and DirectShow/Media codecs (quartz/lavfilters/wmp11) often needed")
			case strings.HasSuffix(low, ".xp3") || strings.HasPrefix(low, "krkr"):
				rep.EngineHints = appendUnique(rep.EngineHints, "Kirikiri / KiriKiriZ Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8), fakejapanese_ipamona, and quartz/wmp11/lavfilters often needed")
			case low == "siglusengine.exe" || low == "scene.pck" || low == "gameexe.dat":
				rep.EngineHints = appendUnique(rep.EngineHints, "SiglusEngine Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8), fakejapanese_ipamona, and wmp11/lavfilters needed for OP movies")
			case low == "reallive.exe" || low == "seen.txt":
				rep.EngineHints = appendUnique(rep.EngineHints, "RealLive Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and fakejapanese_ipamona/quartz often needed")
			case low == "bgi.exe" || low == "bgi.gdb" || low == "sysgrp.arc":
				rep.EngineHints = appendUnique(rep.EngineHints, "BGI / Ethornell Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8), vcrun2005/2008, and fakejapanese_ipamona often needed")
			case strings.HasSuffix(low, ".pfs") || low == "artemis.ini":
				rep.EngineHints = appendUnique(rep.EngineHints, "Artemis Engine Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and fakejapanese_ipamona; GE-Proton recommended")
			case low == "cs2.exe" || strings.HasSuffix(low, ".int"):
				rep.EngineHints = appendUnique(rep.EngineHints, "CatSystem2 Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and DirectShow overrides (quartz/lavfilters) often needed")
			case low == "yuris.exe" || strings.HasSuffix(low, ".ypf"):
				rep.EngineHints = appendUnique(rep.EngineHints, "YU-RIS Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8), fakejapanese_ipamona, and lavfilters/quartz often needed")
			case strings.HasPrefix(low, "majiro") || low == "scenario.arc":
				rep.EngineHints = appendUnique(rep.EngineHints, "Majiro Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and fakejapanese_ipamona often needed")
			case low == "advhd.exe" || low == "rio.arc":
				rep.EngineHints = appendUnique(rep.EngineHints, "AdvHD Visual Novel")
				rep.LocaleHints = appendUnique(rep.LocaleHints, "Japanese locale (LANG=ja_JP.UTF-8) and wmp11/lavfilters/quartz often needed for videos")
			case strings.HasSuffix(low, ".rpa"):
				rep.EngineHints = appendUnique(rep.EngineHints, "Ren'Py")
			case strings.HasPrefix(low, "bink2") || strings.HasPrefix(low, "binkw"):
				rep.EngineHints = appendUnique(rep.EngineHints, "Bink Video")
			case low == "start_protected_game.exe" || strings.Contains(low, "easyanticheat"):
				rep.AntiCheat = appendUnique(rep.AntiCheat, "Easy Anti-Cheat")
			case strings.HasPrefix(low, "beclient") || strings.Contains(low, "battleye"):
				rep.AntiCheat = appendUnique(rep.AntiCheat, "BattlEye")
			case low == "vgk.sys":
				rep.AntiCheat = appendUnique(rep.AntiCheat, "Riot Vanguard")
			case strings.Contains(low, "eaanticheat"):
				rep.AntiCheat = appendUnique(rep.AntiCheat, "EA Javelin Anti-Cheat")
			case strings.HasPrefix(low, "npgg") || strings.Contains(low, "gameguard"):
				rep.AntiCheat = appendUnique(rep.AntiCheat, "nProtect GameGuard")
			}
		}
	}

	// Copy and normalize caller's activeOverrides (never mutate caller's map).
	ovNorm := map[string]string{}
	for k, v := range activeOverrides {
		norm := normalizeDLLOverrideKey(k)
		if norm != "" {
			ovNorm[norm] = v
		}
	}

	// Check Wine prefix system32 & syswow64 (case-insensitive) for already-installed DLLs.
	if prefixPath != "" {
		root := PrefixRoot(prefixPath, wineType)
		if winDir := findDirCaseInsensitive(filepath.Join(root, "drive_c"), "windows"); winDir != "" {
			readSystemDLLs := func(sub string, dst map[string]bool) bool {
				dir := findDirCaseInsensitive(winDir, sub)
				if dir == "" {
					return false
				}
				if entries, err := os.ReadDir(dir); err == nil {
					for _, e := range entries {
						if !e.IsDir() {
							low := strings.ToLower(e.Name())
							if strings.HasSuffix(low, ".dll") {
								dst[low] = true
							}
						}
					}
				}
				return true
			}
			readSystemDLLs("system32", avail64)
			hasSysWOW := readSystemDLLs("syswow64", avail32)
			// On 32-bit Wine prefixes there is no syswow64; system32 holds 32-bit DLLs.
			if !hasSysWOW {
				for k := range avail64 {
					avail32[k] = true
				}
			}
		}
		// Include user.reg overrides when checking proxy DLL and media stub registration.
		if regOv, err := ReadPrefixDLLOverrides(root); err == nil {
			for k, v := range regOv {
				norm := normalizeDLLOverrideKey(k)
				if norm != "" {
					if _, exists := ovNorm[norm]; !exists {
						ovNorm[norm] = v
					}
				}
			}
		}
	}

	// Inspect PE headers & import tables per binary architecture.
	const maxPESize = 256 << 20
	imported32 := map[string]bool{}
	imported64 := map[string]bool{}
	for _, target := range peTargets {
		info, err := os.Stat(target)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxPESize {
			continue
		}
		f, err := pe.Open(target)
		if err != nil {
			continue
		}
		rep.ScannedFiles++
		is32 := f.FileHeader.Machine == pe.IMAGE_FILE_MACHINE_I386
		if exePath != "" && target == exePath {
			switch f.FileHeader.Machine {
			case pe.IMAGE_FILE_MACHINE_I386:
				rep.Arch = "x86"
			case pe.IMAGE_FILE_MACHINE_AMD64, pe.IMAGE_FILE_MACHINE_ARM64:
				rep.Arch = "x64"
			default:
				rep.Arch = "unknown"
			}
		}
		if libs, err := f.ImportedLibraries(); err == nil {
			dst := imported64
			if is32 {
				dst = imported32
			}
			for _, lib := range libs {
				lowLib := strings.ToLower(strings.TrimSpace(lib))
				dst[lowLib] = true
				switch {
				case lowLib == "d3d12.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectX 12")
				case lowLib == "d3d11.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectX 11")
				case strings.HasPrefix(lowLib, "d3d10"):
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectX 10")
				case lowLib == "d3d9.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectX 9")
				case lowLib == "d3d8.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectX 8")
				case lowLib == "ddraw.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "DirectDraw / DX7")
				case lowLib == "opengl32.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "OpenGL")
				case lowLib == "vulkan-1.dll":
					rep.GraphicsAPIs = appendUnique(rep.GraphicsAPIs, "Vulkan")
				}
			}
		}
		_ = f.Close()
	}

	// Match imported DLLs against known runtime verb rules using the matching arch's DLL set.
	verbSet := map[string]bool{}
	checkImports := func(imported, avail map[string]bool) {
		for dll := range imported {
			for _, rule := range dllVerbRules {
				matched := false
				for _, pfx := range rule.prefixes {
					if strings.HasPrefix(dll, pfx) {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
				if !avail[dll] {
					rep.MissingDLLs = appendUnique(rep.MissingDLLs, dll)
					verbSet[rule.verb] = true
				} else if rule.verb == "mf" || rule.verb == "quartz" {
					// Wine ships stub quartz/mfplat DLLs that often fail on real WMV/H264 videos;
					// surface as a hint only if not overridden to native.
					base := normalizeDLLOverrideKey(dll)
					if !overrideEnablesNative(ovNorm[base]) {
						verbSet[rule.verb] = true
					}
				}
			}
		}
	}
	checkImports(imported32, avail32)
	checkImports(imported64, avail64)

	// Check proxy DLLs found in game folder against normalized overrides.
	for _, proxy := range rep.ProxyDLLsFound {
		base := normalizeDLLOverrideKey(proxy)
		if !overrideEnablesNative(ovNorm[base]) {
			rep.UnregisteredProxyDLL = appendUnique(rep.UnregisteredProxyDLL, proxy)
		}
	}

	for v := range verbSet {
		rep.RecommendedVerbs = append(rep.RecommendedVerbs, v)
	}
	sort.Strings(rep.GraphicsAPIs)
	sort.Strings(rep.AntiCheat)
	sort.Strings(rep.MissingDLLs)
	sort.Strings(rep.RecommendedVerbs)
	sort.Strings(rep.ProxyDLLsFound)
	sort.Strings(rep.UnregisteredProxyDLL)
	sort.Strings(rep.EngineHints)
	sort.Strings(rep.LocaleHints)
	return rep
}

func normalizeDLLOverrideKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	k = strings.TrimPrefix(k, "*")
	k = strings.TrimSuffix(k, ".dll")
	return k
}

func overrideEnablesNative(mode string) bool {
	tok := strings.TrimSpace(strings.ToLower(mode))
	if tok == "" {
		return false
	}
	first, _, _ := strings.Cut(tok, ",")
	first = strings.TrimSpace(first)
	return first == "n" || first == "native"
}

func findDirCaseInsensitive(parent, want string) string {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if e.IsDir() && strings.EqualFold(e.Name(), want) {
			return filepath.Join(parent, e.Name())
		}
	}
	return ""
}

func appendUnique(list []string, item string) []string {
	if slices.Contains(list, item) {
		return list
	}
	return append(list, item)
}
