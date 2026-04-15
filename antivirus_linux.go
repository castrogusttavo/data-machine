//go:build linux

package main

import (
	"os/exec"
	"strings"
)

// CollectAntivirus verifica se há antivírus instalados e ativos no Linux
func CollectAntivirus() []AntivirusInfo {
	var results []AntivirusInfo

	avChecks := []struct {
		name     string
		services []string
		binaries []string
	}{
		{"ClamAV", []string{"clamav-daemon", "clamd"}, []string{"clamscan", "clamdscan"}},
		{"Sophos", []string{"sophos-av", "savd"}, []string{"savscan"}},
		{"ESET NOD32", []string{"esets"}, []string{"esets_daemon"}},
		{"Comodo", []string{"cmdavd"}, []string{"cmdavd"}},
		{"Kaspersky", []string{"kesl"}, []string{"kesl"}},
		{"Bitdefender", []string{"bdsec"}, []string{"bdagent"}},
		{"Trend Micro", []string{"ds_agent"}, []string{"ds_agent"}},
	}

	for _, av := range avChecks {
		found := false
		isActive := false

		// Verifica serviços via systemctl
		for _, svc := range av.services {
			out, err := exec.Command("systemctl", "is-active", svc).Output()
			if err == nil {
				found = true
				if strings.TrimSpace(string(out)) == "active" {
					isActive = true
				}
				break
			}
		}

		// Verifica se o binário está instalado
		if !found {
			for _, bin := range av.binaries {
				if _, err := exec.LookPath(bin); err == nil {
					found = true
					break
				}
			}
		}

		if found {
			status := "inactive"
			if isActive {
				status = "active"
			}
			results = append(results, AntivirusInfo{
				ProductName: av.name,
				IsEnabled:   isActive,
				IsUpToDate:  isActive,
				Status:      status,
			})
		}
	}

	if len(results) == 0 {
		results = append(results, AntivirusInfo{
			ProductName: "Nenhum",
			IsEnabled:   false,
			IsUpToDate:  false,
			Status:      "not_found",
		})
	}

	return results
}
