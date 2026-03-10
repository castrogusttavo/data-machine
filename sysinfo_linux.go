//go:build linux

package main

import (
	"os"
	"runtime"
	"strings"
)

func getOSInfo() (*OSInfo, error) {
	info := &OSInfo{
		Name: "Linux",
	}

	// Arquitetura via runtime.GOARCH mapeado para nomes comuns
	switch runtime.GOARCH {
	case "amd64":
		info.Arch = "x86_64"
	case "386":
		info.Arch = "i686"
	case "arm64":
		info.Arch = "aarch64"
	case "arm":
		info.Arch = "armv7l"
	default:
		info.Arch = runtime.GOARCH
	}

	// /etc/os-release — padrão em distribuições modernas
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		fields := parseOSRelease(string(data))
		if v, ok := fields["PRETTY_NAME"]; ok {
			info.Name = v
		}
		if v, ok := fields["VERSION_ID"]; ok {
			info.Version = v
		}
	}

	// Versão do kernel via /proc/version
	if data, err := os.ReadFile("/proc/version"); err == nil {
		parts := strings.Fields(string(data))
		if len(parts) >= 3 {
			info.Build = parts[2]
		}
	}

	return info, nil
}

// parseOSRelease faz parse do formato KEY=VALUE (ou KEY="VALUE") do /etc/os-release
func parseOSRelease(content string) map[string]string {
	result := make(map[string]string)
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		result[parts[0]] = strings.Trim(parts[1], "\"'")
	}
	return result
}
