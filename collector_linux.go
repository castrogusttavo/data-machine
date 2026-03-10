//go:build linux

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// ---------------------------------------------------------------------------
// CollectHardwareInventory — coleta de hardware em Linux via /proc, /sys e comandos do sistema
// ---------------------------------------------------------------------------

func CollectHardwareInventory() []HardwareComponent {
	var inventory []HardwareComponent
	inventory = append(inventory, collectCPU()...)
	inventory = append(inventory, collectMemory()...)
	inventory = append(inventory, collectDisks()...)
	inventory = append(inventory, collectGPU()...)
	inventory = append(inventory, collectMotherboard()...)
	inventory = append(inventory, collectNetworkAdapters()...)
	return inventory
}

// ---------------------------------------------------------------------------
// CPU — /proc/cpuinfo
// ---------------------------------------------------------------------------

func collectCPU() []HardwareComponent {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err != nil {
		return nil
	}

	// Agrupa por "physical id" para evitar duplicatas em CPUs multi-core
	type cpuInfo struct {
		model, vendor, cores, threads, mhz string
	}
	seen := make(map[string]*cpuInfo)
	current := make(map[string]string)

	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			id := current["physical id"]
			if id == "" {
				id = "0"
			}
			if _, exists := seen[id]; !exists && current["model name"] != "" {
				seen[id] = &cpuInfo{
					model:   current["model name"],
					vendor:  current["vendor_id"],
					cores:   current["cpu cores"],
					threads: current["siblings"],
					mhz:     current["cpu MHz"],
				}
			}
			current = make(map[string]string)
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) == 2 {
			current[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}

	var result []HardwareComponent
	for _, cpu := range seen {
		manufacturer := cpu.vendor
		switch {
		case strings.Contains(cpu.vendor, "Intel"):
			manufacturer = "Intel"
		case strings.Contains(cpu.vendor, "AMD"):
			manufacturer = "AMD"
		}
		cores := cpu.cores
		if cores == "" {
			cores = "1"
		}
		threads := cpu.threads
		if threads == "" {
			threads = cores
		}

		result = append(result, HardwareComponent{
			ComponentType: "cpu",
			Manufacturer:  manufacturer,
			Model:         cpu.model,
			SerialNumber:  "N/A",
			Capacity:      fmt.Sprintf("%s cores / %s threads", cores, threads),
			AdditionalInfo: map[string]interface{}{
				"cores":           cores,
				"threads":         threads,
				"max_clock_speed": cpu.mhz,
			},
		})
	}
	return result
}

// ---------------------------------------------------------------------------
// Memória — /proc/meminfo + dmidecode (se disponível)
// ---------------------------------------------------------------------------

func collectMemory() []HardwareComponent {
	// Tenta dmidecode primeiro (precisa de root, mas dá detalhes por pente)
	if dimms := collectMemoryDMI(); len(dimms) > 0 {
		return dimms
	}

	// Fallback: total de memória via /proc/meminfo
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil
	}

	var totalKB uint64
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d kB", &totalKB)
			break
		}
	}

	totalGB := float64(totalKB) / (1024 * 1024)
	return []HardwareComponent{{
		ComponentType: "memory",
		Manufacturer:  "Unknown",
		Model:         "Unknown",
		SerialNumber:  "N/A",
		Capacity:      fmt.Sprintf("%.2f GB", totalGB),
		AdditionalInfo: map[string]interface{}{
			"total_kb": totalKB,
		},
	}}
}

func collectMemoryDMI() []HardwareComponent {
	out, err := exec.Command("dmidecode", "-t", "memory").Output()
	if err != nil {
		return nil
	}

	var result []HardwareComponent
	var current map[string]string

	for _, line := range strings.Split(string(out), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Memory Device") {
			if current != nil {
				if c := memoryFromDMI(current); c != nil {
					result = append(result, *c)
				}
			}
			current = make(map[string]string)
			continue
		}
		if current != nil {
			parts := strings.SplitN(trimmed, ":", 2)
			if len(parts) == 2 {
				current[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
			}
		}
	}
	if current != nil {
		if c := memoryFromDMI(current); c != nil {
			result = append(result, *c)
		}
	}

	return result
}

