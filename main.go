// inventory-agent — Agente de inventário de hardware e descoberta de rede
//
// Uso:
//   inventory-agent.exe [caminho/para/config.json]
//
// Modo AGENTE (padrão):
//   Coleta hardware, SO, IP/MAC/hostname/usuário e envia ao banco.
//
// Modo MASTER (definido no banco):
//   Faz tudo do agente + varredura de rede para descobrir impressoras,
//   relógios de ponto e outros dispositivos.
//
// Para tornar uma máquina MASTER, execute no banco:
//   UPDATE inv_agent_config SET is_master=1 WHERE mac_address='AA:BB:CC:DD:EE:FF';
// Opcionalmente defina as redes a varrer:
//   UPDATE inv_agent_config SET network_ranges='["192.168.1.0/24"]' WHERE mac_address='...';

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"strings"
	"time"
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime)
	log.SetPrefix("[inventory] ")

	// ------------------------------------------------------------------ flags
	forceMaster  := flag.Bool("master", false, "Forçar modo MASTER (ignora configuração do banco)")
	networkFlag  := flag.String("network", "", `Rede(s) a varrer, separadas por vírgula. Ex: -network "192.168.1.0/24,10.0.0.0/24"`)
	cfgFlag      := flag.String("config", "config.json", "Caminho para o config.json")
	flag.Parse()

	banner()

	if *forceMaster {
		log.Println("⚡ Modo MASTER forçado via flag -master")
	}

	// ------------------------------------------------------------------ config
	cfg, err := LoadConfig(*cfgFlag)
	if err != nil {
		log.Fatalf("Configuração: %v", err)
	}
	log.Printf("Banco: %s@%s:%s/%s", cfg.Database.Username, cfg.Database.Host,
		cfg.Database.Port, cfg.Database.Database)

	// ------------------------------------------------------------------ banco
	db, err := ConnectDB(cfg.Database)
	if err != nil {
		log.Fatalf("Conexão: %v", err)
	}
	defer db.Close()
	log.Println("Conexão com banco estabelecida")

	// ------------------------------------------------------------ migrações
	log.Println("Verificando tabelas...")
	if err := MigrateDB(db); err != nil {
		log.Fatalf("Migração: %v", err)
	}

	// --------------------------------------------------- informações do sistema
	log.Println("Coletando informações do sistema...")
	sysInfo, err := CollectSystemInfo()
	if err != nil {
		log.Printf("Aviso (sistema): %v", err)
	}

	// ---------------------------------------------------- hardware (WMI/Windows)
	log.Println("Coletando inventário de hardware...")
	hwComponents := CollectHardwareInventory()
	log.Printf("%d componentes de hardware detectados", len(hwComponents))

	// ---------------------------------------------------- antivírus
	log.Println("Coletando status de antivírus...")
	avList := CollectAntivirus()
	log.Printf("%d produto(s) de antivírus detectado(s)", len(avList))

	// ---------------------------------------------------- software instalado
	log.Println("Coletando inventário de software...")
	swList := CollectSoftwareInventory()
	log.Printf("%d software(s) detectado(s)", len(swList))

	// ---------------------------------------------------- atualizações do SO
	log.Println("Coletando atualizações do SO...")
	osUpdates := CollectOSUpdates()
	log.Printf("%d atualização(ões) detectada(s)", len(osUpdates))

	// ---------------------------------------------------- persistência
	deviceID, err := UpsertDevice(db, cfg.EmpresaID, sysInfo)
	if err != nil {
		log.Fatalf("Salvar dispositivo: %v", err)
	}
	log.Printf("Dispositivo salvo: id=%d", deviceID)

	if err := UpsertHardwareComponents(db, cfg.EmpresaID, deviceID, hwComponents); err != nil {
		log.Printf("Aviso (hardware): %v", err)
	}

	if err := UpsertAntivirus(db, cfg.EmpresaID, deviceID, avList); err != nil {
		log.Printf("Aviso (antivírus): %v", err)
	}

	if err := UpsertSoftwareInventory(db, cfg.EmpresaID, deviceID, swList); err != nil {
		log.Printf("Aviso (software): %v", err)
	}

	if err := UpsertOSUpdates(db, cfg.EmpresaID, deviceID, osUpdates); err != nil {
		log.Printf("Aviso (updates): %v", err)
	}

	if err := SyncWithCI(db, cfg.EmpresaID, deviceID, sysInfo); err != nil {
		log.Printf("Aviso (CMDB): %v", err)
	}

	// ------------------------------------------------------ verificação MASTER
	isMaster, masterCfg, err := CheckIfMaster(db, cfg.EmpresaID, sysInfo.PrimaryMAC, sysInfo.Hostname)
	if err != nil {
		log.Printf("Aviso (MASTER check): %v", err)
	}

	// Flag -master sobrescreve o banco
	if *forceMaster {
		isMaster = true
	}

	if isMaster {
		log.Println("═══════════════════════════════════")
		log.Println("MODO MASTER — iniciando varredura de rede")
		log.Println("═══════════════════════════════════")

		var networks []string

		// Prioridade 1: flag -network passada na linha de comando
		if *networkFlag != "" {
			for _, n := range strings.Split(*networkFlag, ",") {
				n = strings.TrimSpace(n)
				if n != "" {
					networks = append(networks, n)
				}
			}
			log.Printf("Redes via flag -network: %v", networks)

		// Prioridade 2: network_ranges configurado no banco
		} else if masterCfg != nil && masterCfg.NetworkRanges != "" {
			if err := json.Unmarshal([]byte(masterCfg.NetworkRanges), &networks); err != nil {
				log.Printf("Aviso: network_ranges inválido no banco: %v", err)
			} else {
				log.Printf("Redes via banco: %v", networks)
			}
		}

		// Prioridade 3: auto-detecta pelas interfaces locais
		if len(networks) == 0 {
			networks = DetectLocalNetworks(sysInfo.Interfaces)
			log.Printf("Redes auto-detectadas: %v", networks)
		}

		RunMasterScan(db, cfg.EmpresaID, sysInfo.Hostname, sysInfo.PrimaryIP, networks)
	}

	// ----------------------------------------------------------------- resumo
	printSummary(sysInfo, hwComponents, avList, swList, osUpdates, isMaster)
}

