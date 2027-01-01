package launch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectHardwareHybridNvidiaLaptopOnBattery(t *testing.T) {
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	dev := filepath.Join(root, "dev")
	_ = os.MkdirAll(dev, 0o755)

	writeFakeFile(t, filepath.Join(proc, "cpuinfo"), `
processor	: 0
model name	: 13th Gen Intel(R) Core(TM) i7-13700H
physical id	: 0
core id		: 0
cpu cores	: 14

processor	: 1
model name	: 13th Gen Intel(R) Core(TM) i7-13700H
physical id	: 0
core id		: 1
cpu cores	: 14
`)
	writeFakeFile(t, filepath.Join(proc, "meminfo"), "MemTotal:       16384000 kB\nMemAvailable:    9216000 kB\n")
	writeFakeFile(t, filepath.Join(proc, "sys", "kernel", "osrelease"), "6.14.2-arch1-1\n")
	writeFakeFile(t, filepath.Join(dev, "ntsync"), "")

	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0", "device", "vendor"), "0x8086\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card1", "device", "vendor"), "0x10de\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0-eDP-1", "status"), "connected\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0-eDP-1", "modes"), "2560x1600\n1920x1200\n")
	writeFakeFile(t, filepath.Join(sys, "class", "dmi", "id", "chassis_type"), "10\n")
	writeFakeFile(t, filepath.Join(sys, "class", "dmi", "id", "product_name"), "ThinkPad X1 Extreme\n")
	writeFakeFile(t, filepath.Join(sys, "class", "power_supply", "BAT0", "type"), "Battery\n")
	writeFakeFile(t, filepath.Join(sys, "class", "power_supply", "BAT0", "status"), "Discharging\n")

	p := detectHardwareWith(context.Background(), hardwareProbeEnv{
		procRoot: proc,
		sysRoot:  sys,
		devRoot:  dev,
		getenv: func(k string) string {
			if k == "WAYLAND_DISPLAY" {
				return "wayland-0"
			}
			if k == "XDG_CURRENT_DESKTOP" {
				return "KDE"
			}
			return ""
		},
		lookPath: func(bin string) (string, error) {
			if bin == "gamemoderun" || bin == "mangohud" || bin == "nvidia-smi" {
				return "/usr/bin/" + bin, nil
			}
			return "", os.ErrNotExist
		},
		runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "nvidia-smi" {
				return []byte("NVIDIA GeForce RTX 4060 Laptop GPU, 8188\n"), nil
			}
			return nil, os.ErrNotExist
		},
		extraGPU: []GPUInfo{{Name: "Intel Iris Xe Graphics", Vendor: "intel"}},
	})

	if !p.HybridGPU {
		t.Fatalf("expected HybridGPU=true, got %+v", p.GPUs)
	}
	if p.PrimaryGPU == nil || p.PrimaryGPU.Vendor != "nvidia" || p.PrimaryGPU.VRAMMB != 8188 {
		t.Fatalf("expected RTX 4060 primary GPU with 8188MB VRAM, got %+v", p.PrimaryGPU)
	}
	if p.FormFactor != "laptop" || !p.OnBattery {
		t.Fatalf("expected laptop on battery, got form=%s battery=%v", p.FormFactor, p.OnBattery)
	}
	if !p.IsHybridCPU || !p.HasNTSync {
		t.Fatalf("expected hybrid CPU and ntsync, got hybrid=%v ntsync=%v", p.IsHybridCPU, p.HasNTSync)
	}
	if p.Tier != "midrange" {
		t.Fatalf("expected midrange tier for 8GB RTX 4060 laptop, got %s", p.Tier)
	}
	if !p.Tools.GameMode || !p.Tools.MangoHud || p.Tools.Gamescope {
		t.Fatalf("unexpected tools: %+v", p.Tools)
	}
	formatted := FormatHardwareProfile(p)
	if !strings.Contains(formatted, "HYBRID iGPU+dGPU") || !strings.Contains(formatted, "ON BATTERY") || !strings.Contains(formatted, "ntsync=yes") {
		t.Fatalf("unexpected formatted profile:\n%s", formatted)
	}
}

