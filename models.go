package main

const AgentVersion = "1.0.0"

type HardwareComponent struct {
	ComponentType  string                 `json:"component_type"`
	Manufacturer   string                 `json:"manufacturer"`
	Model          string                 `json:"model"`
	SerialNumber   string                 `json:"serial_number"`
	Capacity       string                 `json:"capacity"`
	AdditionalInfo map[string]interface{} `json:"additional_info"`
}

type NetworkInterface struct {
	Name        string
	MACAddress  string
	IPAddresses []string
}

type SystemInfo struct {
	Hostname   string
	Username   string
	PrimaryIP  string
	PrimaryMAC string
	OSName     string
	OSVersion  string
	OSArch     string
	OSBuild    string
	Interfaces []NetworkInterface
}

type OSInfo struct {
	Name    string
	Version string
	Arch    string
	Build   string
}

type AgentConfig struct {
	ID                  int
	EmpresaID           int
	Hostname            string
	MACAddress          string
	IsMaster            bool
	NetworkRanges       string
	ScanIntervalMinutes int
	Ativo               bool
}

type NetworkDevice struct {
	DeviceType   string
	Name         string
	IPAddress    string
	MACAddress   string
	Hostname     string
	Manufacturer string
	OpenPorts    string
	HTTPTitle    string
	Status       string
	ExtraInfo    string
	DiscoveredBy string
}

type AntivirusInfo struct {
	ProductName string
	IsEnabled   bool
	IsUpToDate  bool
	Status      string // "active", "inactive", "not_found"
}

type SoftwareInfo struct {
	Name        string
	Version     string
	Publisher   string
	InstallDate string
	InstallPath string
	SizeMB      float64
}

type OSUpdate struct {
	UpdateID    string
	Description string
	InstallDate string
	Status      string // "installed", "available"
}

type DBConfig struct {
	Driver   string `json:"driver"`
	Host     string `json:"host"`
	Port     string `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type Config struct {
	Database  DBConfig `json:"database"`
	EmpresaID string   `json:"empresaId"`
}
