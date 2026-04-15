//go:build linux

package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// CollectOSUpdates coleta atualizações instaladas e disponíveis no Linux
func CollectOSUpdates() []OSUpdate {
	var updates []OSUpdate

	// Debian/Ubuntu
	if installed := collectDpkgLogUpdates(); len(installed) > 0 {
		updates = append(updates, installed...)
	}
	if available := collectAptAvailable(); len(available) > 0 {
		updates = append(updates, available...)
	}
	if len(updates) > 0 {
		return updates
	}

	// RHEL/CentOS/Fedora
	if installed := collectDnfHistory(); len(installed) > 0 {
		updates = append(updates, installed...)
	}
	if available := collectDnfAvailable(); len(available) > 0 {
		updates = append(updates, available...)
	}

	return updates
}

// collectDpkgLogUpdates lê upgrades recentes de /var/log/dpkg.log
func collectDpkgLogUpdates() []OSUpdate {
	file, err := os.Open("/var/log/dpkg.log")
	if err != nil {
		return nil
	}
	defer file.Close()

	var updates []OSUpdate
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		// Formato: 2024-01-15 10:30:00 upgrade package:arch old-ver new-ver
		if !strings.Contains(line, " upgrade ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		date := fields[0]
		pkg := strings.SplitN(fields[3], ":", 2)[0]
		newVersion := fields[5]

		updates = append(updates, OSUpdate{
			UpdateID:    pkg,
			Description: fmt.Sprintf("Atualizado para %s", newVersion),
			InstallDate: date,
			Status:      "installed",
		})
	}

	// Mantém últimas 100 entradas
	if len(updates) > 100 {
		updates = updates[len(updates)-100:]
	}
	return updates
}

// collectAptAvailable verifica atualizações pendentes via apt
func collectAptAvailable() []OSUpdate {
	out, err := exec.Command("apt", "list", "--upgradable").Output()
	if err != nil {
		return nil
	}

	var updates []OSUpdate
	for _, line := range strings.Split(string(out), "\n") {
		if !strings.Contains(line, "[upgradable") {
			continue
		}
		parts := strings.SplitN(line, "/", 2)
		if len(parts) < 2 {
			continue
		}
		name := parts[0]
		versionParts := strings.Fields(parts[1])
		version := ""
		if len(versionParts) >= 2 {
			version = versionParts[1]
		}

		updates = append(updates, OSUpdate{
			UpdateID:    name,
			Description: fmt.Sprintf("Disponível: %s", version),
			InstallDate: "",
			Status:      "available",
		})
	}
	return updates
}

// collectDnfHistory lê atualizações recentes dos logs do dnf/yum
func collectDnfHistory() []OSUpdate {
	logPaths := []string{"/var/log/dnf.rpm.log", "/var/log/yum.log"}

	for _, logPath := range logPaths {
		file, err := os.Open(logPath)
		if err != nil {
			continue
		}
		defer file.Close()

		var updates []OSUpdate
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.Contains(line, "Upgraded") && !strings.Contains(line, "Installed") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			date := fields[0]
			pkg := fields[len(fields)-1]

			updates = append(updates, OSUpdate{
				UpdateID:    pkg,
				Description: "Atualizado",
				InstallDate: date,
				Status:      "installed",
			})
		}

		if len(updates) > 100 {
			updates = updates[len(updates)-100:]
		}
		if len(updates) > 0 {
			return updates
		}
	}
	return nil
}

// collectDnfAvailable verifica atualizações pendentes via dnf ou yum
func collectDnfAvailable() []OSUpdate {
	// dnf check-update retorna exit code 100 quando há updates disponíveis
	out, _ := exec.Command("dnf", "check-update", "--quiet").Output()
	if len(out) == 0 {
		out, _ = exec.Command("yum", "check-update", "--quiet").Output()
		if len(out) == 0 {
			return nil
		}
	}

	var updates []OSUpdate
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		// Pula linhas de cabeçalho
		if strings.Contains(name, "=") || strings.HasPrefix(name, "Last") || strings.HasPrefix(name, "Obsoleting") {
			continue
		}
		version := fields[1]

		updates = append(updates, OSUpdate{
			UpdateID:    name,
			Description: fmt.Sprintf("Disponível: %s", version),
			InstallDate: "",
			Status:      "available",
		})
	}
	return updates
}
