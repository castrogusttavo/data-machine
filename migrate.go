package main

import (
	"database/sql"
	"log"
	"strings"
)

func MigrateDB(db *sql.DB) error {
	stmts := []struct {
		name string
		sql  string
	}{
		{"inv_agent_config", sqlCreateAgentConfig},
		{"inv_device", sqlCreateDevice},
		{"inv_hardware_component", sqlCreateHardwareComponent},
		{"inv_network_device", sqlCreateNetworkDevice},
		{"inv_antivirus", sqlCreateAntivirus},
		{"inv_software", sqlCreateSoftware},
		{"inv_os_update", sqlCreateOSUpdate},
	}

	for _, s := range stmts {
		if _, err := db.Exec(s.sql); err != nil {
			return err
		}
		log.Printf("  tabela %s: OK", s.name)
	}

	// Adiciona empresa_id em tabelas existentes que não tenham a coluna
	alterStmts := []string{
		`ALTER TABLE inv_hardware_component ADD COLUMN empresa_id INT(11) NOT NULL DEFAULT 1 AFTER device_id`,
		`ALTER TABLE inv_antivirus ADD COLUMN empresa_id INT(11) NOT NULL DEFAULT 1 AFTER device_id`,
		`ALTER TABLE inv_software ADD COLUMN empresa_id INT(11) NOT NULL DEFAULT 1 AFTER device_id`,
		`ALTER TABLE inv_os_update ADD COLUMN empresa_id INT(11) NOT NULL DEFAULT 1 AFTER device_id`,
	}
	for _, stmt := range alterStmts {
		if _, err := db.Exec(stmt); err != nil {
			// Ignora erro "Duplicate column name" (coluna já existe)
			if !isDuplicateColumnError(err) {
				return err
			}
		}
	}

	return nil
}

func isDuplicateColumnError(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "Duplicate column name") ||
		strings.Contains(err.Error(), "1060"))
}

const sqlCreateAgentConfig = `
CREATE TABLE IF NOT EXISTS inv_agent_config (
  id                    INT(11) NOT NULL AUTO_INCREMENT,
  empresa_id            INT(11) NOT NULL DEFAULT 1,
  hostname              VARCHAR(160) NOT NULL,
  mac_address           VARCHAR(32)  NOT NULL,
  is_master             TINYINT(1)   NOT NULL DEFAULT 0,
  network_ranges        TEXT DEFAULT NULL,
  scan_interval_minutes INT(11)      NOT NULL DEFAULT 60,
  descricao             VARCHAR(255) DEFAULT NULL,
  ativo                 TINYINT(1)   NOT NULL DEFAULT 1,
  created_at            DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at            DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_mac (mac_address),
  KEY idx_master (is_master, ativo)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateDevice = `
