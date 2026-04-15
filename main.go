// inventory-agent — Agente de inventário de hardware e descoberta de rede
//
// Uso:
//   inventory-agent.exe                           → coleta única (duplo-clique / tarefa agendada)
//   inventory-agent.exe install                   → instala como Serviço Windows
//   inventory-agent.exe remove                    → remove o Serviço Windows
//   inventory-agent.exe start                     → inicia o Serviço Windows
//   inventory-agent.exe stop                      → para o Serviço Windows
//   inventory-agent.exe -master -network "x.x.x.x/24"  → flags avançadas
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
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	serviceName = "InventoryAgent"
	serviceDesc = "Agente de inventário de hardware e descoberta de rede"
)

func main() {
	setupFileLogging()
	log.SetFlags(log.Ldate | log.Ltime)
	log.SetPrefix("[inventory] ")

	// ---------------------------------------------------------- Serviço Windows
	if isWindowsService() {
		runAsService()
		return
	}

	// ----------------------------------------- Comandos de gerência do serviço
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "install":
			if err := installService(); err != nil {
				log.Fatalf("Erro ao instalar serviço: %v", err)
			}
			fmt.Println("Serviço instalado com sucesso!")
			return
		case "remove":
			if err := removeService(); err != nil {
				log.Fatalf("Erro ao remover serviço: %v", err)
			}
			fmt.Println("Serviço removido com sucesso!")
			return
		case "start":
			if err := startServiceCmd(); err != nil {
				log.Fatalf("Erro ao iniciar serviço: %v", err)
			}
			fmt.Println("Serviço iniciado com sucesso!")
			return
		case "stop":
			if err := stopServiceCmd(); err != nil {
				log.Fatalf("Erro ao parar serviço: %v", err)
			}
			fmt.Println("Serviço parado com sucesso!")
			return
		}
	}

	// ---------------------------------------------------------- Execução direta
	forceMaster := flag.Bool("master", false, "Forçar modo MASTER (ignora configuração do banco)")
	networkFlag := flag.String("network", "", `Rede(s) a varrer, separadas por vírgula. Ex: -network "192.168.1.0/24,10.0.0.0/24"`)
	cfgFlag := flag.String("config", "", "Caminho para o config.json")
	flag.Parse()

	cfgPath := *cfgFlag
	if cfgPath == "" {
		cfgPath = filepath.Join(exeDir(), "config.json")
	}

	runAgentOnce(cfgPath, *forceMaster, *networkFlag)
}

// exeDir retorna o diretório onde o executável está localizado.
func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(exe)
}

// setupFileLogging redireciona o log para um arquivo ao lado do executável.
func setupFileLogging() {
	logPath := filepath.Join(exeDir(), "inventory-agent.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return
	}
	log.SetOutput(f)
}

// runAgentOnce executa uma coleta completa de inventário.
func runAgentOnce(cfgPath string, forceMaster bool, networkRanges string) {
	log.Println("Iniciando coleta de inventário...")

	if forceMaster {
		log.Println("Modo MASTER forçado via flag -master")
	}

	// ------------------------------------------------------------------ config
	cfg, err := LoadConfig(cfgPath)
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

	if forceMaster {
		isMaster = true
	}

	if isMaster {
		log.Println("═══════════════════════════════════")
		log.Println("MODO MASTER — iniciando varredura de rede")
		log.Println("═══════════════════════════════════")

		var networks []string

		if networkRanges != "" {
			for _, n := range strings.Split(networkRanges, ",") {
				n = strings.TrimSpace(n)
				if n != "" {
					networks = append(networks, n)
				}
			}
			log.Printf("Redes via flag -network: %v", networks)
		} else if masterCfg != nil && masterCfg.NetworkRanges != "" {
			if err := json.Unmarshal([]byte(masterCfg.NetworkRanges), &networks); err != nil {
				log.Printf("Aviso: network_ranges inválido no banco: %v", err)
			} else {
				log.Printf("Redes via banco: %v", networks)
			}
		}

		if len(networks) == 0 {
			networks = DetectLocalNetworks(sysInfo.Interfaces)
			log.Printf("Redes auto-detectadas: %v", networks)
		}

		RunMasterScan(db, cfg.EmpresaID, sysInfo.Hostname, sysInfo.PrimaryIP, networks)
	}

	logSummary(sysInfo, hwComponents, avList, swList, osUpdates, isMaster)
}

func logSummary(info *SystemInfo, hw []HardwareComponent, av []AntivirusInfo, sw []SoftwareInfo, updates []OSUpdate, isMaster bool) {
	updInstalled := 0
	updAvailable := 0
	for _, u := range updates {
		if u.Status == "installed" {
			updInstalled++
		} else {
			updAvailable++
		}
	}

	log.Println("════════════ RESUMO DO INVENTÁRIO ════════════")
	log.Printf("  Concluído em : %s", time.Now().Format("02/01/2006 15:04:05"))
	log.Printf("  Hostname     : %s", info.Hostname)
	log.Printf("  Usuário      : %s", info.Username)
	log.Printf("  IP principal : %s", info.PrimaryIP)
	log.Printf("  MAC principal: %s", info.PrimaryMAC)
	log.Printf("  SO           : %s", info.OSName)
	log.Printf("  Hardware     : %d componentes", len(hw))
	log.Printf("  Antivírus    : %d produto(s)", len(av))
	log.Printf("  Software     : %d programa(s)", len(sw))
	log.Printf("  Updates SO   : %d total (instalados: %d, disponíveis: %d)", len(updates), updInstalled, updAvailable)
	if isMaster {
		log.Println("  MASTER       : Sim (varredura de rede ativa)")
	}
	log.Println("══════════════════════════════════════════════")
}
