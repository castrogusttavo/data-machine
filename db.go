package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// ConnectDB abre e valida a conexão com o banco de dados
func ConnectDB(cfg DBConfig) (*sql.DB, error) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&loc=Local&timeout=10s",
		cfg.Username, cfg.Password, cfg.Host, cfg.Port, cfg.Database)

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("ping falhou em %s:%s — %w", cfg.Host, cfg.Port, err)
	}
	return db, nil
}

// ---------------------------------------------------------------------------
// inv_agent_config
// ---------------------------------------------------------------------------

// CheckIfMaster verifica se esta máquina está configurada como MASTER.
// Se não existir registro, auto-registra como agente comum.
func CheckIfMaster(db *sql.DB, empresaID, mac, hostname string) (bool, *AgentConfig, error) {
	mac = strings.ToUpper(mac)

	row := db.QueryRow(`
		SELECT id, empresa_id, hostname, mac_address, is_master,
		       COALESCE(network_ranges,''), scan_interval_minutes, ativo
		FROM inv_agent_config
		WHERE mac_address = ? AND ativo = 1`, mac)

	cfg := &AgentConfig{}
	err := row.Scan(
		&cfg.ID, &cfg.EmpresaID, &cfg.Hostname, &cfg.MACAddress,
		&cfg.IsMaster, &cfg.NetworkRanges, &cfg.ScanIntervalMinutes, &cfg.Ativo,
	)

	if err == sql.ErrNoRows {
		// Auto-registra a máquina como agente (is_master=0)
		_, err2 := db.Exec(`
			INSERT INTO inv_agent_config (empresa_id, hostname, mac_address, is_master, scan_interval_minutes)
			VALUES (?, ?, ?, 0, 60)
			ON DUPLICATE KEY UPDATE hostname=VALUES(hostname), updated_at=NOW()`,
			empresaID, hostname, mac)
		if err2 != nil {
			log.Printf("aviso: auto-registro de agente falhou: %v", err2)
		}
		return false, nil, nil
	}
	if err != nil {
		return false, nil, fmt.Errorf("CheckIfMaster: %w", err)
	}
	return cfg.IsMaster, cfg, nil
}

// ---------------------------------------------------------------------------
// inv_device
// ---------------------------------------------------------------------------

