//go:build windows

package main

import (
	"log"

	"github.com/StackExchange/wmi"
)

// WMI struct para SecurityCenter2\AntiVirusProduct
type WMIAntiVirusProduct struct {
	DisplayName  string
	ProductState uint32
}

// CollectAntivirus consulta o SecurityCenter2 do Windows para obter status dos antivírus
func CollectAntivirus() []AntivirusInfo {
	var products []WMIAntiVirusProduct
	if err := wmi.Query("SELECT * FROM AntiVirusProduct", &products, ".", `root\SecurityCenter2`); err != nil {
		log.Printf("Aviso (antivírus): %v", err)
		return nil
	}

	var result []AntivirusInfo
	for _, p := range products {
		// Decodifica productState:
		// Bit 0x1000 (4096) = Antivírus habilitado
		// Bit 0x10 (16) = Definições atualizadas
		isEnabled := (p.ProductState & 0x1000) != 0
		isUpToDate := (p.ProductState & 0x10) != 0

		status := "inactive"
		if isEnabled && isUpToDate {
			status = "active"
		}

		result = append(result, AntivirusInfo{
			ProductName: p.DisplayName,
			IsEnabled:   isEnabled,
			IsUpToDate:  isUpToDate,
			Status:      status,
		})
	}

	return result
}
