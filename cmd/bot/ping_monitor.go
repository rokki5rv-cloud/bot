package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type PingState struct {
	Failures map[string]int `json:"failures"` // tag -> consecutive failures
	LastPing map[string]int64 `json:"last_ping"` // tag -> timestamp
}

var (
	pingState     PingState
	pingStateFile = "/etc/xui-bot/ping_state.json"
	pingInterval  = 3 * time.Hour
	alertThreshold = 3
)

func loadPingState() {
	data, err := os.ReadFile(pingStateFile)
	if err != nil {
		pingState = PingState{
			Failures: make(map[string]int),
			LastPing: make(map[string]int64),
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
}

func savePingState() {
	data, _ := json.MarshalIndent(pingState, "", "  ")
	os.WriteFile(pingStateFile, data, 0644)
}

func pingHostMonitor(ip string) (int, error) {
	if ip == "" {
		return 0, fmt.Errorf("empty IP")
	}
	cmd := exec.Command("ping", "-c", "3", "-W", "2", ip)
	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "time=") {
			parts := strings.Split(line, "time=")
			if len(parts) > 1 {
				timeStr := strings.Split(parts[1], " ")[0]
				var ms int
				fmt.Sscanf(timeStr, "%d", &ms)
				return ms, nil
			}
		}
	}
	return 0, fmt.Errorf("no ping data")
}

func startPingMonitor(cfg *Config) {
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
		ms, err := pingHostMonitor(ip)
		now := time.Now().Unix()
		
		if err != nil {
			pingState.Failures[tag]++
			if pingState.Failures[tag] >= alertThreshold {
				alerts = append(alerts, fmt.Sprintf("❌ %s (%s) — не отвечает %d проверок подряд", tag, ip, pingState.Failures[tag]))
			}
		} else {
			if pingState.Failures[tag] > 0 {
				alerts = append(alerts, fmt.Sprintf("✅ %s (%s) — восстановлен (пинг %d мс)", tag, ip, ms))
			}
			pingState.Failures[tag] = 0
			pingState.LastPing[tag] = now
		}
	}
	
	savePingState()
	
	// Отправить алерты
	if len(alerts) > 0 {
		sendPingAlerts(alerts, cfg)
	}
}

func sendPingAlerts(alerts []string, cfg *Config) {
	text := "🔔 <b>Мониторинг серверов</b>\n\n"
	text += strings.Join(alerts, "\n")
	
	for _, adminID := range cfg.AdminIDs {
		msg := tgbotapi.NewMessage(adminID, text)
		msg.ParseMode = "HTML"
		botAPI.Send(msg)
	}
}
