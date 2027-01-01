package launch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// GPUInfo describes one detected graphics adapter.
type GPUInfo struct {
	Card       string `json:"card,omitempty"`
	Name       string `json:"name"`
	Vendor     string `json:"vendor"` // amd | nvidia | intel | unknown
	Driver     string `json:"driver,omitempty"`
	VRAMMB     int    `json:"vram_mb,omitempty"`
	Integrated bool   `json:"integrated,omitempty"`
}

// DisplayInfo describes one connected monitor / panel.
type DisplayInfo struct {
	Name       string `json:"name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	RefreshHz  int    `json:"refresh_hz,omitempty"`
	HDRCapable bool   `json:"hdr_capable,omitempty"`
	Scale      string `json:"scale,omitempty"`
}

// GamingTools records which Linux gaming helpers are installed on PATH.
type GamingTools struct {
	GameMode   bool `json:"gamemode"`
	MangoHud   bool `json:"mangohud"`
	Gamescope  bool `json:"gamescope"`
	Winetricks bool `json:"winetricks"`
}

// HardwareProfile is a portable snapshot of the user's machine used to tailor
// Linux game optimizations to ANY hardware (handheld, iGPU, hybrid laptop,
// mid-range, or high-end desktop).
type HardwareProfile struct {
	CPUModel          string        `json:"cpu_model,omitempty"`
	CPUCores          int           `json:"cpu_cores,omitempty"`
	CPUThreads        int           `json:"cpu_threads,omitempty"`
	IsX3D             bool          `json:"is_x3d,omitempty"`
	IsHybridCPU       bool          `json:"is_hybrid_cpu,omitempty"`
	RAMTotalMB        int           `json:"ram_total_mb,omitempty"`
	RAMAvailMB        int           `json:"ram_avail_mb,omitempty"`
	GPUs              []GPUInfo     `json:"gpus,omitempty"`
	PrimaryGPU        *GPUInfo      `json:"primary_gpu,omitempty"`
	HybridGPU         bool          `json:"hybrid_gpu,omitempty"`
	DisplayServer     string        `json:"display_server,omitempty"` // wayland | x11 | unknown
	Desktop           string        `json:"desktop,omitempty"`
	Displays          []DisplayInfo `json:"displays,omitempty"`
	FormFactor        string        `json:"form_factor,omitempty"` // handheld | laptop | desktop
	DeviceModel       string        `json:"device_model,omitempty"`
	OnBattery         bool          `json:"on_battery,omitempty"`
	Kernel            string        `json:"kernel,omitempty"`
	HasNTSync         bool          `json:"has_ntsync,omitempty"`
	MaxMapCount       int           `json:"max_map_count,omitempty"`
	NoFileLimit       uint64        `json:"nofile_limit,omitempty"`
	HasJapaneseLocale bool          `json:"has_japanese_locale,omitempty"`
	Tools             GamingTools   `json:"tools"`
	Tier              string        `json:"tier"` // handheld | igpu | entry | midrange | high-end | enthusiast
}

// MountInfo describes the mounted filesystem hosting a game or Wine prefix.
type MountInfo struct {
	MountPoint string `json:"mount_point,omitempty"`
	FSType     string `json:"fs_type,omitempty"`
	NoExec     bool   `json:"noexec,omitempty"`
	IsNonPOSIX bool   `json:"is_non_posix,omitempty"` // ntfs, ntfs3, fuseblk, exfat, vfat, msdos
}

type hardwareProbeEnv struct {
	procRoot string
	sysRoot  string
	devRoot  string
	getenv   func(string) string
	lookPath func(string) (string, error)
	runCmd   func(ctx context.Context, name string, args ...string) ([]byte, error)
	extraGPU []GPUInfo
}

// DetectHardware probes the local Linux host quickly (~5-15ms for sysfs/procfs
// plus bounded <=700ms optional helper probes) without requiring elevated privileges.
func DetectHardware(ctx context.Context, knownGPUs []GPUInfo) HardwareProfile {
	return detectHardwareWith(ctx, hardwareProbeEnv{
		procRoot: "/proc",
		sysRoot:  "/sys",
		devRoot:  "/dev",
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		runCmd:   runBoundedCmd,
		extraGPU: knownGPUs,
	})
}

func runBoundedCmd(ctx context.Context, name string, args ...string) ([]byte, error) {
	c, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	return exec.CommandContext(c, name, args...).Output()
}

func detectHardwareWith(ctx context.Context, env hardwareProbeEnv) HardwareProfile {
	var p HardwareProfile

	// 1. CPU
	p.CPUModel, p.CPUCores, p.CPUThreads = readCPUInfo(filepath.Join(env.procRoot, "cpuinfo"))
	if p.CPUThreads == 0 {
		p.CPUThreads = runtime.NumCPU()
	}
	if p.CPUCores == 0 {
		p.CPUCores = p.CPUThreads
	}
	lowCPU := strings.ToLower(p.CPUModel)
	p.IsX3D = strings.Contains(lowCPU, "x3d")
	p.IsHybridCPU = detectHybridCPU(lowCPU, filepath.Join(env.sysRoot, "devices", "system", "cpu"))

	// 2. RAM
	p.RAMTotalMB, p.RAMAvailMB = readMemInfo(filepath.Join(env.procRoot, "meminfo"))

	// 3. Kernel, NTSync & startup limits
	if raw, err := os.ReadFile(filepath.Join(env.procRoot, "sys", "kernel", "osrelease")); err == nil {
		p.Kernel = strings.TrimSpace(string(raw))
	}
	if _, err := os.Stat(filepath.Join(env.devRoot, "ntsync")); err == nil {
		p.HasNTSync = true
	}
	if raw, err := os.ReadFile(filepath.Join(env.procRoot, "sys", "vm", "max_map_count")); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && n > 0 {
			p.MaxMapCount = n
		}
	}
	var rl syscall.Rlimit
	if syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl) == nil {
		p.NoFileLimit = rl.Cur
	}
	p.HasJapaneseLocale = detectJapaneseLocale(ctx, env)

	// 4. GPUs (DRM sysfs + optional nvidia-smi / extraGPU names)
	p.GPUs = detectDRMGPUs(filepath.Join(env.sysRoot, "class", "drm"))
	mergeKnownGPUs(&p.GPUs, env.extraGPU)
	enrichNvidiaGPUs(ctx, env, &p.GPUs)
	if len(p.GPUs) > 0 {
		classifyGPUs(&p)
	}

	// 5. Display server, desktop & monitors
	if env.getenv("WAYLAND_DISPLAY") != "" {
		p.DisplayServer = "wayland"
	} else if env.getenv("DISPLAY") != "" {
		p.DisplayServer = "x11"
	} else {
		p.DisplayServer = "unknown"
	}
	p.Desktop = strings.TrimSpace(env.getenv("XDG_CURRENT_DESKTOP"))
	p.Displays = detectDisplays(ctx, env)

	// 6. Form factor & battery state
	p.FormFactor, p.DeviceModel, p.OnBattery = detectFormFactorAndPower(env.sysRoot)

	// 7. Gaming helper binaries on PATH
	hasBin := func(name string) bool {
		if env.lookPath == nil {
			return false
		}
		_, err := env.lookPath(name)
		return err == nil
	}
	p.Tools = GamingTools{
		GameMode:   hasBin("gamemoderun"),
		MangoHud:   hasBin("mangohud"),
		Gamescope:  hasBin("gamescope"),
		Winetricks: hasBin("winetricks"),
	}

	// 8. Hardware tier classification
	p.Tier = classifyHardwareTier(p)
	return p
}

func readCPUInfo(path string) (model string, cores, threads int) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, 0
	}
	defer f.Close()
	coreIDs := map[string]struct{}{}
	physID := "0"
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "processor":
			threads++
		case "model name", "Hardware":
			if model == "" && v != "" {
				model = v
			}
		case "physical id":
			physID = v
		case "core id":
			coreIDs[physID+":"+v] = struct{}{}
		case "cpu cores":
			if cores == 0 {
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					cores = n
				}
			}
		}
	}
	if len(coreIDs) > cores {
		cores = len(coreIDs)
	}
	return model, cores, threads
}

func detectHybridCPU(lowCPU, cpuSysDir string) bool {
	// Intel 12th/13th/14th/Core Ultra hybrid P+E core chips.
	if strings.Contains(lowCPU, "intel") {
		if strings.Contains(lowCPU, "core(tm) ultra") || strings.Contains(lowCPU, "12th gen") ||
			strings.Contains(lowCPU, "13th gen") || strings.Contains(lowCPU, "14th gen") {
			return true
		}
	}
	// Check sysfs for heterogeneous max frequencies across CPUs (P-cores vs E-cores or AMD Zen4/Zen4c).
	matches, err := filepath.Glob(filepath.Join(cpuSysDir, "cpu[0-9]*", "cpufreq", "cpuinfo_max_freq"))
	if err != nil || len(matches) < 2 {
		return false
	}
	minF, maxF := 0, 0
	for _, m := range matches {
		b, err := os.ReadFile(m)
		if err != nil {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || v <= 0 {
			continue
		}
		if minF == 0 || v < minF {
			minF = v
		}
		if v > maxF {
			maxF = v
		}
	}
	return minF > 0 && maxF > 0 && float64(maxF-minF)/float64(maxF) >= 0.12
}

func readMemInfo(path string) (totalMB, availMB int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalMB = kb / 1024
		case "MemAvailable:":
			availMB = kb / 1024
		}
	}
	return totalMB, availMB
}

func detectDRMGPUs(drmDir string) []GPUInfo {
	entries, err := os.ReadDir(drmDir)
	if err != nil {
		return nil
	}
	var out []GPUInfo
	cardRe := regexp.MustCompile(`^card[0-9]+$`)
	for _, ent := range entries {
		if !cardRe.MatchString(ent.Name()) {
			continue
		}
		devDir := filepath.Join(drmDir, ent.Name(), "device")
		vendorRaw, err := os.ReadFile(filepath.Join(devDir, "vendor"))
		if err != nil {
			continue
		}
		vendor := pciVendorName(strings.TrimSpace(string(vendorRaw)))
		driver := ""
		if link, err := os.Readlink(filepath.Join(devDir, "driver")); err == nil {
			driver = filepath.Base(link)
		}
		vramMB := 0
		if raw, err := os.ReadFile(filepath.Join(devDir, "mem_info_vram_total")); err == nil {
			if bytesVal, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil && bytesVal > 0 {
				vramMB = int(bytesVal / (1024 * 1024))
			}
		}
		deviceID := ""
		if raw, err := os.ReadFile(filepath.Join(devDir, "device")); err == nil {
			deviceID = strings.TrimSpace(string(raw))
		}
		name := strings.ToUpper(vendor) + " GPU"
		if deviceID != "" {
			name = fmt.Sprintf("%s GPU (%s)", strings.ToUpper(vendor), deviceID)
		}
		out = append(out, GPUInfo{
			Card:   ent.Name(),
			Name:   name,
			Vendor: vendor,
			Driver: driver,
			VRAMMB: vramMB,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Card < out[j].Card })
	return out
}

func pciVendorName(hexID string) string {
	switch strings.ToLower(strings.TrimSpace(hexID)) {
	case "0x1002", "0x1022":
		return "amd"
	case "0x10de":
		return "nvidia"
	case "0x8086":
		return "intel"
	default:
		return "unknown"
	}
}

func mergeKnownGPUs(gpus *[]GPUInfo, known []GPUInfo) {
	if len(known) == 0 {
		return
	}
	used := make([]bool, len(known))
	matched := make([]bool, len(*gpus))

	apply := func(g *GPUInfo, k GPUInfo) {
		if k.Name != "" {
			g.Name = k.Name
		}
		if g.Vendor == "unknown" && k.Vendor != "" {
			g.Vendor = strings.ToLower(k.Vendor)
		}
		if g.VRAMMB == 0 && k.VRAMMB > 0 {
			g.VRAMMB = k.VRAMMB
		}
	}

	// Pass 1: same vendor and matching integrated/discrete role (using sysfs
	// VRAM carveout as a strong signal on dual-AMD systems so a dGPU name is
	// never applied onto an iGPU or vice versa).
	for i := range *gpus {
		g := &(*gpus)[i]
		if g.VRAMMB == 0 {
			continue
		}
		gIGPU := isLikelyIntegratedGPU(*g)
		bestJ := -1
		bestDiff := int(^uint(0) >> 1)
		for j, k := range known {
			if used[j] || !strings.EqualFold(g.Vendor, k.Vendor) {
				continue
			}
			kIGPU := isLikelyIntegratedGPU(k)
			if kIGPU != gIGPU {
				continue
			}
			if k.VRAMMB > 0 {
				diff := g.VRAMMB - k.VRAMMB
				if diff < 0 {
					diff = -diff
				}
				if diff < bestDiff {
					bestDiff = diff
					bestJ = j
				}
			} else if bestJ < 0 {
				bestJ = j
			}
		}
		if bestJ >= 0 {
			apply(g, known[bestJ])
			used[bestJ] = true
			matched[i] = true
		}
	}

	// Pass 2: match remaining cards by vendor (skipping obvious iGPU/dGPU VRAM
	// contradictions).
	for i := range *gpus {
		if matched[i] {
			continue
		}
		g := &(*gpus)[i]
		for j, k := range known {
			if used[j] {
				continue
			}
			if !strings.EqualFold(g.Vendor, k.Vendor) && g.Vendor != "unknown" {
				continue
			}
			if g.VRAMMB > 0 && strings.EqualFold(g.Vendor, k.Vendor) {
				kIGPU := isLikelyIntegratedGPU(k)
				if kIGPU && g.VRAMMB >= 4096 {
					continue
				}
				if !kIGPU && g.VRAMMB <= 2048 {
					continue
				}
			}
			apply(g, k)
			used[j] = true
			matched[i] = true
			break
		}
	}
	for j, k := range known {
		if !used[j] && k.Name != "" {
			*gpus = append(*gpus, GPUInfo{
				Name:   k.Name,
				Vendor: strings.ToLower(k.Vendor),
				VRAMMB: k.VRAMMB,
			})
		}
	}
}

func enrichNvidiaGPUs(ctx context.Context, env hardwareProbeEnv, gpus *[]GPUInfo) {
	if env.runCmd == nil || env.lookPath == nil {
		return
	}
	if _, err := env.lookPath("nvidia-smi"); err != nil {
		return
	}
	out, err := env.runCmd(ctx, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	idx := 0
	for _, line := range lines {
		parts := strings.Split(line, ",")
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		vram, _ := strconv.Atoi(strings.TrimSpace(parts[1]))
		for idx < len(*gpus) && (*gpus)[idx].Vendor != "nvidia" {
			idx++
		}
		if idx < len(*gpus) {
			(*gpus)[idx].Name = name
			if vram > 0 {
				(*gpus)[idx].VRAMMB = vram
			}
			idx++
		} else {
			// Append NVIDIA GPUs when nvidia_drm.modeset=0 hides them from DRM sysfs.
			*gpus = append(*gpus, GPUInfo{
				Name:   name,
				Vendor: "nvidia",
				Driver: "nvidia",
				VRAMMB: vram,
			})
			idx = len(*gpus)
		}
	}
}

var amdAPUVegaRe = regexp.MustCompile(`\bvega\s*(3|6|7|8|9|10|11)\b`)

func isLikelyIntegratedGPU(g GPUInfo) bool {
	low := strings.ToLower(g.Name)
	switch g.Vendor {
	case "intel":
		if strings.Contains(low, "arc a") || strings.Contains(low, "arc b") {
			// Discrete Intel Arc A380/A580/A750/A770/B570/B580 (vs integrated Arc Graphics).
			return false
		}
		if g.VRAMMB >= 4096 {
			return false
		}
		return true
	case "amd":
		// Check integrated Ryzen Vega APUs (e.g. "Radeon RX Vega 8") before the generic "rx " dGPU check.
		if amdAPUVegaRe.MatchString(low) {
			return true
		}
		if strings.Contains(low, "rx ") || strings.Contains(low, "radeon pro") || strings.Contains(low, "vega 56") || strings.Contains(low, "vega 64") {
			return false
		}
		if strings.Contains(low, "radeon graphics") || strings.Contains(low, "780m") || strings.Contains(low, "760m") ||
			strings.Contains(low, "680m") || strings.Contains(low, "660m") || strings.Contains(low, "890m") ||
			strings.Contains(low, "vangogh") || strings.Contains(low, "van gogh") || strings.Contains(low, "rembrandt") ||
			strings.Contains(low, "phoenix") || strings.Contains(low, "raphael") || strings.Contains(low, "granite ridge") ||
			strings.Contains(low, "renoir") || strings.Contains(low, "cezanne") || strings.Contains(low, "barcelo") ||
			strings.Contains(low, "picasso") || strings.Contains(low, "raven") {
			return true
		}
		// Sysfs fallback when no marketing name was resolved: AMD APUs typically report 512MB-2048MB carveout VRAM.
		if g.VRAMMB > 0 && g.VRAMMB <= 2048 && !strings.Contains(low, "rx") {
			return true
		}
	case "nvidia":
		return false
	}
	return false
}

func classifyGPUs(p *HardwareProfile) {
	hasIGPU, hasDGPU := false, false
	bestIdx := 0
	bestScore := -1
	for i := range p.GPUs {
		p.GPUs[i].Integrated = isLikelyIntegratedGPU(p.GPUs[i])
		if p.GPUs[i].Integrated {
			hasIGPU = true
		} else {
			hasDGPU = true
		}
		score := p.GPUs[i].VRAMMB
		if !p.GPUs[i].Integrated {
			score += 100000
		}
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	p.HybridGPU = hasIGPU && hasDGPU
	primary := p.GPUs[bestIdx]
	p.PrimaryGPU = &primary
}

func detectDisplays(ctx context.Context, env hardwareProbeEnv) []DisplayInfo {
	// Try Hyprland live monitor JSON first if running Hyprland (gives exact Hz + HDR/bitdepth).
	if env.runCmd != nil && env.lookPath != nil && strings.Contains(strings.ToLower(env.getenv("XDG_CURRENT_DESKTOP")), "hyprland") {
		if _, err := env.lookPath("hyprctl"); err == nil {
			if out, err := env.runCmd(ctx, "hyprctl", "monitors", "-j"); err == nil {
				if ds := parseHyprctlMonitors(out); len(ds) > 0 {
					return ds
				}
			}
		}
	}
	// Try xrandr on X11 for exact active resolution + refresh rate.
	if env.runCmd != nil && env.lookPath != nil && env.getenv("WAYLAND_DISPLAY") == "" && env.getenv("DISPLAY") != "" {
		if _, err := env.lookPath("xrandr"); err == nil {
			if out, err := env.runCmd(ctx, "xrandr", "--current"); err == nil {
				if ds := parseXrandrDisplays(out); len(ds) > 0 {
					return ds
				}
			}
		}
	}
	// Portable zero-dependency DRM sysfs fallback (works on every Wayland/X11 desktop).
	return detectDRMDisplays(filepath.Join(env.sysRoot, "class", "drm"))
}

func parseHyprctlMonitors(raw []byte) []DisplayInfo {
	var mons []struct {
		Name        string  `json:"name"`
		Width       int     `json:"width"`
		Height      int     `json:"height"`
		RefreshRate float64 `json:"refreshRate"`
		Scale       float64 `json:"scale"`
		Disabled    bool    `json:"disabled"`
		ColorMgmt   string  `json:"colorManagementPreset"`
		BitDepth    int     `json:"bitdepth"`
	}
	if json.Unmarshal(raw, &mons) != nil {
		return nil
	}
	var out []DisplayInfo
	for _, m := range mons {
		if m.Disabled || m.Width <= 0 || m.Height <= 0 {
			continue
		}
		hdr := strings.Contains(strings.ToLower(m.ColorMgmt), "hdr")
		sc := ""
		if m.Scale > 0 && m.Scale != 1 {
			sc = fmt.Sprintf("%.2gx", m.Scale)
		}
		out = append(out, DisplayInfo{
			Name:       m.Name,
			Width:      m.Width,
			Height:     m.Height,
			RefreshHz:  int(m.RefreshRate + 0.5),
			HDRCapable: hdr,
			Scale:      sc,
		})
	}
	return out
}

var xrandrModeRe = regexp.MustCompile(`^\s*(\d+)x(\d+)\s+([0-9]+(?:\.[0-9]+)?)\*`)

func parseXrandrDisplays(raw []byte) []DisplayInfo {
	var out []DisplayInfo
	cur := ""
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, " ") && strings.Contains(line, " connected") {
			fields := strings.Fields(line)
			if len(fields) > 0 {
				cur = fields[0]
			}
			continue
		}
		if cur != "" {
			if m := xrandrModeRe.FindStringSubmatch(line); len(m) == 4 {
				w, _ := strconv.Atoi(m[1])
				h, _ := strconv.Atoi(m[2])
				hz, _ := strconv.ParseFloat(m[3], 64)
				out = append(out, DisplayInfo{
					Name:      cur,
					Width:     w,
					Height:    h,
					RefreshHz: int(hz + 0.5),
				})
				cur = ""
			}
		}
	}
	return out
}

func detectDRMDisplays(drmDir string) []DisplayInfo {
	entries, err := os.ReadDir(drmDir)
	if err != nil {
		return nil
	}
	var out []DisplayInfo
	for _, ent := range entries {
		if !strings.Contains(ent.Name(), "-") {
			continue
		}
		base := filepath.Join(drmDir, ent.Name())
		status, err := os.ReadFile(filepath.Join(base, "status"))
		if err != nil || strings.TrimSpace(string(status)) != "connected" {
			continue
		}
		modes, err := os.ReadFile(filepath.Join(base, "modes"))
		if err != nil {
			continue
		}
		firstLine := strings.TrimSpace(strings.Split(string(modes), "\n")[0])
		wStr, hStr, ok := strings.Cut(firstLine, "x")
		if !ok {
			continue
		}
		// Extract leading digits of height (handles 1920x1080p60, 2560x1440@144, 1920x1080i).
		hDigits := leadingDigits(hStr)
		w, _ := strconv.Atoi(wStr)
		h, _ := strconv.Atoi(hDigits)
		if w > 0 && h > 0 {
			out = append(out, DisplayInfo{Name: ent.Name(), Width: w, Height: h})
		}
	}
	return out
}

func leadingDigits(s string) string {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return s[:i]
}

func detectFormFactorAndPower(sysRoot string) (formFactor, model string, onBattery bool) {
	readTrim := func(parts ...string) string {
		b, err := os.ReadFile(filepath.Join(append([]string{sysRoot}, parts...)...))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}
	product := readTrim("class", "dmi", "id", "product_name")
	board := readTrim("class", "dmi", "id", "board_name")
	chassis := readTrim("class", "dmi", "id", "chassis_type")
	model = product
	if model == "" || strings.EqualFold(model, "System Product Name") || strings.EqualFold(model, "To Be Filled By O.E.M.") {
		model = board
	}

	lowName := strings.ToLower(product + " " + board)
	handheldMarkers := []string{
		"steam deck", "jupiter", "galileo", "rog ally", "legion go",
		"ayaneo", "aya neo", "gpd win", "onexplayer", "claw a1m", "claw 8", "aokzoe",
	}
	for _, marker := range handheldMarkers {
		if strings.Contains(lowName, marker) {
			formFactor = "handheld"
			break
		}
	}

	// Check system battery presence & discharging state (ignore wireless peripheral batteries with scope=Device).
	hasBattery := false
	psDir := filepath.Join(sysRoot, "class", "power_supply")
	if entries, err := os.ReadDir(psDir); err == nil {
		for _, ent := range entries {
			t := readTrim("class", "power_supply", ent.Name(), "type")
			if !strings.EqualFold(t, "Battery") {
				continue
			}
			scope := readTrim("class", "power_supply", ent.Name(), "scope")
			if strings.EqualFold(scope, "Device") {
				continue
			}
			hasBattery = true
			st := readTrim("class", "power_supply", ent.Name(), "status")
			if strings.EqualFold(st, "Discharging") {
				onBattery = true
			}
		}
	}

	if formFactor == "" {
		switch chassis {
		case "8", "9", "10", "11", "14", "31", "32":
			formFactor = "laptop"
		default:
			if hasBattery {
				formFactor = "laptop"
			} else {
				formFactor = "desktop"
			}
		}
	}
	return formFactor, model, onBattery
}

var pciDeviceIDParenRe = regexp.MustCompile(`\(0x[0-9a-f]+\)`)

func classifyHardwareTier(p HardwareProfile) string {
	if p.FormFactor == "handheld" {
		return "handheld"
	}
	if p.PrimaryGPU == nil {
		return "entry"
	}
	if p.PrimaryGPU.Integrated {
		return "igpu"
	}
	vram := p.PrimaryGPU.VRAMMB
	// Strip "(0x....)" PCI device IDs so hex IDs like "(0x6800)" don't match model numbers.
	low := pciDeviceIDParenRe.ReplaceAllString(strings.ToLower(p.PrimaryGPU.Name), "")
	switch {
	case vram >= 15360 || strings.Contains(low, "4090") || strings.Contains(low, "5090") || strings.Contains(low, "5080") || strings.Contains(low, "7900 xtx") || strings.Contains(low, "9070 xt"):
		if vram >= 20000 || strings.Contains(low, "4090") || strings.Contains(low, "5090") {
			return "enthusiast"
		}
		return "high-end"
	case vram >= 10000 || strings.Contains(low, "4070") || strings.Contains(low, "3080") || strings.Contains(low, "7800") || strings.Contains(low, "7700") || strings.Contains(low, "6800") || strings.Contains(low, "9070"):
		return "high-end"
	case vram >= 6000:
		return "midrange"
	case vram > 0:
		return "entry"
	default:
		return "midrange"
	}
}

// FormatHardwareProfile formats the full hardware profile for hikari_inspect(scope="hardware")
// and hikari_diagnose(focus="performance"|"all").
func FormatHardwareProfile(p HardwareProfile) string {
	var lines []string
	tierLine := fmt.Sprintf("Hardware tier: %s | Form factor: %s", p.Tier, p.FormFactor)
	if p.DeviceModel != "" {
		tierLine += fmt.Sprintf(" (%s)", p.DeviceModel)
	}
	if p.OnBattery {
		tierLine += " [ON BATTERY]"
	}
	lines = append(lines, tierLine)

	if p.CPUModel != "" || p.CPUThreads > 0 {
		cpuLine := fmt.Sprintf("CPU: %s (%d cores / %d threads)", p.CPUModel, p.CPUCores, p.CPUThreads)
		var tags []string
		if p.IsX3D {
			tags = append(tags, "3D V-Cache")
		}
		if p.IsHybridCPU {
			tags = append(tags, "hybrid P/E cores")
		}
		if len(tags) > 0 {
			cpuLine += " [" + strings.Join(tags, ", ") + "]"
		}
		lines = append(lines, cpuLine)
	}

	if p.RAMTotalMB > 0 {
		lines = append(lines, fmt.Sprintf("RAM: %.1f GiB total (%.1f GiB available)",
			float64(p.RAMTotalMB)/1024.0, float64(p.RAMAvailMB)/1024.0))
	}

	if len(p.GPUs) > 0 {
		var gs []string
		for _, g := range p.GPUs {
			role := "dGPU"
			if g.Integrated {
				role = "iGPU"
			}
			desc := fmt.Sprintf("%s (%s, %s", g.Name, g.Vendor, role)
			if g.VRAMMB > 0 {
				desc += fmt.Sprintf(", %.1f GiB VRAM", float64(g.VRAMMB)/1024.0)
			}
			if g.Driver != "" {
				desc += ", driver=" + g.Driver
			}
			desc += ")"
			gs = append(gs, desc)
		}
		gpuLine := "GPUs: " + strings.Join(gs, "; ")
		if p.HybridGPU {
			gpuLine += " [HYBRID iGPU+dGPU]"
		}
		lines = append(lines, gpuLine)
	}

	dispLine := fmt.Sprintf("Display server: %s", p.DisplayServer)
	if p.Desktop != "" {
		dispLine += " (" + p.Desktop + ")"
	}
	if len(p.Displays) > 0 {
		var ds []string
		for _, d := range p.Displays {
			s := fmt.Sprintf("%dx%d", d.Width, d.Height)
			if d.RefreshHz > 0 {
				s += fmt.Sprintf("@%dHz", d.RefreshHz)
			}
			if d.HDRCapable {
				s += " HDR"
			}
			ds = append(ds, s)
		}
		dispLine += " | Monitors: " + strings.Join(ds, ", ")
	}
	lines = append(lines, dispLine)

	var caps []string
	if p.Kernel != "" {
		caps = append(caps, "kernel="+p.Kernel)
	}
	if p.HasNTSync {
		caps = append(caps, "ntsync=yes")
	} else {
		caps = append(caps, "ntsync=no")
	}
	if p.MaxMapCount > 0 {
		if p.MaxMapCount < 262144 {
			caps = append(caps, fmt.Sprintf("max_map_count=%d(LOW)", p.MaxMapCount))
		} else {
			caps = append(caps, fmt.Sprintf("max_map_count=%d", p.MaxMapCount))
		}
	}
	if p.HasJapaneseLocale {
		caps = append(caps, "ja_JP.UTF-8=yes")
	} else {
		caps = append(caps, "ja_JP.UTF-8=no")
	}
	var availTools, missTools []string
	check := func(name string, ok bool) {
		if ok {
			availTools = append(availTools, name)
		} else {
			missTools = append(missTools, name)
		}
	}
	check("gamemoderun", p.Tools.GameMode)
	check("mangohud", p.Tools.MangoHud)
	check("gamescope", p.Tools.Gamescope)
	check("winetricks", p.Tools.Winetricks)
	if len(availTools) > 0 {
		caps = append(caps, "tools="+strings.Join(availTools, ","))
	}
	if len(missTools) > 0 {
		caps = append(caps, "missing_tools="+strings.Join(missTools, ","))
	}
	lines = append(lines, "Linux stack: "+strings.Join(caps, " | "))
	return strings.Join(lines, "\n")
}

// FormatHardwareOneLine produces a compact summary for preloaded MCP instructions.
func FormatHardwareOneLine(p HardwareProfile) string {
	var parts []string
	parts = append(parts, fmt.Sprintf("tier=%s (%s%s)", p.Tier, p.FormFactor, func() string {
		if p.OnBattery {
			return ", on battery"
		}
		return ""
	}()))
	if p.PrimaryGPU != nil {
		gpu := p.PrimaryGPU.Name
		if p.PrimaryGPU.VRAMMB > 0 {
			gpu += fmt.Sprintf(" %.0fGB", float64(p.PrimaryGPU.VRAMMB)/1024.0)
		}
		if p.HybridGPU {
			gpu += " [hybrid iGPU+dGPU]"
		}
		parts = append(parts, "GPU="+gpu)
	}
	if p.CPUModel != "" {
		parts = append(parts, fmt.Sprintf("CPU=%s (%dc/%dt)", p.CPUModel, p.CPUCores, p.CPUThreads))
	}
	if p.RAMTotalMB > 0 {
		parts = append(parts, fmt.Sprintf("RAM=%.0fGB", float64(p.RAMTotalMB)/1024.0))
	}
	if len(p.Displays) > 0 {
		d := p.Displays[0]
		s := fmt.Sprintf("%dx%d", d.Width, d.Height)
		if d.RefreshHz > 0 {
			s += fmt.Sprintf("@%dHz", d.RefreshHz)
		}
		if d.HDRCapable {
			s += " HDR"
		}
		parts = append(parts, fmt.Sprintf("display=%s %s", p.DisplayServer, s))
	} else {
		parts = append(parts, "display="+p.DisplayServer)
	}
	var stack []string
	if p.HasNTSync {
		stack = append(stack, "ntsync")
	}
	if p.Tools.GameMode {
		stack = append(stack, "gamemode")
	}
	if p.Tools.MangoHud {
		stack = append(stack, "mangohud")
	}
	if p.Tools.Gamescope {
		stack = append(stack, "gamescope")
	}
	if len(stack) > 0 {
		parts = append(parts, "stack="+strings.Join(stack, ","))
	}
	return strings.Join(parts, " | ")
}

func detectJapaneseLocale(ctx context.Context, env hardwareProbeEnv) bool {
	if env.runCmd == nil || env.lookPath == nil {
		return false
	}
	if _, err := env.lookPath("locale"); err != nil {
		return false
	}
	out, err := env.runCmd(ctx, "locale", "-a")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(strings.ToLower(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "ja_jp.utf") || strings.HasPrefix(line, "ja_jp.sjis") || line == "ja_jp" {
			return true
		}
	}
	return false
}

// InspectMount identifies the filesystem type and noexec/non-POSIX flags for a path.
func InspectMount(path string) MountInfo {
	return inspectMountFrom("/proc/mounts", path)
}

func inspectMountFrom(procMounts, target string) MountInfo {
	if strings.TrimSpace(target) == "" {
		return MountInfo{}
	}
	clean := filepath.Clean(target)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(resolved)
	}
	raw, err := os.ReadFile(procMounts)
	if err != nil {
		return MountInfo{}
	}
	var best MountInfo
	bestLen := -1
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		mp := unescapeMountPath(fields[1])
		fsType := strings.ToLower(fields[2])
		opts := strings.Split(fields[3], ",")
		if mp != "/" && !strings.HasPrefix(clean, mp+"/") && clean != mp {
			continue
		}
		if len(mp) > bestLen {
			bestLen = len(mp)
			noexec := false
			for _, o := range opts {
				if o == "noexec" {
					noexec = true
					break
				}
			}
			nonPosix := fsType == "ntfs" || fsType == "ntfs3" || fsType == "fuseblk" ||
				fsType == "exfat" || fsType == "vfat" || fsType == "msdos"
			best = MountInfo{
				MountPoint: mp,
				FSType:     fsType,
				NoExec:     noexec,
				IsNonPOSIX: nonPosix,
			}
		}
	}
	return best
}

func unescapeMountPath(s string) string {
	s = strings.ReplaceAll(s, `\040`, " ")
	s = strings.ReplaceAll(s, `\011`, "\t")
	return s
}
