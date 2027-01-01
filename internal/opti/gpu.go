package opti

import (
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

var (
	intelDiscreteArcRe  = regexp.MustCompile(`\bARC\s+[AB]\d`)
	amdIntegratedVegaRe = regexp.MustCompile(`\bVEGA\s*(3|6|7|8|9|10|11)\b`)
	amdIntegratedAPURe  = regexp.MustCompile(`\b(660|680|740|760|780|840|860|880|890)M\b`)
)

func DetectGPUs() []GPU {
	gpus := detectViaLspci()
	if len(gpus) == 0 {
		gpus = detectViaSysfs()
	}
	if len(gpus) == 0 {
		return nil
	}
	primary := 0
	bestRank := gpuRank(gpus[0])
	for i := 1; i < len(gpus); i++ {
		if r := gpuRank(gpus[i]); r > bestRank {
			bestRank = r
			primary = i
		}
	}
	for i := range gpus {
		gpus[i].Primary = i == primary
	}
	sort.SliceStable(gpus, func(i, j int) bool { return gpus[i].Primary })
	return gpus
}

func gpuRank(g GPU) int {
	if isDiscreteGPU(g) {
		switch g.Architecture {
		case "rtx", "rdna4", "rdna1-3", "intel-arc":
			return 4
		case "gtx", "other-nvidia", "other-amd":
			return 3
		default:
			return 2
		}
	}
	if g.Architecture != "unknown" && g.Architecture != "other-intel" {
		return 1
	}
	return 0
}

func isDiscreteGPU(g GPU) bool {
	u := strings.ToUpper(g.Name)
	switch g.Vendor {
	case "NVIDIA":
		return true
	case "Intel":
		if intelDiscreteArcRe.MatchString(u) {
			return true
		}
		if g.Architecture == "intel-arc" && !strings.Contains(u, "ARC GRAPHICS") && !strings.Contains(u, "IRIS") && !strings.Contains(u, "UHD") {
			return true
		}
		return false
	case "AMD":
		if amdIntegratedVegaRe.MatchString(u) || amdIntegratedAPURe.MatchString(u) {
			return false
		}
		if strings.Contains(u, "RADEON GRAPHICS") {
			return false
		}
		if strings.Contains(u, "RX ") || strings.Contains(u, "RADEON PRO") || strings.Contains(u, "FIREPRO") ||
			strings.Contains(u, "VEGA 56") || strings.Contains(u, "VEGA 64") {
			return true
		}
		return g.Architecture == "rdna4" || g.Architecture == "rdna1-3"
	}
	return false
}

func detectViaLspci() []GPU {
	bin, err := exec.LookPath("lspci")
	if err != nil {
		return nil
	}
	useMM := true
	out, err := exec.Command(bin, "-mm").Output()
	if err != nil {
		useMM = false
		out, err = exec.Command(bin).Output()
		if err != nil {
			return nil
		}
	}
	var gpus []GPU
	for _, line := range strings.Split(string(out), "\n") {
		var name string
		if useMM {
			class, vendor, device, ok := parseLspciMM(line)
			if !ok || !isDisplayClass(class) {
				continue
			}
			name = strings.TrimSpace(device)
			if name == "" {
				continue
			}
			// Keep vendor hint if device token alone omits it.
			if vendorOf(name) == "Unknown" && vendor != "" {
				name = strings.TrimSpace(vendor + " " + name)
			}
		} else {
			if !isDisplayClass(line) {
				continue
			}
			name = gpuNameFromLine(line)
			if name == "" {
				continue
			}
		}
		gpus = append(gpus, GPU{
			Name:         name,
			Vendor:       vendorOf(name),
			Architecture: archOf(name),
		})
	}
	return gpus
}

func isDisplayClass(s string) bool {
	return strings.Contains(s, "VGA compatible controller") ||
		strings.Contains(s, "3D controller") ||
		strings.Contains(s, "Display controller")
}

func parseLspciMM(line string) (class, vendor, device string, ok bool) {
	var tokens []string
	i := 0
	for i < len(line) && len(tokens) < 3 {
		for i < len(line) && line[i] != '"' {
			i++
		}
		if i >= len(line) {
			break
		}
		i++ // skip opening quote
		var b strings.Builder
		for i < len(line) {
			c := line[i]
			i++
			if c == '\\' && i < len(line) {
				b.WriteByte(line[i])
				i++
				continue
			}
			if c == '"' {
				break
			}
			b.WriteByte(c)
		}
		tokens = append(tokens, b.String())
	}
	if len(tokens) < 3 {
		return "", "", "", false
	}
	return tokens[0], tokens[1], tokens[2], true
}

func gpuNameFromLine(line string) string {
	name := line
	if i := strings.Index(name, "controller:"); i >= 0 {
		name = name[i+len("controller:"):]
	} else if i := strings.Index(name, ": "); i >= 0 {
		name = name[i+2:]
	}
	if i := strings.Index(name, "(rev"); i >= 0 {
		name = name[:i]
	}
	name = strings.TrimSpace(name)
	open := strings.LastIndex(name, "[")
	close := strings.LastIndex(name, "]")
	if open >= 0 && close > open {
		if inner := strings.TrimSpace(name[open+1 : close]); inner != "" {
			return inner
		}
	}
	return name
}

func detectViaSysfs() []GPU {
	entries, err := os.ReadDir("/sys/class/drm")
	if err != nil {
		return nil
	}
	var gpus []GPU
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "card") || strings.Contains(name, "-") {
			continue
		}
		dev := "/sys/class/drm/" + name + "/device"
		vendor := strings.TrimSpace(readFileOr(dev+"/vendor", ""))
		device := strings.TrimSpace(readFileOr(dev+"/device", ""))
		switch vendor {
		case "0x10de", "0x1002", "0x8086":
		default:
			continue
		}
		g := GPU{Name: vendorName(vendor) + " GPU " + device}
		g.Vendor = vendorName(vendor)
		g.Architecture = sysfsArch(vendor, device)
		gpus = append(gpus, g)
	}
	return gpus
}

