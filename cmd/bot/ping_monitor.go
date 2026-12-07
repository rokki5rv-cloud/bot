package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type PingState struct {
	Failures map[string]int    `json:"failures"`
	LastPing map[string]int64  `json:"last_ping"`
	Latency  map[string]int    `json:"latency_ms"`
}

var (
	outboundPorts = make(map[string]int) // IP -> port
	pingState      PingState
	pingStateFile  = "/etc/xui-bot/ping_state.json"
	pingInterval   = 3 * time.Hour
	alertThreshold = 3
	tcpTimeout     = 3 * time.Second
)


// loadOutboundPorts парсит /usr/local/x-ui/bin/config.json и строит карту IP->port
func loadOutboundPorts() {
	configPath := "/usr/local/x-ui/bin/config.json"
	data, err := os.ReadFile(configPath)
	if err != nil {
		log.Printf("⚠️ Не удалось прочитать %s: %v", configPath, err)
		return
	}
	var cfg struct {
		Outbounds []struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
			Settings struct {
				Address string `json:"address"`
				Port    int    `json:"port"`
			} `json:"settings"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("⚠️ Не удалось парсить config.json: %v", err)
		return
	}
	for _, ob := range cfg.Outbounds {
		if ob.Protocol == "vless" && ob.Settings.Address != "" {
			outboundPorts[ob.Settings.Address] = ob.Settings.Port
			log.Printf("🌐 Outbound %s: %s:%d", ob.Tag, ob.Settings.Address, ob.Settings.Port)
		}
	}
}


// OutboundInfo — данные outbound'а из config.json
type OutboundInfo struct {
	Tag      string
	Address  string
	Port     int
	Protocol string
}

// getOutboundsList читает outbounds из config.json (vless/vmess/trojan с address)
func getOutboundsList() []OutboundInfo {
	data, err := os.ReadFile("/usr/local/x-ui/bin/config.json")
	if err != nil {
		return nil
	}
	var cfg struct {
		Outbounds []struct {
			Tag      string `json:"tag"`
			Protocol string `json:"protocol"`
			Settings struct {
				Address string `json:"address"`
				Port    int    `json:"port"`
			} `json:"settings"`
		} `json:"outbounds"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return nil
	}
	var res []OutboundInfo
	for _, ob := range cfg.Outbounds {
		if (ob.Protocol == "vless" || ob.Protocol == "vmess" || ob.Protocol == "trojan") && ob.Settings.Address != "" {
			res = append(res, OutboundInfo{ob.Tag, ob.Settings.Address, ob.Settings.Port, ob.Protocol})
		}
	}
	return res
}

func loadPingState() {
	data, err := os.ReadFile(pingStateFile)
	if err != nil {
		pingState = PingState{
			Failures: make(map[string]int),
			LastPing: make(map[string]int64),
			Latency:  make(map[string]int),
		}
		return
	}
	json.Unmarshal(data, &pingState)
	if pingState.Failures == nil {
		pingState.Failures = make(map[string]int)
	}
	if pingState.LastPing == nil {
		pingState.LastPing = make(map[string]int64)
	}
	if pingState.Latency == nil {
		pingState.Latency = make(map[string]int)
	}
}

func savePingState() {
	data, _ := json.MarshalIndent(pingState, "", "  ")
	os.WriteFile(pingStateFile, data, 0644)
}

// TCP dial-only probe — как кнопка "TCP" в панели x-ui
func tcpDialLatency(ip string, port int) (int, error) {
	if ip == "" {
		return 0, fmt.Errorf("empty IP")
	}
	addr := fmt.Sprintf("%s:%d", ip, port)
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, tcpTimeout)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	return int(time.Since(start).Milliseconds()), nil
}

// Получить порт inbound'а из БД
func getInboundPort(tag string) int {
	var port int
	err := db.QueryRow("SELECT port FROM inbounds WHERE tag=?", tag).Scan(&port)
	if err != nil {
		return 0
	}
	return port
}

// Fallback: ICMP ping (если порт неизвестен)
func icmpPingLatency(ip string) (int, error) {
	if ip == "" {
		return 0, fmt.Errorf("empty IP")
	}
	conn, err := net.DialTimeout("udp", ip+":0", tcpTimeout)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	return 0, fmt.Errorf("icmp not implemented")
}

// tcpLatencyStr — TCP dial по inbound-порту (как кнопка TCP в панели x-ui).
// Возвращает строку в том же формате что pingHost, чтобы вёрстка меню не поехала.
func tcpLatencyStr(tag, ip string) string {
	if ip == "" {
		return "⏱ n/a"
	}
	// Искать порт в outbounds по IP
	port, ok := outboundPorts[ip]
	if !ok {
		// Fallback: искать по inbound tag
		port = getInboundPort(tag)
	}
	if port == 0 {
		return "⏱ n/a"
	}
	ms, err := tcpDialLatency(ip, port)
	if err != nil {
		return fmt.Sprintf("⏱ failed (%s)", err.Error())
	}
	return fmt.Sprintf("⏱ %d мс", ms)
}

func startPingMonitor(cfg *Config) {
	loadOutboundPorts()
	loadPingState()
	go func() {
		for {
			checkAllServers(cfg)
			time.Sleep(pingInterval)
		}
	}()
}

func checkAllServers(cfg *Config) {
	var alerts []string

	for tag, ip := range cfg.ServerIPs {
		port := getInboundPort(tag)
		if port == 0 {
			// Порт не найден — пропускаем
			continue
		}

		ms, err := tcpDialLatency(ip, port)
		now := time.Now().Unix()

		if err != nil {
			pingState.Failures[tag]++
			pingState.Latency[tag] = 0
			if pingState.Failures[tag] >= alertThreshold {
				alerts = append(alerts, fmt.Sprintf("❌ %s (%s:%d) — TCP порт не отвечает %d проверок подряд", tag, ip, port, pingState.Failures[tag]))
			}
		} else {
			if pingState.Failures[tag] > 0 {
				alerts = append(alerts, fmt.Sprintf("✅ %s (%s:%d) — восстановлен (TCP %d мс)", tag, ip, port, ms))
			}
			pingState.Failures[tag] = 0
			pingState.LastPing[tag] = now
			pingState.Latency[tag] = ms
		}
	}

	savePingState()

	if len(alerts) > 0 {
		sendPingAlerts(alerts, cfg)
	}
}

func sendPingAlerts(alerts []string, cfg *Config) {
	text := "🔔 <b>Мониторинг серверов (TCP)</b>\n\n"
	text += strings.Join(alerts, "\n")

	for _, adminID := range cfg.AdminIDs {
		msg := tgbotapi.NewMessage(adminID, text)
		msg.ParseMode = "HTML"
		botAPI.Send(msg)
	}
}

// Экспортируемая функция для showOutbounds
func getServerLatency(tag string, ip string) (int, bool) {
	port := getInboundPort(tag)
	if port == 0 || ip == "" {
		return 0, false
	}
	ms, err := tcpDialLatency(ip, port)
	if err != nil {
		return 0, false
	}
	return ms, true
}
