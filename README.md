# Inventory Agent

Agente de inventário de hardware e descoberta de rede para **Windows** e **Linux**.
Coleta informações de hardware, SO e rede, salva em um banco MySQL e sincroniza com o CMDB do ServiceDesk.

## Funcionalidades

- **Modo AGENTE** — coleta hardware (CPU, memória, disco, GPU, placa-mãe, rede), SO, IP/MAC/hostname/usuário e envia ao banco.
- **Modo MASTER** — faz tudo do agente + varredura de rede para descobrir impressoras, relógios de ponto, switches e outros dispositivos.
- Criação automática de tabelas no banco (migração).
- Auto-registro do agente na primeira execução.
- Sincronização automática com o CMDB (`servicedesk_ci`).

## Pré-requisitos

| Requisito | Versão mínima |
|-----------|---------------|
| Go        | 1.21          |
| MySQL     | 5.7+ / 8.0+   |

### Linux (extras opcionais)

Estes pacotes melhoram a coleta mas **não são obrigatórios** — o agente funciona sem eles:

```bash
# Debian/Ubuntu
sudo apt install pciutils dmidecode

# RHEL/Fedora
sudo dnf install pciutils dmidecode
```

| Pacote       | Para quê                                      | Sem ele                                |
|--------------|-----------------------------------------------|----------------------------------------|
| `pciutils`   | Detectar GPU via `lspci`                       | GPU não é listada                      |
| `dmidecode`  | Detalhes por pente de RAM (fabricante, modelo) | Mostra apenas o total via `/proc/meminfo` |

> `dmidecode` precisa de **root** para funcionar. Sem root, o fallback `/proc/meminfo` é usado automaticamente.

## Configuração

Crie um arquivo `config.json` no mesmo diretório do binário (ou passe o caminho via flag `-config`):

```json
{
  "database": {
    "driver": "mysql",
    "host": "10.25.100.18",
    "port": "3306",
    "database": "servicedesk",
    "username": "root",
    "password": "sua_senha"
  }
}
```

## Compilação

### Windows

```powershell
go build -o inventory-agent.exe .
```

### Linux

```bash
go build -o inventory-agent .
```

### Cross-compile (Windows -> Linux)

```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; go build -o inventory-agent .
```

### Cross-compile (Linux -> Windows)

```bash
GOOS=windows GOARCH=amd64 go build -o inventory-agent.exe .
```

## Uso

### Modo AGENTE (padrão)

Coleta hardware e SO da máquina local e salva no banco.

```bash
# Windows
inventory-agent.exe

# Linux
./inventory-agent
```

### Modo MASTER

Coleta hardware + faz varredura de rede para descobrir dispositivos.

```bash
# Forçar modo MASTER via flag
./inventory-agent -master

# MASTER com rede(s) específica(s)
./inventory-agent -master -network "192.168.1.0/24,10.0.0.0/24"

# Config customizado
./inventory-agent -config /etc/inventory/config.json
```

### Ativar MASTER pelo banco de dados

Sem precisar da flag `-master`, defina direto no banco:

```sql
-- Tornar uma máquina MASTER
UPDATE inv_agent_config SET is_master = 1 WHERE mac_address = 'AA:BB:CC:DD:EE:FF';

-- Definir as redes a varrer (opcional — se não definir, auto-detecta)
UPDATE inv_agent_config SET network_ranges = '["192.168.1.0/24","10.0.0.0/24"]'
WHERE mac_address = 'AA:BB:CC:DD:EE:FF';
```

### Flags disponíveis

| Flag        | Descrição                                           | Padrão         |
|-------------|-----------------------------------------------------|----------------|
| `-master`   | Forçar modo MASTER (ignora config do banco)          | `false`        |
| `-network`  | Rede(s) a varrer, separadas por vírgula              | auto-detecta   |
| `-config`   | Caminho para o `config.json`                         | `config.json`  |

## Executando como serviço

### Linux (systemd)

Crie o arquivo `/etc/systemd/system/inventory-agent.service`:

```ini
[Unit]
Description=Inventory Agent
After=network.target

[Service]
Type=oneshot
ExecStart=/opt/inventory-agent/inventory-agent -config /opt/inventory-agent/config.json
WorkingDirectory=/opt/inventory-agent

[Install]
WantedBy=multi-user.target
```

Para executar periodicamente, crie um timer `/etc/systemd/system/inventory-agent.timer`:

```ini
[Unit]
Description=Inventory Agent Timer

[Timer]
OnCalendar=hourly
Persistent=true

[Install]
WantedBy=timers.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now inventory-agent.timer
```

### Windows (Agendador de Tarefas)

```powershell
schtasks /create /tn "InventoryAgent" /tr "C:\inventory-agent\inventory-agent.exe" /sc hourly /ru SYSTEM
```

## Fontes de dados por plataforma

### Windows

Coleta via **WMI** (Windows Management Instrumentation) — não precisa de privilégios extras.

| Componente  | Classe WMI                  |
|-------------|-----------------------------|
| CPU         | `Win32_Processor`           |
| Memória     | `Win32_PhysicalMemory`      |
| Disco       | `Win32_DiskDrive`           |
| GPU         | `Win32_VideoController`     |
| Placa-mãe   | `Win32_BaseBoard` + `Win32_BIOS` |
| Rede        | `Win32_NetworkAdapter`      |
| SO          | `Win32_OperatingSystem`     |

### Linux

Coleta via `/proc`, `/sys` e comandos do sistema.

| Componente  | Fonte                                            |
|-------------|--------------------------------------------------|
| CPU         | `/proc/cpuinfo`                                  |
| Memória     | `dmidecode -t memory` (root) ou `/proc/meminfo`  |
| Disco       | `/sys/block/*/device/{model,vendor}`, `/sys/block/*/size` |
| GPU         | `lspci` + `/sys/class/drm/` ou `nvidia-smi`      |
| Placa-mãe   | `/sys/class/dmi/id/board_{vendor,name,serial}`   |
| Rede        | `/sys/class/net/*/`                              |
| SO          | `/etc/os-release` + `/proc/version`              |

## Tabelas criadas automaticamente

| Tabela                   | Descrição                                         |
|--------------------------|---------------------------------------------------|
| `inv_agent_config`       | Configuração dos agentes (MASTER, redes, intervalo) |
| `inv_device`             | Dispositivos locais (hardware, SO, IP/MAC)         |
| `inv_hardware_component` | Componentes de hardware por dispositivo            |
| `inv_network_device`     | Dispositivos descobertos na rede (modo MASTER)     |

## Descoberta de rede (MASTER)

O modo MASTER faz varredura em duas fases:

1. **Ping** — descobre hosts ativos (100 pings simultâneos, com fallback TCP nas portas 80/443/445/135/22)
2. **Port scan** — identifica serviços nos hosts ativos (50 scans simultâneos)

Portas verificadas: `80, 443, 9100, 631, 515, 23, 9400, 4370, 7788`

Classificação automática:

| Tipo      | Critério                                              |
|-----------|-------------------------------------------------------|
| `printer` | Portas 9100/631/515, keywords HTTP (HP, Ricoh, Xerox...) |
| `ponto`   | Portas 9400/4370/7788, keywords (Control iD, Henry...)  |
| `switch`  | Keywords HTTP (Catalyst, ProCurve, EdgeSwitch...)       |
| `outro`   | Qualquer host ativo sem classificação específica        |

Resolução de hostname: NetBIOS (UDP 137) -> mDNS (UDP 5353) -> Reverse DNS.

Fabricante: consulta à API `macvendors.com` pelo MAC (com cache e rate limit).
