//go:build windows

package main

import "github.com/StackExchange/wmi"

type Win32_OperatingSystem struct {
	Caption        string
	Version        string
	OSArchitecture string
	BuildNumber    string
}

func getOSInfo() (*OSInfo, error) {
	var results []Win32_OperatingSystem
	err := wmi.Query(
		"SELECT Caption, Version, OSArchitecture, BuildNumber FROM Win32_OperatingSystem",
		&results,
	)
	if err != nil || len(results) == 0 {
		return &OSInfo{Name: "Windows (desconhecido)"}, err
	}
	r := results[0]
	return &OSInfo{
		Name:    r.Caption,
		Version: r.Version,
		Arch:    r.OSArchitecture,
		Build:   r.BuildNumber,
	}, nil
}
