//go:build windows

package main

import (
	"fmt"
	"strings"

	"github.com/StackExchange/wmi"
)

// ---------------------------------------------------------------------------
// Estruturas WMI (espelham as classes WMI do Windows)
// ---------------------------------------------------------------------------

type Win32_Processor struct {
	Manufacturer              string
	Name                      string
	ProcessorId               string
	NumberOfCores             uint32
	NumberOfLogicalProcessors uint32
	Architecture              uint16
	MaxClockSpeed             uint32
}

type Win32_PhysicalMemory struct {
	Manufacturer string
	PartNumber   string
	SerialNumber string
	Capacity     uint64
	Speed        uint32
	MemoryType   uint16
	FormFactor   uint16
	BankLabel    string
}

type Win32_DiskDrive struct {
	Manufacturer   string
	Model          string
	SerialNumber   string
	Size           uint64
	InterfaceType  string
	MediaType      string
	Partitions     uint32
	BytesPerSector uint32
}

type Win32_VideoController struct {
	Name           string
	DriverVersion  string
	DriverDate     string
	AdapterRAM     uint32
	VideoProcessor string
	PNPDeviceID    string
}

type Win32_BaseBoard struct {
	Manufacturer string
	Product      string
	SerialNumber string
}

type Win32_BIOS struct {
	SMBIOSBIOSVersion string
	ReleaseDate       string
}

type Win32_NetworkAdapter struct {
	Name            string
	Manufacturer    string
	MACAddress      string
	PhysicalAdapter bool
	AdapterType     string
	NetConnectionID string
	PNPDeviceID     string
	Speed           uint64
}

// ---------------------------------------------------------------------------
// CollectHardwareInventory — ponto de entrada do coletor de hardware
// ---------------------------------------------------------------------------

// CollectHardwareInventory realiza todas as queries WMI e retorna os componentes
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

func collectCPU() []HardwareComponent {
	var cpus []Win32_Processor
	if err := wmi.Query("SELECT * FROM Win32_Processor", &cpus); err != nil {
		return nil
	}
	var result []HardwareComponent
	for _, cpu := range cpus {
		serial := cpu.ProcessorId
		if serial == "" {
			serial = "N/A"
		}
		result = append(result, HardwareComponent{
			ComponentType: "cpu",
			Manufacturer:  cpu.Manufacturer,
			Model:         cpu.Name,
			SerialNumber:  serial,
			Capacity:      fmt.Sprintf("%d cores / %d threads", cpu.NumberOfCores, cpu.NumberOfLogicalProcessors),
			AdditionalInfo: map[string]interface{}{
				"cores":           cpu.NumberOfCores,
				"threads":         cpu.NumberOfLogicalProcessors,
				"architecture":    cpu.Architecture,
				"max_clock_speed": cpu.MaxClockSpeed,
			},
		})
	}
	return result
}

func collectMemory() []HardwareComponent {
	var mems []Win32_PhysicalMemory
	if err := wmi.Query("SELECT * FROM Win32_PhysicalMemory", &mems); err != nil {
		return nil
	}
	var result []HardwareComponent
	for _, mem := range mems {
		capacityGB := float64(mem.Capacity) / (1024 * 1024 * 1024)
		manufacturer := mem.Manufacturer
		if manufacturer == "" {
			manufacturer = "Unknown"
		}
		model := strings.TrimSpace(mem.PartNumber)
		if model == "" {
			model = "Unknown"
		}
		serial := strings.TrimSpace(mem.SerialNumber)
		if serial == "" {
			serial = "N/A"
		}
		result = append(result, HardwareComponent{
			ComponentType: "memory",
			Manufacturer:  manufacturer,
			Model:         model,
			SerialNumber:  serial,
			Capacity:      fmt.Sprintf("%.2f GB", capacityGB),
			AdditionalInfo: map[string]interface{}{
				"speed_mhz":   mem.Speed,
				"memory_type": mem.MemoryType,
				"form_factor": mem.FormFactor,
				"bank_label":  mem.BankLabel,
			},
		})
	}
	return result
}

