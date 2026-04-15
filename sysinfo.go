package main

import (
	"net"
	"os"
	"os/user"
	"strings"
)

func CollectSystemInfo() (*SystemInfo, error) {
	info := &SystemInfo{}

	hostname, err := os.Hostname()
	if err != nil {
		hostname = "unknown"
	}
	info.Hostname = hostname
	info.Username = resolveUsername()

	ifaces := collectNetworkInterfaces()
	info.Interfaces = ifaces
	for _, iface := range ifaces {
		if iface.MACAddress != "" && len(iface.IPAddresses) > 0 {
			info.PrimaryMAC = iface.MACAddress
			info.PrimaryIP = iface.IPAddresses[0]
			break
		}
	}

	osInfo, err := getOSInfo()
	if err == nil && osInfo != nil {
		info.OSName = osInfo.Name
		info.OSVersion = osInfo.Version
		info.OSArch = osInfo.Arch
		info.OSBuild = osInfo.Build
	}

	return info, nil
}

func resolveUsername() string {
	u, err := user.Current()
	if err != nil {
		if v := os.Getenv("USERNAME"); v != "" {
			return v
		}
		return os.Getenv("USER")
	}
	name := u.Username
	if idx := strings.LastIndex(name, "\\"); idx >= 0 {
		name = name[idx+1:]
	}
	if idx := strings.Index(name, "@"); idx >= 0 {
		name = name[:idx]
	}
	return name
}

func collectNetworkInterfaces() []NetworkInterface {
	nifs, err := net.Interfaces()
	if err != nil {
		return nil
	}

	var result []NetworkInterface
	for _, nif := range nifs {
		if nif.Flags&net.FlagLoopback != 0 || nif.Flags&net.FlagUp == 0 {
			continue
		}
		mac := strings.ToUpper(nif.HardwareAddr.String())
		if mac == "" {
			continue
		}

		addrs, _ := nif.Addrs()
		var ips []string
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if ip4 := ipNet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
				ips = append(ips, ip4.String())
			}
		}
		if len(ips) == 0 {
			continue
		}

		result = append(result, NetworkInterface{
			Name:        nif.Name,
			MACAddress:  mac,
			IPAddresses: ips,
		})
	}
	return result
}

// isVirtualInterface retorna true para interfaces do WSL, Hyper-V, VMware, VirtualBox
func isVirtualInterface(name string) bool {
	name = strings.ToLower(name)
	for _, kw := range []string{
		"wsl", "hyper-v", "vethernet", "vmware", "virtualbox",
		"vbox", "isatap", "teredo", "loopback",
	} {
		if strings.Contains(name, kw) {
			return true
		}
	}
	return false
}

// isUsefulNetwork retorna true apenas para redes físicas reais
func isUsefulNetwork(ipNet *net.IPNet) bool {
	ip4 := ipNet.IP.To4()
	if ip4 == nil {
		return false
	}
	// Ignora loopback
	if ip4.IsLoopback() {
		return false
	}
	// Ignora link-local APIPA (169.254.0.0/16) — endereços sem DHCP
	if ip4[0] == 169 && ip4[1] == 254 {
		return false
	}
	// Ignora redes muito grandes (prefixo < /16) — quase sempre virtuais
	ones, _ := ipNet.Mask.Size()
	if ones < 16 {
		return false
	}
	// Ignora 172.16–31.x.x — WSL, Hyper-V, Docker
	if ip4[0] == 172 && ip4[1] >= 16 && ip4[1] <= 31 {
		return false
	}
	return true
}

// DetectLocalNetworks retorna apenas as redes físicas locais (exclui WSL, Hyper-V, link-local)
func DetectLocalNetworks(interfaces []NetworkInterface) []string {
	seen := make(map[string]bool)
	var networks []string

	nifs, _ := net.Interfaces()
	for _, nif := range nifs {
		if isVirtualInterface(nif.Name) {
			continue
		}

		addrs, _ := nif.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if !isUsefulNetwork(ipNet) {
				continue
			}
			ip4 := ipNet.IP.To4()
			masked := ip4.Mask(ipNet.Mask)
			netStr := (&net.IPNet{IP: masked, Mask: ipNet.Mask}).String()
			if !seen[netStr] {
				seen[netStr] = true
				networks = append(networks, netStr)
			}
		}
	}
	return networks
}