func sysfsArch(vendor, device string) string {
	dev := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(device), "0x"))
	switch strings.ToLower(strings.TrimSpace(vendor)) {
	case "0x10de":
		switch {
		case strings.HasPrefix(dev, "1e"), strings.HasPrefix(dev, "1f"),
			strings.HasPrefix(dev, "22"), strings.HasPrefix(dev, "24"),
			strings.HasPrefix(dev, "25"), strings.HasPrefix(dev, "26"),
			strings.HasPrefix(dev, "27"), strings.HasPrefix(dev, "28"),
			strings.HasPrefix(dev, "2b"), strings.HasPrefix(dev, "2c"),
			strings.HasPrefix(dev, "2d"):
			return "rtx"
		}
		return "other-nvidia"
	case "0x1002":
		switch {
		case strings.HasPrefix(dev, "755"), strings.HasPrefix(dev, "759"):
			return "rdna4"
		case strings.HasPrefix(dev, "744"), strings.HasPrefix(dev, "747"), strings.HasPrefix(dev, "748"),
			strings.HasPrefix(dev, "73a"), strings.HasPrefix(dev, "73b"), strings.HasPrefix(dev, "73d"),
			strings.HasPrefix(dev, "73e"), strings.HasPrefix(dev, "73f"), strings.HasPrefix(dev, "731"),
			strings.HasPrefix(dev, "734"):
			return "rdna1-3"
		}
		return "other-amd"
	case "0x8086":
		switch {
		case strings.HasPrefix(dev, "569"), strings.HasPrefix(dev, "56a"),
			strings.HasPrefix(dev, "56b"), strings.HasPrefix(dev, "56c"),
			strings.HasPrefix(dev, "e20"), strings.HasPrefix(dev, "e21"):
			return "intel-arc"
		}
		return "other-intel"
	}
	return "unknown"
}

func readFileOr(path, def string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return def
	}
	return string(b)
}

func vendorName(hex string) string {
	switch hex {
	case "0x10de":
		return "NVIDIA"
	case "0x1002":
		return "AMD"
	case "0x8086":
		return "Intel"
	}
	return "Unknown"
}

func vendorOf(name string) string {
	u := strings.ToUpper(name)
	switch {
	case strings.Contains(u, "NVIDIA") || strings.Contains(u, "GEFORCE") || strings.Contains(u, "RTX") || strings.Contains(u, "GTX"):
		return "NVIDIA"
	case strings.Contains(u, "AMD") || strings.Contains(u, "RADEON") || strings.Contains(u, "ATI") || strings.Contains(u, "NAVI"):
		return "AMD"
	case strings.Contains(u, "INTEL") || strings.Contains(u, "ARC") || strings.Contains(u, "IRIS") || strings.Contains(u, "UHD"):
		return "Intel"
	}
	return "Unknown"
}

func archOf(name string) string {
	u := strings.ToUpper(name)
	switch vendorOf(name) {
	case "NVIDIA":
		switch {
		case strings.Contains(u, "RTX "):
			return "rtx"
		case strings.Contains(u, "GTX "):
			return "gtx"
		}
		return "other-nvidia"
	case "AMD":
		if strings.Contains(u, "RX 90") || strings.Contains(u, "RX 9") && amdRxNumber(u) >= 9000 {
			return "rdna4"
		}
		if n := amdRxNumber(u); n >= 5000 {
			return "rdna1-3"
		}
		return "other-amd"
	case "Intel":
		if strings.Contains(u, "ARC") || strings.Contains(u, "B5") || strings.Contains(u, "A3") || strings.Contains(u, "A5") || strings.Contains(u, "A7") {
			return "intel-arc"
		}
		return "other-intel"
	}
	return "unknown"
}

func amdRxNumber(u string) int {
	i := strings.Index(u, "RX ")
	if i < 0 {
		return 0
	}
	rest := u[i+3:]
	n := 0
	for _, c := range rest {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
		if n > 9999 {
			return 0
		}
	}
	return n
}