// ---------------------------------------------------------------------------

func banner() {
	fmt.Println("╔════════════════════════════════════════╗")
	fmt.Println("║     Inventory Agent v" + AgentVersion + "              ║")
	fmt.Println("╚════════════════════════════════════════╝")
	fmt.Println()
}

func printSummary(info *SystemInfo, hw []HardwareComponent, av []AntivirusInfo, sw []SoftwareInfo, updates []OSUpdate, isMaster bool) {
	masterStr := "Não"
	if isMaster {
		masterStr = "Sim (varredura de rede ativa)"
	}

	// Conta componentes por tipo
	counts := make(map[string]int)
	for _, c := range hw {
		counts[c.ComponentType]++
	}

	// Conta updates por status
	updInstalled := 0
	updAvailable := 0
	for _, u := range updates {
		if u.Status == "installed" {
			updInstalled++
		} else {
			updAvailable++
		}
	}

	fmt.Println()
	fmt.Println("════════════ RESUMO DO INVENTÁRIO ════════════")
	fmt.Printf("  Concluído em : %s\n", time.Now().Format("02/01/2006 15:04:05"))
	fmt.Printf("  Hostname     : %s\n", info.Hostname)
	fmt.Printf("  Usuário      : %s\n", info.Username)
	fmt.Printf("  IP principal : %s\n", info.PrimaryIP)
	fmt.Printf("  MAC principal: %s\n", info.PrimaryMAC)
	fmt.Printf("  SO           : %s\n", info.OSName)
	fmt.Printf("  Versão SO    : %s (build %s)\n", info.OSVersion, info.OSBuild)
	fmt.Printf("  Arquitetura  : %s\n", info.OSArch)
	fmt.Printf("  Hardware     : %d componentes\n", len(hw))
	if len(counts) > 0 {
		for t, n := range counts {
			fmt.Printf("    %-14s: %d\n", t, n)
		}
	}
	fmt.Printf("  Antivírus    : %d produto(s)\n", len(av))
	for _, a := range av {
		fmt.Printf("    %-20s: %s\n", a.ProductName, a.Status)
	}
	fmt.Printf("  Software     : %d programa(s)\n", len(sw))
	fmt.Printf("  Updates SO   : %d total", len(updates))
	if len(updates) > 0 {
		fmt.Printf(" (instalados: %d, disponíveis: %d)", updInstalled, updAvailable)
	}
	fmt.Println()
	fmt.Printf("  MASTER       : %s\n", masterStr)
	fmt.Println("══════════════════════════════════════════════")
	fmt.Println()
	fmt.Println("Pressione ENTER para sair...")
	fmt.Scanln()
}
