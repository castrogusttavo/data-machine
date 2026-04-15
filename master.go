package main

import (
	"bufio"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Constantes de varredura
// ---------------------------------------------------------------------------

// Portas verificadas em cada host
var scanPorts = []int{
	80,   // HTTP
	443,  // HTTPS
	9100, // JetDirect (impressoras)
	631,  // IPP (Internet Printing Protocol)
	515,  // LPD (impressoras antigas)
	23,   // Telnet (equipamentos legados)
	9400, // Control iD (relógio de ponto)
	4370, // ZKTeco/Relógio de ponto
	7788, // Henry (relógio de ponto)
}

// Palavras-chave em títulos HTTP que indicam tipo de dispositivo
var printerKeywords = []string{
	"printer", "impressora", "laserjet", "ricoh", "xerox", "lexmark",
	"brother", "epson", "canon", "kyocera", "hp ", "samsung printer",
	"print server", "bizhub", "aficio", "phaser",
}

var pontoKeywords = []string{
	"control id", "controlid", "henry", "dimep", "topdata", "nitgen",
	"thinner", "zkteco", "acesso", "inner rep", "bio point",
	"relógio de ponto", "relogio de ponto", "time clock", "attendance",
}

var switchKeywords = []string{
	"switch", "managed switch", "procurve", "catalyst", "tp-link managed",
	"netgear gs", "d-link dgs", "edgeswitch",
}

// ---------------------------------------------------------------------------
// RunMasterScan — ponto de entrada do modo MASTER
// ---------------------------------------------------------------------------

// RunMasterScan descobre dispositivos nas redes informadas e salva no banco.
// masterIP é o IP da máquina MASTER — usada para excluir o próprio agente dos resultados.
func RunMasterScan(db *sql.DB, empresaID, masterHostname, masterIP string, networks []string) {
	if len(networks) == 0 {
		log.Println("MASTER: nenhuma rede configurada para varredura")
		return
	}

	arpCache := getARPCache()
	log.Printf("MASTER: cache ARP com %d entradas", len(arpCache))

	for _, cidr := range networks {
		log.Printf("MASTER: varrendo rede %s", cidr)
		ips, err := hostsInCIDR(cidr)
		if err != nil {
			log.Printf("MASTER: CIDR inválido %s: %v", cidr, err)
			continue
		}
		log.Printf("MASTER: %d hosts a verificar em %s", len(ips), cidr)
		scanHosts(db, empresaID, ips, arpCache, masterHostname, masterIP)
	}
	log.Println("MASTER: varredura de rede concluída")
}

// ---------------------------------------------------------------------------
// Varredura concorrente de hosts
// ---------------------------------------------------------------------------

func scanHosts(db *sql.DB, empresaID string, ips []string, arpCache map[string]string, masterHostname, masterIP string) {
	// ── Fase 1: ping em todos os IPs em paralelo (descobre quem está vivo) ──
	log.Printf("MASTER: fase 1/2 — ping em %d hosts...", len(ips))

	type pingResult struct {
		ip    string
		alive bool
	}

	pingSem := make(chan struct{}, 100) // 100 pings simultâneos
	pingCh := make(chan pingResult, len(ips))
	var pingWg sync.WaitGroup

	for _, ip := range ips {
		pingWg.Add(1)
		go func(ip string) {
			defer pingWg.Done()
			pingSem <- struct{}{}
			defer func() { <-pingSem }()
			pingCh <- pingResult{ip: ip, alive: pingHost(ip)}
		}(ip)
	}
	go func() { pingWg.Wait(); close(pingCh) }()

	var aliveIPs []string
	for r := range pingCh {
		if r.alive {
			aliveIPs = append(aliveIPs, r.ip)
		}
	}
	log.Printf("MASTER: %d hosts ativos encontrados (de %d verificados)", len(aliveIPs), len(ips))

	// Relê o ARP cache APÓS os pings — o ping popula automaticamente o cache do SO
	freshARP := getARPCache()
	log.Printf("MASTER: ARP cache atualizado: %d entradas", len(freshARP))

	// ── Fase 2: port scan + enriquecimento só nos hosts vivos ──
	log.Printf("MASTER: fase 2/2 — port scan nos hosts ativos...")

	sem := make(chan struct{}, 50)
	results := make(chan *NetworkDevice, len(aliveIPs))
	var wg sync.WaitGroup

	for _, ip := range aliveIPs {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			dev := probeHost(ip, freshARP, masterHostname, masterIP)
			if dev != nil {
				results <- dev
			}
		}(ip)
	}

	go func() { wg.Wait(); close(results) }()

	// Coleta todos os dispositivos encontrados
	var found []*NetworkDevice
	for dev := range results {
		found = append(found, dev)
	}

	// Lookup do fabricante via macvendors — feito sequencialmente para respeitar rate limit
	log.Printf("MASTER: consultando fabricantes para %d dispositivos...", len(found))
	for _, dev := range found {
		if dev.MACAddress == "" {
			log.Printf("MASTER: %s sem MAC no ARP cache — fabricante desconhecido", dev.IPAddress)
		} else {
			dev.Manufacturer = lookupMACVendor(dev.MACAddress)
		}
		// Reclassifica com o fabricante agora disponível
		openPorts := splitPorts(dev.OpenPorts)
		if len(openPorts) > 0 {
			dev.DeviceType = classifyDevice(dev, openPorts)
		}
		dev.Name = buildDeviceName(dev)
	}

	// Salva no banco
	saved := 0
	for _, dev := range found {
		if err := UpsertNetworkDevice(db, empresaID, dev); err != nil {
			log.Printf("MASTER: erro ao salvar %s: %v", dev.IPAddress, err)
		} else {
			saved++
			log.Printf("MASTER: [%-8s] %-16s %-35s %-25s ports=%s",
				dev.DeviceType, dev.IPAddress, dev.Name, dev.Manufacturer, dev.OpenPorts)
		}
	}
	log.Printf("MASTER: %d dispositivos salvos no banco", saved)
}