func TestDetectHardwareHandheldAndHighEndDesktop(t *testing.T) {
	// Handheld (Steam Deck)
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	writeFakeFile(t, filepath.Join(proc, "cpuinfo"), "processor : 0\nmodel name : AMD Custom APU 0405\ncpu cores : 4\n")
	writeFakeFile(t, filepath.Join(proc, "meminfo"), "MemTotal: 15728640 kB\nMemAvailable: 11000000 kB\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0", "device", "vendor"), "0x1002\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0", "device", "mem_info_vram_total"), "1073741824\n")
	writeFakeFile(t, filepath.Join(sys, "class", "dmi", "id", "product_name"), "Jupiter\n")

	deck := detectHardwareWith(context.Background(), hardwareProbeEnv{
		procRoot: proc,
		sysRoot:  sys,
		devRoot:  filepath.Join(root, "dev"),
		getenv: func(k string) string {
			if k == "WAYLAND_DISPLAY" {
				return "wayland-0"
			}
			return ""
		},
		lookPath: func(bin string) (string, error) {
			if bin == "gamescope" {
				return "/usr/bin/gamescope", nil
			}
			return "", os.ErrNotExist
		},
		extraGPU: []GPUInfo{{Name: "AMD Radeon Graphics (VanGogh)", Vendor: "amd"}},
	})
	if deck.FormFactor != "handheld" || deck.Tier != "handheld" {
		t.Fatalf("expected handheld form factor & tier, got form=%s tier=%s", deck.FormFactor, deck.Tier)
	}
	if deck.PrimaryGPU == nil || !deck.PrimaryGPU.Integrated {
		t.Fatalf("expected integrated VanGogh GPU, got %+v", deck.PrimaryGPU)
	}

	// Enthusiast AMD X3D + 4K 144Hz HDR Hyprland desktop
	root2 := t.TempDir()
	proc2 := filepath.Join(root2, "proc")
	sys2 := filepath.Join(root2, "sys")
	writeFakeFile(t, filepath.Join(proc2, "cpuinfo"), "processor : 0\nmodel name : AMD Ryzen 7 9800X3D 8-Core Processor\ncpu cores : 8\n")
	writeFakeFile(t, filepath.Join(proc2, "meminfo"), "MemTotal: 65536000 kB\nMemAvailable: 50000000 kB\n")
	writeFakeFile(t, filepath.Join(sys2, "class", "drm", "card0", "device", "vendor"), "0x1002\n")
	writeFakeFile(t, filepath.Join(sys2, "class", "drm", "card0", "device", "mem_info_vram_total"), "25769803776\n")
	writeFakeFile(t, filepath.Join(sys2, "class", "dmi", "id", "chassis_type"), "3\n")

	desk := detectHardwareWith(context.Background(), hardwareProbeEnv{
		procRoot: proc2,
		sysRoot:  sys2,
		devRoot:  filepath.Join(root2, "dev"),
		getenv: func(k string) string {
			if k == "WAYLAND_DISPLAY" {
				return "wayland-1"
			}
			if k == "XDG_CURRENT_DESKTOP" {
				return "Hyprland"
			}
			return ""
		},
		lookPath: func(bin string) (string, error) { return "/usr/bin/" + bin, nil },
		runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "hyprctl" {
				return []byte(`[{"name":"DP-1","width":3840,"height":2160,"refreshRate":144.0,"scale":1.5,"disabled":false,"colorManagementPreset":"hdr","bitdepth":10}]`), nil
			}
			return nil, os.ErrNotExist
		},
		extraGPU: []GPUInfo{{Name: "AMD Radeon RX 7900 XTX", Vendor: "amd"}},
	})
	if desk.FormFactor != "desktop" || desk.Tier != "enthusiast" || !desk.IsX3D {
		t.Fatalf("expected enthusiast X3D desktop, got form=%s tier=%s x3d=%v", desk.FormFactor, desk.Tier, desk.IsX3D)
	}
	if len(desk.Displays) != 1 || desk.Displays[0].Width != 3840 || desk.Displays[0].RefreshHz != 144 || !desk.Displays[0].HDRCapable {
		t.Fatalf("expected 4K 144Hz HDR display, got %+v", desk.Displays)
	}
	oneLine := FormatHardwareOneLine(desk)
	if !strings.Contains(oneLine, "3840x2160@144Hz HDR") || !strings.Contains(oneLine, "tier=enthusiast") {
		t.Fatalf("unexpected one-line summary: %s", oneLine)
	}
}

