package main

import (
	"encoding/json"
	"fmt"
	"os"
)

func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("não foi possível ler %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("JSON inválido em %s: %w", path, err)
	}
	if cfg.Database.Host == "" {
		return nil, fmt.Errorf("configuração de banco inválida em %s", path)
	}
	return &cfg, nil
}
