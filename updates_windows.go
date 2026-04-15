//go:build windows

package main

import (
	"time"

	"github.com/StackExchange/wmi"
)

// WMI struct para Win32_QuickFixEngineering
type Win32_QuickFixEngineering struct {
	HotFixID    string
	Description string
	InstalledOn string
}

// CollectOSUpdates consulta hotfixes instalados via WMI
func CollectOSUpdates() []OSUpdate {
	var qfe []Win32_QuickFixEngineering
	if err := wmi.Query("SELECT HotFixID, Description, InstalledOn FROM Win32_QuickFixEngineering", &qfe); err != nil {
		return nil
	}

	var result []OSUpdate
	for _, item := range qfe {
		result = append(result, OSUpdate{
			UpdateID:    item.HotFixID,
			Description: item.Description,
			InstallDate: parseUpdateDate(item.InstalledOn),
			Status:      "installed",
		})
	}

	if result == nil {
		result = []OSUpdate{}
	}
	return result
}

func parseUpdateDate(raw string) string {
	if raw == "" {
		return ""
	}
	// Formato YYYYMMDD
	if t, err := time.Parse("20060102", raw); err == nil {
		return t.Format("2006-01-02")
	}
	// Formato M/D/YYYY (comum no WMI)
	if t, err := time.Parse("1/2/2006", raw); err == nil {
		return t.Format("2006-01-02")
	}
	return raw
}
