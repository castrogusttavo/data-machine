//go:build windows

package main

import (
	"regexp"
	"sort"
	"time"

	"golang.org/x/sys/windows/registry"
)

// CollectSoftwareInventory enumera softwares instalados via registro do Windows
func CollectSoftwareInventory() []SoftwareInfo {
	var inventory []SoftwareInfo

	paths := []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `Software\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `Software\Wow6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
	}

	for _, sp := range paths {
		key, err := registry.OpenKey(sp.root, sp.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}

		subkeys, err := key.ReadSubKeyNames(-1)
		key.Close()
		if err != nil {
			continue
		}

		for _, subkey := range subkeys {
			sw := readSoftwareFromRegistry(sp.root, sp.path+`\`+subkey)
			if sw == nil || sw.Name == "" {
				continue
			}
			// Pula KBs (são updates, não software)
			if matched, _ := regexp.MatchString(`^KB\d+`, sw.Name); matched {
				continue
			}
			inventory = append(inventory, *sw)
		}
	}

	return deduplicateSoftware(inventory)
}

func readSoftwareFromRegistry(root registry.Key, path string) *SoftwareInfo {
	key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer key.Close()

	sw := &SoftwareInfo{}

	if name, _, err := key.GetStringValue("DisplayName"); err == nil {
		sw.Name = name
	}
	if version, _, err := key.GetStringValue("DisplayVersion"); err == nil {
		sw.Version = version
	}
	if publisher, _, err := key.GetStringValue("Publisher"); err == nil {
		sw.Publisher = publisher
	}
	if installDate, _, err := key.GetStringValue("InstallDate"); err == nil {
		sw.InstallDate = normalizeDateStr(installDate)
	}
	if installPath, _, err := key.GetStringValue("InstallLocation"); err == nil {
		sw.InstallPath = installPath
	}
	if size, _, err := key.GetIntegerValue("EstimatedSize"); err == nil {
		sw.SizeMB = float64(int(float64(size)/1024.0*100)) / 100.0
	}

	return sw
}

func normalizeDateStr(dateStr string) string {
	if matched, _ := regexp.MatchString(`^\d{8}$`, dateStr); matched {
		if t, err := time.Parse("20060102", dateStr); err == nil {
			return t.Format("2006-01-02")
		}
	}
	if matched, _ := regexp.MatchString(`^\d{4}-\d{2}-\d{2}$`, dateStr); matched {
		return dateStr
	}
	return ""
}

func deduplicateSoftware(software []SoftwareInfo) []SoftwareInfo {
	sort.Slice(software, func(i, j int) bool {
		if software[i].Name != software[j].Name {
			return software[i].Name < software[j].Name
		}
		return software[i].Version < software[j].Version
	})

	seen := make(map[string]bool)
	var unique []SoftwareInfo
	for _, s := range software {
		key := s.Name + "|" + s.Version
		if !seen[key] {
			seen[key] = true
			unique = append(unique, s)
		}
	}
	return unique
}