func memoryFromDMI(fields map[string]string) *HardwareComponent {
	size := fields["Size"]
	if size == "" || size == "No Module Installed" || size == "Not Installed" {
		return nil
	}

	clean := func(v string) string {
		v = strings.TrimSpace(v)
		if v == "" || v == "Unknown" || v == "Not Specified" {
			return ""
		}
		return v
	}

	manufacturer := clean(fields["Manufacturer"])
	if manufacturer == "" {
		manufacturer = "Unknown"
	}
	model := clean(fields["Part Number"])
	if model == "" {
		model = "Unknown"
	}
	serial := clean(fields["Serial Number"])
	if serial == "" {
		serial = "N/A"
	}

	return &HardwareComponent{
		ComponentType: "memory",
		Manufacturer:  manufacturer,
		Model:         model,
		SerialNumber:  serial,
		Capacity:      size,
		AdditionalInfo: map[string]interface{}{
			"speed_mhz":   fields["Speed"],
			"memory_type": fields["Type"],
			"form_factor": fields["Form Factor"],
			"bank_label":  fields["Bank Locator"],
		},
	}
}

// ---------------------------------------------------------------------------
// Discos — /sys/block/*
// ---------------------------------------------------------------------------

func collectDisks() []HardwareComponent {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}

	var result []HardwareComponent
	for _, entry := range entries {
		name := entry.Name()
		// Ignora loop, ram, dm- (device-mapper), sr (CD-ROM)
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "dm-") || strings.HasPrefix(name, "sr") ||
			strings.HasPrefix(name, "zram") {
			continue
		}

		base := filepath.Join("/sys/block", name)

		// Verifica se é um dispositivo real (tem diretório device/)
		if _, err := os.Stat(filepath.Join(base, "device")); os.IsNotExist(err) {
			continue
		}

		model := readSysFile(filepath.Join(base, "device", "model"))
		vendor := readSysFile(filepath.Join(base, "device", "vendor"))

		// Tamanho em setores de 512 bytes
		var sizeBytes uint64
		if sizeStr := readSysFile(filepath.Join(base, "size")); sizeStr != "" {
			fmt.Sscanf(sizeStr, "%d", &sizeBytes)
			sizeBytes *= 512
		}
		sizeGB := float64(sizeBytes) / (1024 * 1024 * 1024)
		if sizeGB < 1 {
			continue // ignora dispositivos muito pequenos
		}

		// Tipo de mídia: rotational=0 → SSD, rotational=1 → HDD
		mediaType := "Unknown"
		if rot := readSysFile(filepath.Join(base, "queue", "rotational")); rot != "" {
			if rot == "0" {
				mediaType = "SSD"
			} else {
				mediaType = "HDD"
			}
		}

		manufacturer := strings.TrimSpace(vendor)
		if manufacturer == "" || manufacturer == "ATA" {
			manufacturer = "Unknown"
		}

		serial := readSysFile(filepath.Join(base, "device", "serial"))
		if serial == "" {
			serial = "N/A"
		}

		result = append(result, HardwareComponent{
			ComponentType: "disk",
			Manufacturer:  manufacturer,
			Model:         strings.TrimSpace(model),
			SerialNumber:  serial,
			Capacity:      fmt.Sprintf("%.2f GB", sizeGB),
			AdditionalInfo: map[string]interface{}{
				"device":     "/dev/" + name,
				"media_type": mediaType,
				"size_bytes": sizeBytes,
			},
		})
	}
	return result
}

// ---------------------------------------------------------------------------
// GPU — lspci
// ---------------------------------------------------------------------------

var lspciVGARegex = regexp.MustCompile(`(?i)(VGA|3D|Display)\s+controller:\s*(.+)`)

func collectGPU() []HardwareComponent {
	out, err := exec.Command("lspci").Output()
	if err != nil {
		return nil
	}

	var result []HardwareComponent
	for _, line := range strings.Split(string(out), "\n") {
		m := lspciVGARegex.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		desc := strings.TrimSpace(m[2])

		manufacturer := "Unknown"
		switch {
		case strings.Contains(desc, "NVIDIA"):
			manufacturer = "NVIDIA"
		case strings.Contains(desc, "AMD") || strings.Contains(desc, "ATI") || strings.Contains(desc, "Advanced Micro"):
			manufacturer = "AMD"
		case strings.Contains(desc, "Intel"):
			manufacturer = "Intel"
		}

		// Tenta obter VRAM via /sys/class/drm
		vram := detectGPUVRAM()

		result = append(result, HardwareComponent{
			ComponentType: "gpu",
			Manufacturer:  manufacturer,
			Model:         desc,
			SerialNumber:  "N/A",
			Capacity:      vram,
			AdditionalInfo: map[string]interface{}{
				"pci_description": desc,
			},
		})
	}
	return result
}