CREATE TABLE IF NOT EXISTS inv_device (
  id            BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  empresa_id    INT(11)    NOT NULL DEFAULT 1,
  ci_id         BIGINT(20) UNSIGNED DEFAULT NULL,
  hostname      VARCHAR(160) DEFAULT NULL,
  username      VARCHAR(120) DEFAULT NULL,
  ip_address    VARCHAR(45)  DEFAULT NULL,
  mac_address   VARCHAR(32)  DEFAULT NULL,
  os_name       VARCHAR(160) DEFAULT NULL,
  os_version    VARCHAR(80)  DEFAULT NULL,
  os_arch       VARCHAR(20)  DEFAULT NULL,
  os_build      VARCHAR(30)  DEFAULT NULL,
  agent_version VARCHAR(20)  NOT NULL DEFAULT '1.0.0',
  last_seen     DATETIME     DEFAULT NULL,
  status        ENUM('online','offline','unknown') NOT NULL DEFAULT 'online',
  created_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_mac (mac_address),
  KEY idx_hostname (hostname),
  KEY idx_ip (ip_address),
  KEY idx_ci (ci_id),
  KEY idx_status (status, last_seen)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateHardwareComponent = `
CREATE TABLE IF NOT EXISTS inv_hardware_component (
  id             BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  device_id      BIGINT(20) UNSIGNED NOT NULL,
  empresa_id     INT(11)    NOT NULL DEFAULT 1,
  component_type ENUM('cpu','memory','disk','gpu','motherboard','network') NOT NULL,
  manufacturer   VARCHAR(120) DEFAULT NULL,
  model          VARCHAR(160) DEFAULT NULL,
  serial_number  VARCHAR(120) DEFAULT NULL,
  capacity       VARCHAR(60)  DEFAULT NULL,
  additional_info LONGTEXT    DEFAULT NULL,
  created_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at     DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_device (device_id),
  KEY idx_type   (device_id, component_type),
  CONSTRAINT fk_hw_device FOREIGN KEY (device_id)
    REFERENCES inv_device (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateNetworkDevice = `
CREATE TABLE IF NOT EXISTS inv_network_device (
  id            BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  empresa_id    INT(11)    NOT NULL DEFAULT 1,
  device_type   ENUM('printer','ponto','switch','ap','camera','servidor','outro') NOT NULL DEFAULT 'outro',
  nome          VARCHAR(160) DEFAULT NULL,
  ip_address    VARCHAR(45)  NOT NULL,
  mac_address   VARCHAR(32)  DEFAULT NULL,
  hostname      VARCHAR(160) DEFAULT NULL,
  manufacturer  VARCHAR(120) DEFAULT NULL,
  open_ports    VARCHAR(255) DEFAULT NULL,
  http_title    VARCHAR(255) DEFAULT NULL,
  status        ENUM('online','offline','unknown') NOT NULL DEFAULT 'online',
  extra_info    LONGTEXT     DEFAULT NULL,
  discovered_by VARCHAR(160) DEFAULT NULL,
  last_seen     DATETIME     DEFAULT NULL,
  created_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uk_ip (ip_address),
  KEY idx_type   (device_type),
  KEY idx_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateAntivirus = `
CREATE TABLE IF NOT EXISTS inv_antivirus (
  id           BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  device_id    BIGINT(20) UNSIGNED NOT NULL,
  empresa_id   INT(11)    NOT NULL DEFAULT 1,
  product_name VARCHAR(160) DEFAULT NULL,
  is_enabled   TINYINT(1)   NOT NULL DEFAULT 0,
  is_uptodate  TINYINT(1)   NOT NULL DEFAULT 0,
  status       VARCHAR(20)  NOT NULL DEFAULT 'unknown',
  created_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_device (device_id),
  CONSTRAINT fk_av_device FOREIGN KEY (device_id)
    REFERENCES inv_device (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateSoftware = `
CREATE TABLE IF NOT EXISTS inv_software (
  id            BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  device_id     BIGINT(20) UNSIGNED NOT NULL,
  empresa_id    INT(11)    NOT NULL DEFAULT 1,
  software_name VARCHAR(255) DEFAULT NULL,
  version       VARCHAR(120) DEFAULT NULL,
  publisher     VARCHAR(160) DEFAULT NULL,
  install_date  VARCHAR(20)  DEFAULT NULL,
  install_path  VARCHAR(500) DEFAULT NULL,
  size_mb       DECIMAL(10,2) DEFAULT NULL,
  created_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at    DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_device (device_id),
  KEY idx_name   (software_name),
  CONSTRAINT fk_sw_device FOREIGN KEY (device_id)
    REFERENCES inv_device (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`

const sqlCreateOSUpdate = `
CREATE TABLE IF NOT EXISTS inv_os_update (
  id           BIGINT(20) UNSIGNED NOT NULL AUTO_INCREMENT,
  device_id    BIGINT(20) UNSIGNED NOT NULL,
  empresa_id   INT(11)    NOT NULL DEFAULT 1,
  update_id    VARCHAR(120) DEFAULT NULL,
  description  VARCHAR(255) DEFAULT NULL,
  install_date VARCHAR(30)  DEFAULT NULL,
  status       VARCHAR(20)  NOT NULL DEFAULT 'installed',
  created_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
  updated_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  KEY idx_device (device_id),
  CONSTRAINT fk_update_device FOREIGN KEY (device_id)
    REFERENCES inv_device (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci`