func TestDetectHardwareEdgeCases(t *testing.T) {
	// 1. Desktop with wireless mouse battery (scope=Device, Discharging) stays desktop & off-battery.
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	sys := filepath.Join(root, "sys")
	writeFakeFile(t, filepath.Join(proc, "cpuinfo"), "processor : 0\nmodel name : AMD Ryzen 5 5600\ncpu cores : 6\n")
	writeFakeFile(t, filepath.Join(proc, "meminfo"), "MemTotal: 16384000 kB\nMemAvailable: 10000000 kB\n")
	writeFakeFile(t, filepath.Join(sys, "class", "power_supply", "hidpp_battery_0", "type"), "Battery\n")
	writeFakeFile(t, filepath.Join(sys, "class", "power_supply", "hidpp_battery_0", "scope"), "Device\n")
	writeFakeFile(t, filepath.Join(sys, "class", "power_supply", "hidpp_battery_0", "status"), "Discharging\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0-DP-1", "status"), "connected\n")
	writeFakeFile(t, filepath.Join(sys, "class", "drm", "card0-DP-1", "modes"), "2560x1440@144\n1920x1080p60\n")

	// Also test nvidia-smi fallback when DRM has no 0x10de entry (nvidia_drm.modeset=0).
	p := detectHardwareWith(context.Background(), hardwareProbeEnv{
		procRoot: proc,
		sysRoot:  sys,
		devRoot:  filepath.Join(root, "dev"),
		getenv:   func(string) string { return "" },
		lookPath: func(bin string) (string, error) {
			if bin == "nvidia-smi" {
				return "/usr/bin/nvidia-smi", nil
			}
			return "", os.ErrNotExist
		},
		runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "nvidia-smi" {
				return []byte("NVIDIA GeForce RTX 3060, 12288\n"), nil
			}
			return nil, os.ErrNotExist
		},
	})
	if p.FormFactor != "desktop" || p.OnBattery {
		t.Fatalf("wireless device battery misclassified desktop: form=%s onBattery=%v", p.FormFactor, p.OnBattery)
	}
	if len(p.Displays) != 1 || p.Displays[0].Width != 2560 || p.Displays[0].Height != 1440 {
		t.Fatalf("expected 2560x1440 parsed from 2560x1440@144, got %+v", p.Displays)
	}
	if p.PrimaryGPU == nil || p.PrimaryGPU.Vendor != "nvidia" || p.PrimaryGPU.VRAMMB != 12288 {
		t.Fatalf("expected nvidia-smi fallback GPU, got %+v", p.PrimaryGPU)
	}

	// 2. 10-bit SDR Hyprland monitor must NOT report HDRCapable=true.
	sdr := parseHyprctlMonitors([]byte(`[{"name":"DP-1","width":2560,"height":1440,"refreshRate":144,"scale":1,"disabled":false,"colorManagementPreset":"srgb","bitdepth":10}]`))
	if len(sdr) != 1 || sdr[0].HDRCapable {
		t.Fatalf("expected 10-bit sRGB monitor to have HDRCapable=false, got %+v", sdr)
	}

	// 3. AMD RX Vega 8 APU is integrated, and hex PCI ID (0x6800) doesn't trigger high-end tier.
	if !isLikelyIntegratedGPU(GPUInfo{Name: "AMD Radeon RX Vega 8", Vendor: "amd", VRAMMB: 2048}) {
		t.Fatal("expected AMD Radeon RX Vega 8 to classify as integrated")
	}
	tier := classifyHardwareTier(HardwareProfile{
		FormFactor: "desktop",
		PrimaryGPU: &GPUInfo{Name: "AMD GPU (0x6800)", Vendor: "amd", VRAMMB: 4096},
	})
	if tier != "entry" {
		t.Fatalf("expected entry tier for 4GB GPU with hex id (0x6800), got %s", tier)
	}
}