func detectGPUVRAM() string {
	// /sys/class/drm/card0/device/mem_info_vram_total (AMD)
	entries, err := filepath.Glob("/sys/class/drm/card*/device/mem_info_vram_total")
	if err == nil {
		for _, path := range entries {
			if v := readSysFile(path); v != "" {
				var bytes uint64
				fmt.Sscanf(v, "%d", &bytes)
				if bytes > 0 {
					return fmt.Sprintf("%d MB", bytes/(1024*1024))
				}
			}
		}
	}
	// NVIDIA via nvidia-smi
	if out, err := exec.Command("nvidia-smi", "--query-gpu=memory.total", "--format=csv,noheader,nounits").Output(); err == nil {
		v := strings.TrimSpace(string(out))
		if v != "" {
			return v + " MB"
		}
	}
	return "Unknown"
}

// ---------------------------------------------------------------------------
// Placa-mãe — /sys/class/dmi/id/
// ---------------------------------------------------------------------------

func collectMotherboard() []HardwareComponent {
	vendor := readSysFile("/sys/class/dmi/id/board_vendor")
	product := readSysFile("/sys/class/dmi/id/board_name")
	serial := readSysFile("/sys/class/dmi/id/board_serial")

	if vendor == "" && product == "" {
		return nil
	}
	if vendor == "" {
		vendor = "Unknown"
	}
	if serial == "" {
		serial = "N/A"
	}

	biosVersion := readSysFile("/sys/class/dmi/id/bios_version")
	biosDate := readSysFile("/sys/class/dmi/id/bios_date")

	return []HardwareComponent{{
		ComponentType: "motherboard",
		Manufacturer:  vendor,
		Model:         product,
		SerialNumber:  serial,
		Capacity:      "N/A",
		AdditionalInfo: map[string]interface{}{
			"bios_version": biosVersion,
			"bios_date":    biosDate,
		},
	}}
}

// ---------------------------------------------------------------------------
// Adaptadores de rede — /sys/class/net/*
// ---------------------------------------------------------------------------

func collectNetworkAdapters() []HardwareComponent {
	entries, err := os.ReadDir("/sys/class/net")
	if err != nil {
		return nil
	}

	var result []HardwareComponent
	for _, entry := range entries {
		name := entry.Name()
		// Ignora loopback, virtual, docker, veth
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "br-") ||
			strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "virbr") {
			continue
		}

		base := filepath.Join("/sys/class/net", name)

		mac := readSysFile(filepath.Join(base, "address"))
		if mac == "" || mac == "00:00:00:00:00:00" {
			continue
		}
		mac = strings.ToUpper(mac)

		// Verifica se é um dispositivo físico (tem diretório device/)
		if _, err := os.Stat(filepath.Join(base, "device")); os.IsNotExist(err) {
			continue
		}

		speed := readSysFile(filepath.Join(base, "speed"))
		capacity := "Unknown"
		if speed != "" && speed != "-1" {
			capacity = speed + " Mbps"
		}

		// Tipo de adaptador
		adapterType := "Unknown"
		if _, err := os.Stat(filepath.Join(base, "wireless")); err == nil {
			adapterType = "Wireless"
		} else {
			adapterType = "Ethernet"
		}

		result = append(result, HardwareComponent{
			ComponentType: "network",
			Manufacturer:  "Unknown",
			Model:         name,
			SerialNumber:  mac,
			Capacity:      capacity,
			AdditionalInfo: map[string]interface{}{
				"mac_address":       mac,
				"adapter_type":      adapterType,
				"net_connection_id": name,
			},
		})
	}
	return result
}

// ---------------------------------------------------------------------------
// Utilitário — leitura de arquivos /sys
// ---------------------------------------------------------------------------

func readSysFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
