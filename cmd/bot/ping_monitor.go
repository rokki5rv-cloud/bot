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

type MonitorConfig struct {
	Enabled  bool `json:"enabled"`
	Interval int  `json:"interval_hours"` // 1, 2, 6, 12, 24
}

type PingState struct {
	Failures map[string]int    `json:"failures"`
	LastPing map[string]int64  `json:"last_ping"`
	Latency  map[string]int    `json:"latency_ms"`
}

var (
	monitorConfig     MonitorConfig
	monitorConfigFile = "/etc/xui-bot/monitor.json"
	monitorStop       chan struct{}
	outboundPorts     = make(map[string]int) // IP -> port
	pingState         PingState
	pingStateFile     = "/etc/xui-bot/ping_state.json"
	pingInterval      = 1 * time.Hour
	alertThreshold    = 1
	tcpTimeout        = 3 * time.Second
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


func escapeHTML(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	return s
}

// colorPing — выделить failed красным (🔴 + bold)
func colorPing(s string) string {
	if strings.Contains(s, "failed") {
		return "🔴 <b>" + escapeHTML(s) + "</b>"
	}
	return escapeHTML(s)
}


func loadMonitorConfig() {
	data, err := os.ReadFile(monitorConfigFile)
	if err != nil {
		// По умолчанию: включено, 1 час
		monitorConfig = MonitorConfig{Enabled: true, Interval: 1}
		return
	}
	json.Unmarshal(data, &monitorConfig)
	if monitorConfig.Interval == 0 {
		monitorConfig.Interval = 1
	}
	log.Printf("📡 Мониторинг: enabled=%v, interval=%dh", monitorConfig.Enabled, monitorConfig.Interval)
}

func saveMonitorConfig() {
	data, _ := json.MarshalIndent(monitorConfig, "", "  ")
	os.WriteFile(monitorConfigFile, data, 0644)
}

func GetMonitorStatus() string {
	if monitorConfig.Enabled {
		return fmt.Sprintf("✅ Включён (каждые %d ч)", monitorConfig.Interval)
	}
	return "❌ Отключён"
}

func SetMonitorEnabled(enabled bool) {
	monitorConfig.Enabled = enabled
	saveMonitorConfig()
	// Перезапустить мониторинг
	if monitorStop != nil {
		close(monitorStop)
		monitorStop = nil
	}
	if enabled {
		startPingMonitor(nil) // перезапуск
	}
}

func SetMonitorInterval(hours int) {
	if hours < 1 || hours > 24 {
		return
	}
	monitorConfig.Interval = hours
	saveMonitorConfig()
	// Перезапустить с новым интервалом
	if monitorStop != nil {
		close(monitorStop)
		monitorStop = nil
	}
	if monitorConfig.Enabled {
		startPingMonitor(nil)
	}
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
	// Читать config.json каждый раз — порты могут меняться
	port := getPortByIP(ip)
	if port == 0 {
		// Fallback: кэш из loadOutboundPorts
		port = outboundPorts[ip]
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

// getPortByIP читает config.json и ищет порт по IP
func getPortByIP(ip string) int {
	data, err := os.ReadFile("/usr/local/x-ui/bin/config.json")
	if err != nil {
		return 0
	}
	var cfg struct {
		Outbounds []struct {
			Protocol string `json:"protocol"`
			Settings struct {
				Address string `json:"address"`
				Port    int    `json:"port"`
			} `json:"settings"`
		} `json:"outbounds"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return 0
	}
	for _, ob := range cfg.Outbounds {
		if (ob.Protocol == "vless" || ob.Protocol == "vmess" || ob.Protocol == "trojan") && ob.Settings.Address == ip {
			return ob.Settings.Port
		}
	}
	return 0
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
	outbounds := getOutboundsList()
	for _, ob := range outbounds {
		ms, err := tcpDialLatency(ob.Address, ob.Port)
		now := time.Now().Unix()
		if err != nil {
			pingState.Failures[ob.Tag]++
			// алерт ровно один раз при достижении порога (без спама каждый час)
			if pingState.Failures[ob.Tag] == alertThreshold {
				alerts = append(alerts, fmt.Sprintf("🔴 <b>%s</b> (%s:%d) — недоступен: %s",
					ob.Tag, ob.Address, ob.Port, escapeHTML(err.Error())))
			}
		} else {
			if pingState.Failures[ob.Tag] > 0 {
				alerts = append(alerts, fmt.Sprintf("✅ <b>%s</b> (%s:%d) — восстановлен (TCP %d мс)",
					ob.Tag, ob.Address, ob.Port, ms))
			}
			pingState.Failures[ob.Tag] = 0
			pingState.LastPing[ob.Tag] = now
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