func TestInspectMountAndStartupLimits(t *testing.T) {
	dir := t.TempDir()
	mountsFile := filepath.Join(dir, "mounts")
	writeFakeFile(t, mountsFile, strings.Join([]string{
		"/dev/nvme0n1p2 / ext4 rw,relatime 0 0",
		"/dev/sda1 /mnt/win\\040games ntfs3 rw,uid=1000,gid=1000 0 0",
		"/dev/sdb1 /mnt/usb exfat rw,noexec,nosuid 0 0",
	}, "\n")+"\n")

	mLinux := inspectMountFrom(mountsFile, "/home/user/Games/foo")
	if mLinux.FSType != "ext4" || mLinux.IsNonPOSIX || mLinux.NoExec {
		t.Fatalf("expected native ext4 mount, got %+v", mLinux)
	}
	mNTFS := inspectMountFrom(mountsFile, "/mnt/win games/Cyberpunk")
	if mNTFS.FSType != "ntfs3" || !mNTFS.IsNonPOSIX || mNTFS.NoExec {
		t.Fatalf("expected ntfs3 non-POSIX mount, got %+v", mNTFS)
	}
	mUSB := inspectMountFrom(mountsFile, "/mnt/usb/IndieGame")
	if mUSB.FSType != "exfat" || !mUSB.IsNonPOSIX || !mUSB.NoExec {
		t.Fatalf("expected exfat noexec non-POSIX mount, got %+v", mUSB)
	}

	proc := filepath.Join(dir, "proc")
	sys := filepath.Join(dir, "sys")
	writeFakeFile(t, filepath.Join(proc, "sys", "vm", "max_map_count"), "65530\n")
	hw := detectHardwareWith(context.Background(), hardwareProbeEnv{
		procRoot: proc,
		sysRoot:  sys,
		devRoot:  filepath.Join(dir, "dev"),
		getenv:   func(string) string { return "" },
		lookPath: func(bin string) (string, error) {
			if bin == "locale" {
				return "/usr/bin/locale", nil
			}
			return "", os.ErrNotExist
		},
		runCmd: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			if name == "locale" {
				return []byte("C\nPOSIX\nen_US.utf8\nja_JP.utf8\n"), nil
			}
			return nil, os.ErrNotExist
		},
	})
	if hw.MaxMapCount != 65530 || !hw.HasJapaneseLocale {
		t.Fatalf("unexpected startup limits: max_map_count=%d ja_JP=%v", hw.MaxMapCount, hw.HasJapaneseLocale)
	}
	formatted := FormatHardwareProfile(hw)
	if !strings.Contains(formatted, "max_map_count=65530(LOW)") || !strings.Contains(formatted, "ja_JP.UTF-8=yes") {
		t.Fatalf("unexpected formatted startup limits:\n%s", formatted)
	}
}

func TestMergeKnownGPUsDualAMDPreservesRoleAndVRAM(t *testing.T) {
	gpus := []GPUInfo{
		{Card: "card0", Name: "AMD GPU (0x744c)", Vendor: "amd", VRAMMB: 24576},
		{Card: "card1", Name: "AMD GPU (0x164e)", Vendor: "amd", VRAMMB: 512},
	}
	// Deliberately list the iGPU first in known GPUs.
	known := []GPUInfo{
		{Name: "AMD Radeon Graphics (Raphael)", Vendor: "amd", VRAMMB: 1024},
		{Name: "AMD Radeon RX 7900 XTX", Vendor: "amd", VRAMMB: 24576},
	}
	mergeKnownGPUs(&gpus, known)
	if !strings.Contains(gpus[0].Name, "7900 XTX") || gpus[0].VRAMMB != 24576 {
		t.Fatalf("card0 mis-matched: %+v", gpus[0])
	}
	if !strings.Contains(gpus[1].Name, "Raphael") || gpus[1].VRAMMB != 512 {
		t.Fatalf("card1 mis-matched or VRAM overwritten: %+v", gpus[1])
	}
}