// UpsertDevice insere ou atualiza o registro do dispositivo local
func UpsertDevice(db *sql.DB, empresaID string, info *SystemInfo) (int64, error) {
	mac := strings.ToUpper(info.PrimaryMAC)

	result, err := db.Exec(`
		INSERT INTO inv_device
		  (empresa_id, hostname, username, ip_address, mac_address,
		   os_name, os_version, os_arch, os_build, agent_version, last_seen, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(), 'online')
		ON DUPLICATE KEY UPDATE
		  hostname      = VALUES(hostname),
		  username      = VALUES(username),
		  ip_address    = VALUES(ip_address),
		  os_name       = VALUES(os_name),
		  os_version    = VALUES(os_version),
		  os_arch       = VALUES(os_arch),
		  os_build      = VALUES(os_build),
		  agent_version = VALUES(agent_version),
		  last_seen     = NOW(),
		  status        = 'online',
		  updated_at    = NOW()`,
		empresaID, info.Hostname, info.Username, info.PrimaryIP, mac,
		info.OSName, info.OSVersion, info.OSArch, info.OSBuild, AgentVersion)
	if err != nil {
		return 0, err
	}

	// ON DUPLICATE KEY UPDATE retorna 2 como RowsAffected mas LastInsertId pode ser 0
	if id, _ := result.LastInsertId(); id > 0 {
		return id, nil
	}
	// busca o ID da linha já existente
	var id int64
	if err := db.QueryRow(`SELECT id FROM inv_device WHERE mac_address = ?`, mac).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// ---------------------------------------------------------------------------
// inv_hardware_component
// ---------------------------------------------------------------------------

// UpsertHardwareComponents apaga e reinsere os componentes de hardware do dispositivo.
// A abordagem "delete + insert" garante que hardware removido (ex: pente de RAM) suma do banco.
func UpsertHardwareComponents(db *sql.DB, empresaID string, deviceID int64, components []HardwareComponent) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM inv_hardware_component WHERE device_id = ?`, deviceID); err != nil {
		return err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO inv_hardware_component
		  (device_id, empresa_id, component_type, manufacturer, model, serial_number, capacity, additional_info)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, c := range components {
		infoJSON, _ := json.Marshal(c.AdditionalInfo)
		if _, err := stmt.Exec(deviceID, empresaID, c.ComponentType, c.Manufacturer,
			c.Model, c.SerialNumber, c.Capacity, string(infoJSON)); err != nil {
			return fmt.Errorf("inserindo %s: %w", c.ComponentType, err)
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------
// servicedesk_ci — sincronização automática com o CMDB existente
// ---------------------------------------------------------------------------

// SyncWithCI cria ou atualiza o item de configuração no CMDB do servicedesk.
// Tenta parear pelo MAC ou IP; se não encontrar, cria um novo CI.
func SyncWithCI(db *sql.DB, empresaID string, deviceID int64, info *SystemInfo) error {
	mac := strings.ToUpper(info.PrimaryMAC)

	// Verifica se o dispositivo já tem CI vinculado
	var ciID int64
	err := db.QueryRow(`SELECT COALESCE(ci_id,0) FROM inv_device WHERE id = ?`, deviceID).Scan(&ciID)
	if err != nil {
		return err
	}

	if ciID == 0 {
		// Tenta encontrar CI existente pelo MAC ou IP
		err = db.QueryRow(`
			SELECT id FROM servicedesk_ci
			WHERE empresa_id = ? AND (mac = ? OR ip = ?)
			LIMIT 1`, empresaID, mac, info.PrimaryIP).Scan(&ciID)

		if err == sql.ErrNoRows {
			// Cria novo CI
			res, err2 := db.Exec(`
				INSERT INTO servicedesk_ci
				  (empresa_id, tipo, nome, ip, mac, status, criticidade, identificador, descricao)
				VALUES (?, 'Workstation', ?, ?, ?, 'ativo', 'baixa', ?, ?)`,
				empresaID, info.Hostname, info.PrimaryIP, mac, info.Hostname,
				fmt.Sprintf("SO: %s %s | Usuário: %s", info.OSName, info.OSVersion, info.Username))
			if err2 != nil {
				return fmt.Errorf("criar CI: %w", err2)
			}
			ciID, _ = res.LastInsertId()
			log.Printf("CI criado: id=%d hostname=%s", ciID, info.Hostname)
		} else if err != nil {
			return err
		}

		// Vincula CI ao inv_device
		_, _ = db.Exec(`UPDATE inv_device SET ci_id = ? WHERE id = ?`, ciID, deviceID)
	}

	// Atualiza CI com as informações mais recentes
	_, _ = db.Exec(`
		UPDATE servicedesk_ci
		SET nome        = ?,
		    ip          = ?,
		    mac         = ?,
		    descricao   = ?,
		    updated_at  = NOW()
		WHERE id = ?`,
		info.Hostname, info.PrimaryIP, mac,
		fmt.Sprintf("SO: %s %s | Usuário: %s", info.OSName, info.OSVersion, info.Username),
		ciID)

	return nil
}

// ---------------------------------------------------------------------------
// inv_antivirus
// ---------------------------------------------------------------------------

// UpsertAntivirus apaga e reinsere os registros de antivírus do dispositivo
func UpsertAntivirus(db *sql.DB, empresaID string, deviceID int64, avList []AntivirusInfo) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM inv_antivirus WHERE device_id = ?`, deviceID); err != nil {
		return err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO inv_antivirus (device_id, empresa_id, product_name, is_enabled, is_uptodate, status)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, av := range avList {
		if _, err := stmt.Exec(deviceID, empresaID, av.ProductName, av.IsEnabled, av.IsUpToDate, av.Status); err != nil {
			return fmt.Errorf("inserindo antivírus %s: %w", av.ProductName, err)
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------
// inv_software
// ---------------------------------------------------------------------------

// UpsertSoftwareInventory apaga e reinsere o inventário de software do dispositivo
func UpsertSoftwareInventory(db *sql.DB, empresaID string, deviceID int64, swList []SoftwareInfo) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM inv_software WHERE device_id = ?`, deviceID); err != nil {
		return err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO inv_software
		  (device_id, empresa_id, software_name, version, publisher, install_date, install_path, size_mb)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, sw := range swList {
		var sizeMB interface{}
		if sw.SizeMB > 0 {
			sizeMB = sw.SizeMB
		}
		installDate := sw.InstallDate
		if installDate == "" {
			installDate = ""
		}
		if _, err := stmt.Exec(deviceID, empresaID, sw.Name, sw.Version, sw.Publisher,
			nilIfEmpty(installDate), nilIfEmpty(sw.InstallPath), sizeMB); err != nil {
			return fmt.Errorf("inserindo software %s: %w", sw.Name, err)
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------------------
// inv_os_update
// ---------------------------------------------------------------------------

// UpsertOSUpdates apaga e reinsere as atualizações do SO do dispositivo
func UpsertOSUpdates(db *sql.DB, empresaID string, deviceID int64, updates []OSUpdate) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`DELETE FROM inv_os_update WHERE device_id = ?`, deviceID); err != nil {
		return err
	}

	stmt, err := tx.Prepare(`
		INSERT INTO inv_os_update (device_id, empresa_id, update_id, description, install_date, status)
		VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, u := range updates {
		if _, err := stmt.Exec(deviceID, empresaID, u.UpdateID, u.Description,
			nilIfEmpty(u.InstallDate), u.Status); err != nil {
			return fmt.Errorf("inserindo update %s: %w", u.UpdateID, err)
		}
	}
	return tx.Commit()
}

// nilIfEmpty retorna nil se a string for vazia, caso contrário retorna a string
func nilIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// ---------------------------------------------------------------------------
// inv_network_device  (usado pelo MASTER)
// ---------------------------------------------------------------------------

// UpsertNetworkDevice insere ou atualiza um dispositivo descoberto na rede
func UpsertNetworkDevice(db *sql.DB, empresaID string, dev *NetworkDevice) error {
	_, err := db.Exec(`
		INSERT INTO inv_network_device
		  (empresa_id, device_type, nome, ip_address, mac_address, hostname,
		   manufacturer, open_ports, http_title, status, extra_info, discovered_by, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW())
		ON DUPLICATE KEY UPDATE
		  device_type   = VALUES(device_type),
		  nome          = VALUES(nome),
		  mac_address   = COALESCE(VALUES(mac_address), mac_address),
		  hostname      = COALESCE(VALUES(hostname), hostname),
		  manufacturer  = COALESCE(VALUES(manufacturer), manufacturer),
		  open_ports    = VALUES(open_ports),
		  http_title    = COALESCE(VALUES(http_title), http_title),
		  status        = VALUES(status),
		  extra_info    = VALUES(extra_info),
		  discovered_by = VALUES(discovered_by),
		  last_seen     = NOW(),
		  updated_at    = NOW()`,
		empresaID, dev.DeviceType, dev.Name, dev.IPAddress, dev.MACAddress,
		dev.Hostname, dev.Manufacturer, dev.OpenPorts, dev.HTTPTitle,
		dev.Status, dev.ExtraInfo, dev.DiscoveredBy)
	return err
}
