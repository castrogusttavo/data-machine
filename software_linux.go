//go:build linux

package main

import (
	"os/exec"
	"sort"
	"strings"
)

// CollectSoftwareInventory enumera softwares instalados via gerenciador de pacotes
func CollectSoftwareInventory() []SoftwareInfo {
	// Debian/Ubuntu
	if sw := collectDpkgSoftware(); len(sw) > 0 {
		return sw
	}
	// RHEL/CentOS/Fedora
	if sw := collectRpmSoftware(); len(sw) > 0 {
		return sw
	}
	// Arch
	if sw := collectPacmanSoftware(); len(sw) > 0 {
		return sw
	}
	return nil
}

func collectDpkgSoftware() []SoftwareInfo {
	out, err := exec.Command("dpkg-query", "-W", `-f=${Package}|${Version}|${Status}\n`).Output()
	if err != nil {
		return nil
	}

	var result []SoftwareInfo
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, "|", 3)
		if len(parts) < 3 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		version := strings.TrimSpace(parts[1])
		status := strings.TrimSpace(parts[2])

		if !strings.Contains(status, "installed") || name == "" {
			continue
		}

		result = append(result, SoftwareInfo{
			Name:    name,
			Version: version,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result
}

func collectRpmSoftware() []SoftwareInfo {
	out, err := exec.Command("rpm", "-qa", "--queryformat",
		`%{NAME}|%{VERSION}-%{RELEASE}|%{VENDOR}|%{INSTALLTIME:date}\n`).Output()
	if err != nil {
		return nil
	}

	var result []SoftwareInfo
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, "|", 4)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}

		sw := SoftwareInfo{
			Name:    name,
			Version: strings.TrimSpace(parts[1]),
		}
		if len(parts) >= 3 {
			vendor := strings.TrimSpace(parts[2])
			if vendor != "(none)" {
				sw.Publisher = vendor
			}
		}
		if len(parts) >= 4 {
			sw.InstallDate = strings.TrimSpace(parts[3])
		}
		result = append(result, sw)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result
}

func collectPacmanSoftware() []SoftwareInfo {
	out, err := exec.Command("pacman", "-Q").Output()
	if err != nil {
		return nil
	}

	var result []SoftwareInfo
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		result = append(result, SoftwareInfo{
			Name:    parts[0],
			Version: parts[1],
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result
}