// pingHost verifica se um host está ativo usando o comando ping do sistema.
// Funciona no Windows sem precisar de privilégios de administrador.
func pingHost(ip string) bool {
	// Windows: ping -n 1 -w 500 <ip>
	// Linux:   ping -c 1 -W 1 <ip>
	var cmd *exec.Cmd
	if isWindows() {
		cmd = exec.Command("ping", "-n", "1", "-w", "500", ip)
	} else {
		cmd = exec.Command("ping", "-c", "1", "-W", "1", ip)
	}
	err := cmd.Run()
	if err == nil {
		return true
	}

	// Fallback: tenta TCP nas portas mais comuns para detectar hosts que bloqueiam ping
	for _, port := range []int{80, 443, 445, 135, 22} {
		conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", ip, port), 300*time.Millisecond)
		if err == nil {
			conn.Close()
			return true
		}
	}
	return false
}

// isWindows detecta o SO em tempo de execução via variável de ambiente
func isWindows() bool {
	return os.Getenv("OS") == "Windows_NT"
}

// probeHost faz port scan e enriquecimento em um host já confirmado como ativo.
// Salva TODOS os hosts ativos — mesmo sem portas de interesse abertas (tipo "outro").
func probeHost(ip string, arpCache map[string]string, masterHostname, masterIP string) *NetworkDevice {
	// Pula o próprio IP do agente
	if ip == masterIP {
		return nil
	}
	// Pula gateways padrão — têm porta 515 aberta mas não são dispositivos gerenciáveis
	parts := strings.Split(ip, ".")
	if len(parts) == 4 && (parts[3] == "1" || parts[3] == "254") {
		return nil
	}

	dev := &NetworkDevice{
		IPAddress:    ip,
		Status:       "online",
		DiscoveredBy: masterHostname,
		DeviceType:   "outro", // default — pode ser sobrescrito abaixo
	}

	// MAC via ARP cache (relido após o ping para máxima cobertura)
	if mac, ok := arpCache[ip]; ok {
		dev.MACAddress = strings.ToUpper(mac)
	}

	// Fabricante via macvendors — resolvido fora das goroutines para respeitar rate limit
	// (preenchido em scanHosts após o port scan)

	// Hostname — tenta múltiplos protocolos em ordem de confiabilidade
	dev.Hostname = resolveHostname(ip)

	// Port scan nas portas de interesse
	openPorts := checkPorts(ip, scanPorts, 500*time.Millisecond)
	dev.OpenPorts = joinInts(openPorts)

	// HTTP apenas se alguma porta web estiver aberta
	for _, p := range openPorts {
		if p == 80 || p == 443 {
			httpInfo := fetchHTTPInfo(ip)
			if httpInfo != nil {
				dev.HTTPTitle = httpInfo.Title
				dev.Manufacturer = httpInfo.Server
			}
			break
		}
	}

	// Classifica apenas se houver portas relevantes
	if len(openPorts) > 0 {
		dev.DeviceType = classifyDevice(dev, openPorts)
	}

	dev.Name = buildDeviceName(dev)

	extra, _ := json.Marshal(map[string]interface{}{
		"open_ports": openPorts,
		"mac":        dev.MACAddress,
	})
	dev.ExtraInfo = string(extra)

	return dev
}