func collectDisks() []HardwareComponent {
	var disks []Win32_DiskDrive
	if err := wmi.Query("SELECT * FROM Win32_DiskDrive", &disks); err != nil {
		return nil
	}
	var result []HardwareComponent
	for _, disk := range disks {
		sizeGB := float64(disk.Size) / (1024 * 1024 * 1024)
		manufacturer := disk.Manufacturer
		if manufacturer == "" {
			manufacturer = "Unknown"
		}
		serial := strings.TrimSpace(disk.SerialNumber)
		if serial == "" {
			serial = "N/A"
		}
		result = append(result, HardwareComponent{
			ComponentType: "disk",
			Manufacturer:  manufacturer,
			Model:         disk.Model,
			SerialNumber:  serial,
			Capacity:      fmt.Sprintf("%.2f GB", sizeGB),
			AdditionalInfo: map[string]interface{}{
				"interface_type":   disk.InterfaceType,
				"media_type":       disk.MediaType,
				"partitions":       disk.Partitions,
				"bytes_per_sector": disk.BytesPerSector,
			},
		})
	}
	return result
}

func collectGPU() []HardwareComponent {
	var gpus []Win32_VideoController
	if err := wmi.Query("SELECT * FROM Win32_VideoController", &gpus); err != nil {
		return nil
	}
	var result []HardwareComponent
	for _, gpu := range gpus {
		lower := strings.ToLower(gpu.Name)
		if strings.Contains(lower, "basic") || strings.Contains(lower, "vga") {
			continue
		}
		memMB := gpu.AdapterRAM / (1024 * 1024)
		manufacturer := "Unknown"
		switch {
		case strings.Contains(gpu.Name, "NVIDIA"):
			manufacturer = "NVIDIA"
		case strings.Contains(gpu.Name, "AMD") || strings.Contains(gpu.Name, "ATI"):
			manufacturer = "AMD"
		case strings.Contains(gpu.Name, "Intel"):
			manufacturer = "Intel"
		}
		serial := gpu.PNPDeviceID
		if serial == "" {
			serial = "N/A"
		}
		capacity := "Unknown"
		if memMB > 0 {
			capacity = fmt.Sprintf("%d MB", memMB)
		}
		result = append(result, HardwareComponent{
			ComponentType: "gpu",
			Manufacturer:  manufacturer,
			Model:         gpu.Name,
			SerialNumber:  serial,
			Capacity:      capacity,
			AdditionalInfo: map[string]interface{}{
				"driver_version":  gpu.DriverVersion,
				"driver_date":     gpu.DriverDate,
				"video_memory_mb": memMB,
				"video_processor": gpu.VideoProcessor,
			},
		})
	}
	return result
}

func collectMotherboard() []HardwareComponent {
	var mbs []Win32_BaseBoard
	if err := wmi.Query("SELECT * FROM Win32_BaseBoard", &mbs); err != nil || len(mbs) == 0 {
		return nil
	}
	mb := mbs[0]
	additional := map[string]interface{}{"bios_version": nil, "bios_date": nil}

	var bios []Win32_BIOS
	if err := wmi.Query("SELECT * FROM Win32_BIOS", &bios); err == nil && len(bios) > 0 {
		additional["bios_version"] = bios[0].SMBIOSBIOSVersion
		additional["bios_date"] = bios[0].ReleaseDate
	}

	serial := mb.SerialNumber
	if serial == "" {
		serial = "N/A"
	}
	return []HardwareComponent{{
		ComponentType:  "motherboard",
		Manufacturer:   mb.Manufacturer,
		Model:          mb.Product,
		SerialNumber:   serial,
		Capacity:       "N/A",
		AdditionalInfo: additional,
	}}
}

func collectNetworkAdapters() []HardwareComponent {
	var adapters []Win32_NetworkAdapter
	if err := wmi.Query("SELECT * FROM Win32_NetworkAdapter WHERE PhysicalAdapter=TRUE", &adapters); err != nil {
		return nil
	}
	var result []HardwareComponent
	for _, adapter := range adapters {
		if adapter.MACAddress == "" {
			continue
		}
		manufacturer := adapter.Manufacturer
		if manufacturer == "" {
			manufacturer = "Unknown"
		}
		capacity := "Unknown"
		if adapter.Speed > 0 {
			capacity = fmt.Sprintf("%d Mbps", adapter.Speed/(1024*1024))
		}
		result = append(result, HardwareComponent{
			ComponentType: "network",
			Manufacturer:  manufacturer,
			Model:         adapter.Name,
			SerialNumber:  adapter.MACAddress,
			Capacity:      capacity,
			AdditionalInfo: map[string]interface{}{
				"mac_address":       adapter.MACAddress,
				"adapter_type":      adapter.AdapterType,
				"net_connection_id": adapter.NetConnectionID,
				"pnp_device_id":     adapter.PNPDeviceID,
			},
		})
	}
	return result
}