// ---------------------------------------------------------------------------
// Verificação de portas TCP
// ---------------------------------------------------------------------------

func checkPorts(ip string, ports []int, timeout time.Duration) []int {
	var open []int
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, port := range ports {
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			addr := fmt.Sprintf("%s:%d", ip, port)
			conn, err := net.DialTimeout("tcp", addr, timeout)
			if err == nil {
				conn.Close()
				mu.Lock()
				open = append(open, port)
				mu.Unlock()
			}
		}(port)
	}
	wg.Wait()
	return open
}

// ---------------------------------------------------------------------------
// Identificação HTTP
// ---------------------------------------------------------------------------

type HTTPInfo struct {
	Title  string
	Server string
}

var httpClient = &http.Client{
	Timeout: 3 * time.Second,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 2 {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// titleRe extrai o conteúdo da tag <title>
var titleRe = regexp.MustCompile(`(?i)<title[^>]*>(.*?)</title>`)

func fetchHTTPInfo(ip string) *HTTPInfo {
	for _, scheme := range []string{"http", "https"} {
		url := fmt.Sprintf("%s://%s/", scheme, ip)
		resp, err := httpClient.Get(url)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()

		info := &HTTPInfo{
			Server: resp.Header.Get("Server"),
		}
		if m := titleRe.FindSubmatch(body); len(m) > 1 {
			info.Title = strings.TrimSpace(string(m[1]))
		}
		return info
	}
	return nil
}

// ---------------------------------------------------------------------------
// Resolução de hostname — NetBIOS + mDNS + reverse DNS
// ---------------------------------------------------------------------------

// resolveHostname tenta descobrir o hostname de um IP usando três métodos:
//  1. NetBIOS Name Service (UDP 137) — Windows, impressoras, NAS
//  2. mDNS (UDP 5353)               — celulares, Macs, dispositivos modernos
//  3. Reverse DNS (PTR record)       — fallback, raramente funciona em LAN
func resolveHostname(ip string) string {
	// 1. NetBIOS — mais rápido para dispositivos Windows e impressoras
	if name := netbiosLookup(ip); name != "" {
		return name
	}
	// 2. mDNS — celulares Android/iOS, Macs, smart TVs
	if name := mdnsLookup(ip); name != "" {
		return name
	}
	// 3. Reverse DNS — fallback (quase nunca retorna em redes domésticas/pequenas empresas)
	if names, err := net.LookupAddr(ip); err == nil && len(names) > 0 {
		return strings.TrimSuffix(names[0], ".")
	}
	return ""
}

// netbiosLookup envia um pacote NetBIOS Name Query (RFC 1002) e lê a resposta.
// Funciona sem privilégios de administrador no Windows.
func netbiosLookup(ip string) string {
	conn, err := net.DialTimeout("udp", ip+":137", 1*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()

	// Pacote NetBIOS Node Status Request
	query := []byte{
		0xA2, 0x48, // Transaction ID (arbitrário)
		0x00, 0x00, // Flags: query
		0x00, 0x01, // Questions: 1
		0x00, 0x00, // Answer RRs: 0
		0x00, 0x00, // Authority RRs: 0
		0x00, 0x00, // Additional RRs: 0
		// Name: "*" encoded (CKAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA)
		0x20,
		0x43, 0x4B, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41, 0x41,
		0x00,       // End of name
		0x00, 0x21, // Type: NBSTAT
		0x00, 0x01, // Class: IN
	}

	conn.SetDeadline(time.Now().Add(1 * time.Second))
	if _, err := conn.Write(query); err != nil {
		return ""
	}

	buf := make([]byte, 1024)
	n, err := conn.Read(buf)
	if err != nil || n < 57 {
		return ""
	}

	// O número de nomes começa no byte 56
	numNames := int(buf[56])
	if numNames == 0 || n < 57+numNames*18 {
		return ""
	}

	// Cada entrada tem 15 bytes de nome + 1 byte de tipo + 2 bytes de flags
	for i := 0; i < numNames; i++ {
		offset := 57 + i*18
		if offset+16 > n {
			break
		}
		nameBytes := buf[offset : offset+15]
		nameType := buf[offset+15]

		// Tipo 0x00 = nome da estação de trabalho (o hostname)
		if nameType == 0x00 {
			name := strings.TrimRight(string(nameBytes), " \x00")
			if name != "" && name != "*" {
				return name
			}
		}
	}
	return ""
}

// mdnsLookup consulta mDNS (multicast DNS) para obter o .local name de um dispositivo.
// Envia uma query A para <último-octeto>.local e escuta a resposta unicast.
func mdnsLookup(ip string) string {
	// Monta o nome mDNS reverso: 192.168.1.5 → 5.1.168.192.in-addr.arpa
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return ""
	}
	reversed := parts[3] + "." + parts[2] + "." + parts[1] + "." + parts[0] + ".in-addr.arpa."

	conn, err := net.DialTimeout("udp", ip+":5353", 500*time.Millisecond)
	if err != nil {
		return ""
	}
	defer conn.Close()

	// Monta query DNS PTR mínima
	query := buildDNSQuery(reversed, 0x000C) // 0x000C = PTR
	conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
	if _, err := conn.Write(query); err != nil {
		return ""
	}

	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil || n < 12 {
		return ""
	}

	// Tenta extrair o nome da resposta de forma simples
	// Procura por strings legíveis terminadas em ".local"
	resp := string(buf[:n])
	if idx := strings.Index(resp, ".local"); idx > 0 {
		start := idx
		for start > 0 && buf[start-1] >= 0x20 && buf[start-1] < 0x7F {
			start--
		}
		name := strings.TrimSpace(resp[start : idx+6])
		name = strings.Trim(name, ".\x00 ")
		if len(name) > 2 {
			return name
		}
	}
	return ""
}

// buildDNSQuery monta um pacote DNS query mínimo
func buildDNSQuery(name string, qtype uint16) []byte {
	buf := []byte{
		0x00, 0x00, // ID
		0x00, 0x00, // Flags: standard query
		0x00, 0x01, // Questions: 1
		0x00, 0x00, // Answer RRs
		0x00, 0x00, // Authority RRs
		0x00, 0x00, // Additional RRs
	}

	// Encode name: split by "." and prefix each part with its length
	for _, part := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		buf = append(buf, byte(len(part)))
		buf = append(buf, []byte(part)...)
	}
	buf = append(buf, 0x00) // End of name

	buf = append(buf, byte(qtype>>8), byte(qtype)) // Type
	buf = append(buf, 0x00, 0x01)                  // Class: IN

	return buf
}

// macVendorCache evita chamadas repetidas à API para o mesmo OUI
var (
	macVendorCache   = make(map[string]string)
	macVendorCacheMu sync.Mutex
	// macVendorTicker limita chamadas à API gratuita a 1 a cada 5 segundos
	macVendorTicker = time.NewTicker(5 * time.Second)
)

var macVendorClient = &http.Client{Timeout: 5 * time.Second}

// lookupMACVendor consulta a API macvendors.com e retorna o fabricante pelo MAC.
// Resultados são cacheados em memória por OUI durante a execução.
// Rate limit gratuito: ~1 req/seg — controlado pelo ticker global.
func lookupMACVendor(mac string) string {
	if mac == "" {
		return ""
	}

	// Chave de cache = OUI (AA:BB:CC)
	oui := strings.ToUpper(mac)
	if len(oui) >= 8 {
		oui = oui[:8]
	}

	macVendorCacheMu.Lock()
	if cached, ok := macVendorCache[oui]; ok {
		macVendorCacheMu.Unlock()
		return cached
	}
	macVendorCacheMu.Unlock()

	// Aguarda o próximo tick antes de chamar a API
	<-macVendorTicker.C

	url := "https://api.macvendors.com/" + oui
	resp, err := macVendorClient.Get(url)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode == 429 {
		log.Printf("MASTER: macvendors rate limit — aguardando 2s")
		time.Sleep(2 * time.Second)
		macVendorCacheMu.Lock()
		macVendorCache[oui] = ""
		macVendorCacheMu.Unlock()
		return ""
	}
	if resp.StatusCode != 200 {
		macVendorCacheMu.Lock()
		macVendorCache[oui] = ""
		macVendorCacheMu.Unlock()
		return ""
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	if err != nil {
		return ""
	}
	vendor := strings.TrimSpace(string(body))
	log.Printf("MASTER: macvendors %s → %s", oui, vendor)

	macVendorCacheMu.Lock()
	macVendorCache[oui] = vendor
	macVendorCacheMu.Unlock()

	return vendor
}

// ---------------------------------------------------------------------------
// Classificação de dispositivo
// ---------------------------------------------------------------------------

func classifyDevice(dev *NetworkDevice, openPorts []int) string {
	title := strings.ToLower(dev.HTTPTitle)
	server := strings.ToLower(dev.Manufacturer)

	// Relógio de ponto
	for _, kw := range pontoKeywords {
		if strings.Contains(title, kw) || strings.Contains(server, kw) {
			return "ponto"
		}
	}
	// Verificação por porta específica de ponto
	for _, p := range openPorts {
		if p == 9400 || p == 4370 || p == 7788 {
			return "ponto"
		}
	}

	// Impressora
	for _, kw := range printerKeywords {
		if strings.Contains(title, kw) || strings.Contains(server, kw) {
			return "printer"
		}
	}
	for _, p := range openPorts {
		if p == 9100 || p == 631 || p == 515 {
			return "printer"
		}
	}

	// Switch
	for _, kw := range switchKeywords {
		if strings.Contains(title, kw) || strings.Contains(server, kw) {
			return "switch"
		}
	}

	return "outro"
}

func buildDeviceName(dev *NetworkDevice) string {
	if dev.Hostname != "" {
		return dev.Hostname
	}
	if dev.HTTPTitle != "" && len(dev.HTTPTitle) < 60 {
		return dev.HTTPTitle
	}
	return dev.IPAddress
}

// ---------------------------------------------------------------------------
// Cache ARP — obtém MAC addresses dos dispositivos na mesma rede
// ---------------------------------------------------------------------------

// getARPCache lê o cache ARP do sistema operacional.
// No Windows: `arp -a`; no Linux: mesmo comando.
func getARPCache() map[string]string {
	result := make(map[string]string)

	out, err := exec.Command("arp", "-a").Output()
	if err != nil {
		return result
	}

	// Padrão: "  192.168.1.1          aa-bb-cc-dd-ee-ff     dinâmico"
	// ou:     "  192.168.1.1          aa:bb:cc:dd:ee:ff     C"
	reIP := regexp.MustCompile(`(\d{1,3}(?:\.\d{1,3}){3})`)
	reMAC := regexp.MustCompile(`([0-9a-fA-F]{2}[:\-][0-9a-fA-F]{2}[:\-][0-9a-fA-F]{2}[:\-][0-9a-fA-F]{2}[:\-][0-9a-fA-F]{2}[:\-][0-9a-fA-F]{2})`)

	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := scanner.Text()
		ips := reIP.FindString(line)
		macs := reMAC.FindString(line)
		if ips != "" && macs != "" {
			// Normaliza separador para ":"
			mac := strings.ReplaceAll(macs, "-", ":")
			result[ips] = mac
		}
	}
	return result
}

// ---------------------------------------------------------------------------
// Utilitários CIDR
// ---------------------------------------------------------------------------

// hostsInCIDR retorna todos os IPs utilizáveis de um CIDR (excl. rede e broadcast)
func hostsInCIDR(cidr string) ([]string, error) {
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil, err
	}

	var ips []string
	// Converte IP da rede para uint32 para iteração
	ip := ipNet.IP.To4()
	if ip == nil {
		return nil, fmt.Errorf("somente IPv4 suportado")
	}
	start := binary.BigEndian.Uint32(ip)

	mask := ipNet.Mask
	ones, bits := mask.Size()
	count := uint32(1) << uint(bits-ones)

	for i := uint32(1); i < count-1; i++ { // pula .0 e .255
		ipInt := start + i
		ipAddr := make(net.IP, 4)
		binary.BigEndian.PutUint32(ipAddr, ipInt)
		ips = append(ips, ipAddr.String())
	}
	return ips, nil
}

func joinInts(ints []int) string {
	parts := make([]string, len(ints))
	for i, v := range ints {
		parts[i] = fmt.Sprintf("%d", v)
	}
	return strings.Join(parts, ",")
}

// splitPorts converte a string "80,443,9100" de volta para []int
func splitPorts(s string) []int {
	if s == "" {
		return nil
	}
	var result []int
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		var n int
		fmt.Sscanf(p, "%d", &n)
		if n > 0 {
			result = append(result, n)
		}
	}
	return result
}
