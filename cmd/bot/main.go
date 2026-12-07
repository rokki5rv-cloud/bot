package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	BotToken string  `yaml:"bot_token"`
	AdminIDs []int64 `yaml:"admin_ids"`
	Database struct {
		Type   string `yaml:"type"`
		Sqlite struct {
			Path string `yaml:"path"`
		} `yaml:"sqlite"`
	} `yaml:"database"`
	Xray struct {
		RestartCommand string `yaml:"restart_command"`
	} `yaml:"xray"`
	Server struct {
		Host    string `yaml:"host"`
		Version string `yaml:"panel_version"`
	} `yaml:"server"`
	ServerIPs map[string]string `yaml:"server_ips"`
}

type ClientInfo struct {
	Email      string
	UUID       string
	Enable     bool
	ExpiryTime int64
	TotalGB    int64
	Up         int64
	Down       int64
	Inbound    string
	LastOnline int64
	LimitIP    int
}

type cpuStat struct {
	total uint64
	idle  uint64
}

var (
	db        *sql.DB
	botAPI    *tgbotapi.BotAPI
	mskLoc    *time.Location
	adminIDs  []int64
	userState = make(map[int64]string)
)

// ═══════════════════════════════════════
//  УТИЛИТЫ
// ═══════════════════════════════════════

func loadConfig() *Config {
	path := os.Getenv("XUI_BOT_CONFIG")
	if path == "" {
		path = "config.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("Config: %v", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		log.Fatalf("YAML: %v", err)
	}
	return &cfg
}

func isAdmin(id int64) bool {
	for _, i := range adminIDs {
		if i == id {
			return true
		}
	}
	return false
}

func FormatBytes(b int64) string {
	const KB, MB, GB, TB = 1024, 1024*1024, 1024*1024*1024, 1024*1024*1024*1024
	switch {
	case b >= TB:
		return fmt.Sprintf("%.2fTB", float64(b)/TB)
	case b >= GB:
		return fmt.Sprintf("%.2fGB", float64(b)/GB)
	case b >= MB:
		return fmt.Sprintf("%.2fMB", float64(b)/MB)
	case b >= KB:
		return fmt.Sprintf("%.2fKB", float64(b)/KB)
	default:
		return fmt.Sprintf("%dB", b)
	}
}

func formatUptime(secs int64) string {
	d := secs / 86400
	h := (secs % 86400) / 3600
	m := (secs % 3600) / 60
	if d > 0 {
		return fmt.Sprintf("%dд %dч %dм", d, h, m)
	}
	if h > 0 {
		return fmt.Sprintf("%dч %dм", h, m)
	}
	return fmt.Sprintf("%dм", m)
}


func pingHost(ip string) string {
	if ip == "" {
		return "⏱ n/a"
	}
	cmd := exec.Command("ping", "-c", "1", "-W", "2", ip)
	out, err := cmd.Output()
	if err != nil {
		return "⏱ timeout"
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "time=") {
			parts := strings.Split(line, "time=")
			if len(parts) > 1 {
				timePart := strings.Split(parts[1], " ")[0]
				return fmt.Sprintf("⏱ %s мс", timePart)
			}
		}
	}
	return "⏱ ?"
}

func saveServerIPs(cfg *Config) error {
	path := os.Getenv("XUI_BOT_CONFIG")
	if path == "" {
		path = "config.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var raw map[string]interface{}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}
	ips := make(map[string]interface{})
	for k, v := range cfg.ServerIPs {
		ips[k] = v
	}
	raw["server_ips"] = ips
	newData, err := yaml.Marshal(raw)
	if err != nil {
		return err
	}
	return os.WriteFile(path, newData, 0644)
}

func isValidIPv4(ip string) bool {
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		n := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			n = n*10 + int(c-'0')
		}
		if n > 255 {
			return false
		}
	}
	return true
}

func progressBar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 1 {
		pct = 1
	}
	filled := int(pct * float64(width))
	empty := width - filled
	bar := strings.Repeat("█", filled) + strings.Repeat("░", empty)
	return fmt.Sprintf("%s %d%%", bar, int(pct*100))
}

func answerCallback(cb *tgbotapi.CallbackQuery, text string) {
	config := tgbotapi.NewCallback(cb.ID, text)
	botAPI.Send(config)
}

func restartXraySilent() {
	go func() {
		cmd := exec.Command("systemctl", "restart", "x-ui")
		if err := cmd.Run(); err != nil {
			log.Printf("Xray restart error: %v", err)
		}
	}()
}

func readCPU() cpuStat {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuStat{}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "cpu ") {
			fields := strings.Fields(line)
			var user, nice, system, idle, iowait, irq, softirq, steal uint64
			fmt.Sscanf(fields[1], "%d", &user)
			fmt.Sscanf(fields[2], "%d", &nice)
			fmt.Sscanf(fields[3], "%d", &system)
			fmt.Sscanf(fields[4], "%d", &idle)
			fmt.Sscanf(fields[5], "%d", &iowait)
			fmt.Sscanf(fields[6], "%d", &irq)
			fmt.Sscanf(fields[7], "%d", &softirq)
			fmt.Sscanf(fields[8], "%d", &steal)
			total := user + nice + system + idle + iowait + irq + softirq + steal
			return cpuStat{total: total, idle: idle + iowait}
		}
	}
	return cpuStat{}
}

func calcCPU(s1, s2 cpuStat) float64 {
	totalDiff := float64(s2.total - s1.total)
	idleDiff := float64(s2.idle - s1.idle)
	if totalDiff == 0 {
		return 0
	}
	return (1 - idleDiff/totalDiff) * 100
}

func readRAM() float64 {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	var total, available uint64
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d", &total)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			fmt.Sscanf(line, "MemAvailable: %d", &available)
		}
	}
	if total == 0 {
		return 0
	}
	return (1 - float64(available)/float64(total)) * 100
}

func readUptime() int64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	var uptime float64
	fmt.Sscanf(string(data), "%f", &uptime)
	return int64(uptime)
}

func cancelKeyboard() *tgbotapi.InlineKeyboardMarkup {
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("❌ Отмена", "cancel_input"),
		),
	)
	return &kb
}

func backKeyboard() *tgbotapi.InlineKeyboardMarkup {
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back"),
		),
	)
	return &kb
}

func mainKeyboard() *tgbotapi.InlineKeyboardMarkup {
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🖥 Сервер", "srv"),
			tgbotapi.NewInlineKeyboardButtonData("👥 Клиенты", "cli"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🚦 Трафик", "traf"),
			tgbotapi.NewInlineKeyboardButtonData("🌐 Outbounds", "outbounds"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔍 Поиск", "search_email"),
			tgbotapi.NewInlineKeyboardButtonData("🔌 Активные", "active"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⚙️ Обслуживание", "serv"),
			tgbotapi.NewInlineKeyboardButtonData("⚙️ Настройки", "settings"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📡 Мониторинг", "monitor"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", "upd"),
		),
	)
	return &kb
}

func clientKeyboard(email string) *tgbotapi.InlineKeyboardMarkup {
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", "client:"+email),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📊 Сбросить трафик", "reset_traffic"),
			tgbotapi.NewInlineKeyboardButtonData("📦 Лимит трафика", "limit_traffic"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📅 Изменить дату", "reset_date"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📋 IP список", "ip_list"),
			tgbotapi.NewInlineKeyboardButtonData("🔢 Лимит IP", "limit_ip"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔗 Ссылки", "links"),
			tgbotapi.NewInlineKeyboardButtonData("📱 QR код", "qr"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⚡ Вкл./Выкл.", "toggle_client"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back"),
		),
	)
	return &kb
}

// ═══════════════════════════════════════
//  MAIN
// ═══════════════════════════════════════

func main() {
	cfg := loadConfig()
	adminIDs = cfg.AdminIDs

	var err error
	db, err = sql.Open("sqlite3", cfg.Database.Sqlite.Path)
	if err != nil {
		log.Fatalf("DB: %v", err)
	}
	if err := db.Ping(); err != nil {
		log.Fatalf("DB ping: %v", err)
	}
	log.Printf("DB: %s", cfg.Database.Sqlite.Path)

	botAPI, err = tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil {
		log.Fatalf("Bot: %v", err)
	}
	log.Printf("Authorized: %s", botAPI.Self.UserName)

	// Загрузить часовой пояс MSK
	var locErr error
	mskLoc, locErr = time.LoadLocation("Europe/Moscow")
	if locErr != nil {
		log.Printf("⚠️ Не удалось загрузить Europe/Moscow, используем UTC")
		mskLoc = time.UTC
	} else {
		log.Printf("🕐 Часовой пояс: Europe/Moscow (UTC+3)")
	}

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	// Start ping monitor (every 3h, alerts after 3 failures)
	startPingMonitor(cfg)
	updates := botAPI.GetUpdatesChan(u)

	for update := range updates {
		if update.CallbackQuery != nil {
			handleCallback(update.CallbackQuery, cfg)
			continue
		}
		if update.Message != nil {
			if !isAdmin(update.Message.From.ID) {
				botAPI.Send(tgbotapi.NewMessage(update.Message.Chat.ID, "❌ Нет доступа"))
				continue
			}
			if update.Message.IsCommand() {
				handleCommand(update.Message, cfg)
			} else if update.Message.Text != "" {
				handleTextInput(update.Message, cfg)
			}
		}
	}
}

// ═══════════════════════════════════════
//  COMMANDS
// ═══════════════════════════════════════

func handleCommand(m *tgbotapi.Message, cfg *Config) {
	switch m.Command() {
	case "start", "help":
		showMain(m.Chat.ID, cfg)
	case "search":
		args := m.CommandArguments()
		if args == "" {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "⚠️ Использование: /search <email>"))
			return
		}
		client, err := getClientByEmail(args)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Клиент не найден"))
			return
		}
		showClientInfo(m.Chat.ID, 0, client, cfg)
	case "status":
		uptime := readUptime()
		adminID := int64(0)
		if len(adminIDs) > 0 {
			adminID = adminIDs[0]
		}
		text := fmt.Sprintf(
			"🤖 <b>Статус бота</b>\n\n"+
				"✅ Работает\n"+
				"⏱ Uptime сервера: %s\n"+
				"👤 Admin ID: <code>%d</code>\n"+
				"🖥 Хост: %s\n"+
				"📡 Версия X-UI: %s",
			formatUptime(uptime), adminID, cfg.Server.Host, cfg.Server.Version)
		msg := tgbotapi.NewMessage(m.Chat.ID, text)
		msg.ParseMode = "HTML"
		botAPI.Send(msg)
	case "outbounds":
		showOutbounds(m.Chat.ID, 0, cfg)
	case "active":
		showActiveConnections(m.Chat.ID, 0)
	case "nodes":
		showNodeStats(m.Chat.ID, 0)
	case "monitor":
		// /monitor, /monitor on, /monitor off, /monitor interval 2
		parts := strings.Fields(m.Text)
		if len(parts) == 1 {
			// Просто статус
			text := fmt.Sprintf("📡 <b>Мониторинг серверов</b>\n\n%s", GetMonitorStatus())
			msg := tgbotapi.NewMessage(m.Chat.ID, text)
			msg.ParseMode = "HTML"
			// Кнопки управления
			msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
				tgbotapi.NewInlineKeyboardRow(
					tgbotapi.NewInlineKeyboardButtonData("✅ Включить", "monitor_on"),
					tgbotapi.NewInlineKeyboardButtonData("❌ Отключить", "monitor_off"),
				),
				tgbotapi.NewInlineKeyboardRow(
					tgbotapi.NewInlineKeyboardButtonData("1ч", "monitor_1h"),
					tgbotapi.NewInlineKeyboardButtonData("2ч", "monitor_2h"),
					tgbotapi.NewInlineKeyboardButtonData("6ч", "monitor_6h"),
					tgbotapi.NewInlineKeyboardButtonData("12ч", "monitor_12h"),
				),
			)
			botAPI.Send(msg)
		} else if len(parts) == 2 {
			cmd := strings.ToLower(parts[1])
			if cmd == "on" {
				SetMonitorEnabled(true)
				botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "✅ Мониторинг включён"))
			} else if cmd == "off" {
				SetMonitorEnabled(false)
				botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Мониторинг отключён"))
			} else if strings.HasPrefix(cmd, "interval") {
				// /monitor interval 2
				botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Используйте: /monitor interval <часы>"))
			}
		} else if len(parts) == 3 && strings.ToLower(parts[1]) == "interval" {
			hours := 0
			fmt.Sscanf(parts[2], "%d", &hours)
			if hours >= 1 && hours <= 24 {
				SetMonitorInterval(hours)
				botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Интервал изменён на %d ч", hours)))
			} else {
				botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Интервал должен быть от 1 до 24 часов"))
			}
		}

	case "ping":
		start := time.Now()
		err := db.Ping()
		elapsed := time.Since(start)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Ошибка БД: "+err.Error()))
			return
		}
		text := fmt.Sprintf(
			"🏓 <b>Pong!</b>\n\n"+
				"⏱ Задержка БД: %d мс\n"+
				"🕐 Время ответа: %d мс",
			0, elapsed.Milliseconds())
		msg := tgbotapi.NewMessage(m.Chat.ID, text)
		msg.ParseMode = "HTML"
		botAPI.Send(msg)
	}
}

// ═══════════════════════════════════════
//  CALLBACKS
// ═══════════════════════════════════════

func handleCallback(cb *tgbotapi.CallbackQuery, cfg *Config) {
	if !isAdmin(cb.From.ID) {
		answerCallback(cb, "Нет доступа")
		return
	}

	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID
	data := cb.Data

	switch {
	case data == "monitor_on":
		answerCallback(cb, "")
		SetMonitorEnabled(true)
		botAPI.Send(tgbotapi.NewMessage(chatID, "✅ Мониторинг включён"))

	case data == "monitor_off":
		answerCallback(cb, "")
		SetMonitorEnabled(false)
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Мониторинг отключён"))

	case data == "monitor_1h":
		answerCallback(cb, "")
		SetMonitorInterval(1)
		botAPI.Send(tgbotapi.NewMessage(chatID, "✅ Интервал: 1 час"))

	case data == "monitor_2h":
		answerCallback(cb, "")
		SetMonitorInterval(2)
		botAPI.Send(tgbotapi.NewMessage(chatID, "✅ Интервал: 2 часа"))

	case data == "monitor_6h":
		answerCallback(cb, "")
		SetMonitorInterval(6)
		botAPI.Send(tgbotapi.NewMessage(chatID, "✅ Интервал: 6 часов"))

	case data == "monitor_12h":
		answerCallback(cb, "")
		SetMonitorInterval(12)
		botAPI.Send(tgbotapi.NewMessage(chatID, "✅ Интервал: 12 часов"))

	case data == "back" || data == "upd":
		answerCallback(cb, "")
		showMain(chatID, cfg)

	case data == "cancel_input":
		answerCallback(cb, "")
		state := userState[cb.From.ID]
		delete(userState, cb.From.ID)
		if strings.HasPrefix(state, "viewing:") || strings.HasPrefix(state, "awaiting_date:") || strings.HasPrefix(state, "awaiting_limit_ip:") {
			email := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(state, "viewing:"), "awaiting_date:"), "awaiting_limit_ip:")
			if client, err := getClientByEmail(email); err == nil {
				showClientInfo(chatID, msgID, client, cfg)
				return
			}
		}
		if strings.HasPrefix(state, "awaiting_ip:") {
			showSetIP(chatID, msgID, cfg)
			return
		}
		showMain(chatID, cfg)

	case data == "srv":
		answerCallback(cb, "")
		showServer(chatID, msgID, cfg)
	case data == "cli":
		answerCallback(cb, "")
		showClientsMenu(chatID, msgID)
	case data == "traf":
		answerCallback(cb, "")
		showTrafficMenu(chatID, msgID)
	case data == "serv":
		answerCallback(cb, "")
		showMaintenanceMenu(chatID, msgID)
	case data == "search_email":
		answerCallback(cb, "")
		userState[cb.From.ID] = "awaiting_search_email"
		msg := tgbotapi.NewMessage(chatID, "🔍 Введите email клиента:")
		msg.ReplyMarkup = cancelKeyboard()
		botAPI.Send(msg)

	case strings.HasPrefix(data, "client:"):
		email := strings.TrimPrefix(data, "client:")
		answerCallback(cb, "")
		client, err := getClientByEmail(email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
			return
		}
		showClientInfo(chatID, msgID, client, cfg)

	case data == "reset_date":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			userState[cb.From.ID] = "awaiting_date:" + email
			answerCallback(cb, "Введите дату")
			msg := tgbotapi.NewMessage(chatID, "⏳ Введите новую дату:\n02.02.2027 12:00\nили\n02.02.2027")
			msg.ReplyMarkup = cancelKeyboard()
			botAPI.Send(msg)
		}

	case data == "reset_traffic":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			db.Exec("UPDATE client_traffics SET up=0, down=0 WHERE email=?", email)
			restartXraySilent()
			answerCallback(cb, "Трафик сброшен")
			client, err := getClientByEmail(email)
			if err == nil {
				showClientInfo(chatID, msgID, client, cfg)
			}
		}

	case data == "toggle_client":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			db.Exec("UPDATE clients SET enable = NOT enable WHERE email=?", email)
			restartXraySilent()
			answerCallback(cb, "Статус изменён")
			client, err := getClientByEmail(email)
			if err == nil {
				showClientInfo(chatID, msgID, client, cfg)
			}
		}

	case data == "ip_list":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			answerCallback(cb, "")
			var ips string
			err := db.QueryRow("SELECT ips FROM inbound_client_ips WHERE client_email=?", email).Scan(&ips)
			if err != nil || ips == "" {
				ips = "Нет записей"
			}
			text := fmt.Sprintf("📋 <b>IP список</b>\n\n📧 <code>%s</code>\n\n%s", email, ips)
			msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
			msg.ParseMode = "HTML"
			msg.ReplyMarkup = backKeyboard()
			botAPI.Send(msg)
		}

	case data == "limit_ip":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			userState[cb.From.ID] = "awaiting_limit_ip:" + email
			answerCallback(cb, "Введите лимит")
			client, _ := getClientByEmail(email)
			currentLimit := 0
			if client != nil {
				currentLimit = client.LimitIP
			}
			msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("🔢 Текущий лимит IP: %d\n\nВведите новое число (0 = безлимит):", currentLimit))
			msg.ReplyMarkup = cancelKeyboard()
			botAPI.Send(msg)
		}

	case data == "links":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			answerCallback(cb, "")
			showClientLinks(chatID, msgID, email, cfg)
		}

	case data == "qr":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			answerCallback(cb, "")
			showClientQR(chatID, msgID, email, cfg)
		}

	case data == "all_clients":
		answerCallback(cb, "")
		showAllClients(chatID, msgID, 0)
	case data == "clients_next":
		answerCallback(cb, "")
		showAllClients(chatID, msgID, 20)
	case data == "clients_prev":
		answerCallback(cb, "")
		showAllClients(chatID, msgID, -20)

	case data == "top_traffic":
		answerCallback(cb, "")
		showTopTraffic(chatID, msgID)
	case data == "expiring":
		answerCallback(cb, "")
		showExpiring(chatID, msgID)

	case data == "outbounds":
		answerCallback(cb, "")
		showOutbounds(chatID, msgID, cfg)
	case data == "active":
		answerCallback(cb, "")
		showActiveConnections(chatID, msgID)
	case data == "nodes":
		answerCallback(cb, "")
		showNodeStats(chatID, msgID)
	case data == "monitor":
		answerCallback(cb, "")
		text := fmt.Sprintf("📡 <b>Мониторинг серверов</b>\n\n%s", GetMonitorStatus())
		msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("✅ Включить", "monitor_on"),
				tgbotapi.NewInlineKeyboardButtonData("❌ Отключить", "monitor_off"),
			),
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("1ч", "monitor_1h"),
				tgbotapi.NewInlineKeyboardButtonData("2ч", "monitor_2h"),
				tgbotapi.NewInlineKeyboardButtonData("6ч", "monitor_6h"),
				tgbotapi.NewInlineKeyboardButtonData("12ч", "monitor_12h"),
			),
			tgbotapi.NewInlineKeyboardRow(
				tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back"),
			),
		)
		botAPI.Send(msg)

	case data == "chart":  // оставлен для совместимости
		answerCallback(cb, "Генерирую график...")
		go func() {
			data, err := getInboundTraffic(db)
			if err != nil {
				botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
				return
			}
			img, err := buildTrafficChart(data)
			if err != nil {
				botAPI.Send(tgbotapi.NewMessage(chatID, "❌ "+err.Error()))
				return
			}
			photo := tgbotapi.NewPhoto(chatID, tgbotapi.FileBytes{
				Name:  "traffic.png",
				Bytes: img,
			})
			photo.Caption = "📊 Трафик по inbound'ам (GB)"
			botAPI.Send(photo)
		}()
	case data == "settings":
		answerCallback(cb, "")
		showSettings(chatID, msgID, cfg)
	case data == "setip":
		answerCallback(cb, "")
		showSetIP(chatID, msgID, cfg)
	case strings.HasPrefix(data, "setip:"):
		tag := strings.TrimPrefix(data, "setip:")
		answerCallback(cb, "Введите Название-IP")
		userState[cb.From.ID] = "awaiting_ip:" + tag
		msg := tgbotapi.NewMessage(chatID, fmt.Sprintf("🌐 Введите сервер для <code>%s</code>:\n\nФормат: <code>Название-IP</code>\n\nПример: <code>Russia-77.88.8.8</code>\n\nИли /cancel для отмены", tag))
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = cancelKeyboard()
		botAPI.Send(msg)
	case data == "backup":
		answerCallback(cb, "")
		backupDB(chatID, msgID, cfg)
	case data == "banlog":
		answerCallback(cb, "")
		showIPList(chatID, msgID)
	case data == "xray_restart":
		answerCallback(cb, "Перезапуск...")
		restartXray(chatID, msgID, cfg)
	case data == "traffic_reset":
		answerCallback(cb, "")
		resetAllTraffic(chatID, msgID)
	}
}

// ═══════════════════════════════════════
//  TEXT INPUT
// ═══════════════════════════════════════

func handleTextInput(m *tgbotapi.Message, cfg *Config) {
	state, ok := userState[m.From.ID]
	if !ok {
		return
	}

	// Обработка ввода IP сервера
	if strings.HasPrefix(state, "awaiting_ip:") {
		tag := strings.TrimPrefix(state, "awaiting_ip:")
		input := strings.TrimSpace(m.Text)
		
		if input == "/cancel" || strings.ToLower(input) == "отмена" {
			delete(userState, m.From.ID)
			showSetIP(m.Chat.ID, 0, cfg)
			return
		}
		
		if !isValidIPv4(input) {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Неверный формат IP. Введите: 123.45.67.89"))
			return
		}
		
		if cfg.ServerIPs == nil {
			cfg.ServerIPs = make(map[string]string)
		}
		cfg.ServerIPs[tag] = input
		
		if err := saveServerIPs(cfg); err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Ошибка сохранения: "+err.Error()))
			return
		}
		
		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Сохранено: %s → %s", tag, input)))
		showSetIP(m.Chat.ID, 0, cfg)
		return
	}


	if state == "awaiting_search_email" {
		email := strings.TrimSpace(m.Text)
		delete(userState, m.From.ID)
		client, err := getClientByEmail(email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Клиент не найден"))
			return
		}
		showClientInfo(m.Chat.ID, 0, client, cfg)
		return
	}

	if strings.HasPrefix(state, "awaiting_limit_ip:") {
		email := strings.TrimPrefix(state, "awaiting_limit_ip:")
		input := strings.TrimSpace(m.Text)
		var limit int
		_, err := fmt.Sscanf(input, "%d", &limit)
		if err != nil || limit < 0 {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Введите число >= 0"))
			return
		}
		_, err = db.Exec("UPDATE clients SET limit_ip=? WHERE email=?", limit, email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Ошибка: "+err.Error()))
			return
		}
		restartXraySilent()
		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Лимит IP: %d\n♻️ Xray перезапущен", limit)))
		client, err := getClientByEmail(email)
		if err == nil {
			showClientInfo(m.Chat.ID, 0, client, cfg)
		}
		return
	}

	if strings.HasPrefix(state, "awaiting_date:") {
		email := strings.TrimPrefix(state, "awaiting_date:")
		input := strings.TrimSpace(m.Text)

		var parsed time.Time
		var err error
		parsed, err = time.ParseInLocation("02.01.2006 15:04", input, mskLoc)
		if err != nil {
			parsed, err = time.ParseInLocation("02.01.2006", input, mskLoc)
			if err == nil {
				parsed = parsed.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			}
		}

		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Неверный формат. Введите: 02.02.2027 12:00"))
			return
		}

		dateMs := parsed.UnixMilli()
		_, err = db.Exec("UPDATE clients SET expiry_time=? WHERE email=?", dateMs, email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Ошибка: "+err.Error()))
			return
		}
		// Синхронизировать client_traffics (иначе подписка показывает старую дату)
		_, err = db.Exec("UPDATE client_traffics SET expiry_time=? WHERE email=?", dateMs, email)
		if err != nil {
			log.Printf("⚠️ client_traffics sync failed: %v", err)
		}
		restartXraySilent()

		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Дата: %s\n♻️ Xray перезапущен", parsed.Format("02.01.2006 15:04"))))
		client, err := getClientByEmail(email)
		if err == nil {
			showClientInfo(m.Chat.ID, 0, client, cfg)
		}
	}
}

// ═══════════════════════════════════════
//  DB QUERIES
// ═══════════════════════════════════════

func getClientByEmail(email string) (*ClientInfo, error) {
	var c ClientInfo
	err := db.QueryRow(`
		SELECT c.email, COALESCE(c.uuid,''), c.enable, c.expiry_time, c.total_gb,
		       COALESCE(ct.up,0), COALESCE(ct.down,0),
		       COALESCE(ct.last_online,0),
		       COALESCE(i.remark, i.tag, ''),
		       COALESCE(c.limit_ip, 0)
		FROM clients c
		LEFT JOIN client_traffics ct ON ct.email = c.email
		LEFT JOIN inbounds i ON i.id = ct.inbound_id
		WHERE LOWER(c.email) = LOWER(?)
		LIMIT 1
	`, email).Scan(&c.Email, &c.UUID, &c.Enable, &c.ExpiryTime, &c.TotalGB, &c.Up, &c.Down, &c.LastOnline, &c.Inbound, &c.LimitIP)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// ═══════════════════════════════════════
//  SCREENS
// ═══════════════════════════════════════

func showMain(chatID int64, cfg *Config) {
	var inbounds, clients, online int
	var up, down int64
	db.QueryRow("SELECT COUNT(*) FROM inbounds WHERE enable=1").Scan(&inbounds)
	db.QueryRow("SELECT COUNT(*) FROM clients WHERE enable=1").Scan(&clients)
	db.QueryRow("SELECT COUNT(*) FROM client_traffics WHERE last_online > ?", time.Now().Add(-5*time.Minute).Unix()).Scan(&online)
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM client_traffics").Scan(&up, &down)

	onlinePct := float64(0)
	if clients > 0 {
		onlinePct = float64(online) / float64(clients)
	}

	text := fmt.Sprintf(
		"🌐 <b>X-UI Panel</b>\n"+
			"%s · v%s\n\n"+
			"📡 Inbound: %d\n"+
			"👥 Clients: %d\n"+
			"🟢 Online:  %d  %s\n"+
			"📈 Traffic: %s\n"+
			"     ↑ %s   ↓ %s",
		cfg.Server.Host, cfg.Server.Version,
		inbounds, clients,
		online, progressBar(onlinePct, 10),
		FormatBytes(up+down), FormatBytes(up), FormatBytes(down),
	)

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = mainKeyboard()
	botAPI.Send(msg)
}

func showServer(chatID int64, msgID int, cfg *Config) {
	cpu1 := readCPU()
	time.Sleep(500 * time.Millisecond)
	cpu2 := readCPU()
	cpu := calcCPU(cpu1, cpu2)
	mem := readRAM()
	uptime := readUptime()

	text := fmt.Sprintf(
		"🖥 <b>Server</b>\n\n"+
			"✅ Status: working\n\n"+
			"🧠 CPU:  %.1f%%  %s\n"+
			"💾 RAM:  %.1f%%  %s\n"+
			"⏱ Uptime: %s",
		cpu, progressBar(cpu/100, 18),
		mem, progressBar(mem/100, 18),
		formatUptime(uptime),
	)
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showClientInfo(chatID int64, msgID int, client *ClientInfo, cfg *Config) {
	userState[chatID] = "viewing:" + client.Email

	status := "✅ Да"
	if !client.Enable {
		status = "❌ Нет"
	}

	expiry := "∞ Безлимит"
	if client.ExpiryTime > 0 {
		t := time.Unix(client.ExpiryTime/1000, 0)
		if t.Before(time.Now()) {
			expiry = fmt.Sprintf("❌ Истёк (%s)", t.Format("02.01.2006"))
		} else {
			days := int(time.Until(t).Hours() / 24)
			expiry = fmt.Sprintf("%s (ост. %d дн.)", t.Format("02.01.2006"), days)
		}
	}

	ipLimit := "∞ Безлимит"
	if client.LimitIP > 0 {
		ipLimit = fmt.Sprintf("%d", client.LimitIP)
	}

	totalUsed := client.Up + client.Down
	trafficLine := fmt.Sprintf("↑ %s   ↓ %s", FormatBytes(client.Up), FormatBytes(client.Down))
	if client.TotalGB > 0 {
		totalBytes := client.TotalGB * 1024 * 1024 * 1024
		trafficLine = fmt.Sprintf("%s / %s  %s",
			FormatBytes(totalUsed), FormatBytes(totalBytes),
			progressBar(float64(totalUsed)/float64(totalBytes), 10))
	}

	onlineStatus := "🔴 Offline"
	if client.LastOnline > 0 && time.Unix(client.LastOnline, 0).After(time.Now().Add(-5*time.Minute)) {
		onlineStatus = "🟢 Online"
	}

	text := fmt.Sprintf(
		"📱 <b>Client › %s</b>\n\n"+
			"🔗 Inbound: %s\n"+
			"🚩 Active:  %s\n"+
			"🌐 Status:  %s\n"+
			"💡 Enabled: %s\n"+
			"📅 Expiry:  %s\n"+
			"🔢 IP Limit: %s\n\n"+
			"📊 Traffic:\n"+
			"     ↑ %s\n"+
			"     ↓ %s\n"+
			"     %s",
		client.Email, client.Inbound,
		status, onlineStatus, status, expiry, ipLimit,
		FormatBytes(client.Up), FormatBytes(client.Down), trafficLine,
	)

	kb := clientKeyboard(client.Email)
	if msgID > 0 {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = kb
		botAPI.Send(msg)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = kb
		botAPI.Send(msg)
	}
}

func showClientsMenu(chatID int64, msgID int) {
	text := "👥 <b>Clients</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("👥 Все клиенты", "all_clients")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("➕ Новый клиент", "new_client")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📢 Рассылка", "broadcast")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showAllClients(chatID int64, msgID int, offset int) {
	var count int
	db.QueryRow("SELECT COUNT(*) FROM clients").Scan(&count)

	if offset < 0 {
		offset = 0
	}

	rows, err := db.Query("SELECT email, enable FROM clients ORDER BY email LIMIT 20 OFFSET ?", offset)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	i := offset + 1
	for rows.Next() {
		var email string
		var enable bool
		rows.Scan(&email, &enable)
		icon := "✅"
		if !enable {
			icon = "❌"
		}
		text += fmt.Sprintf("%d. %s <code>%s</code>\n", i, icon, email)
		i++
	}

	page := offset/20 + 1
	totalPages := (count + 19) / 20
	if totalPages == 0 {
		totalPages = 1
	}
	header := fmt.Sprintf("👥 <b>Clients</b>\nСтр. %d/%d, всего %d\n\n", page, totalPages, count)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, header+text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀ Назад", "clients_prev"),
			tgbotapi.NewInlineKeyboardButtonData("Вперёд ▶", "clients_next"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀️ В меню", "back"),
		),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTrafficMenu(chatID int64, msgID int) {
	text := "🚦 <b>Traffic</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📊 Топ по трафику", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⚠️ Скоро истекают", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTopTraffic(chatID int64, msgID int) {
	type row struct {
		email string
		total int64
	}
	var rows_data []row
	var maxTotal int64

	rows, err := db.Query("SELECT email, up+down as total FROM client_traffics ORDER BY total DESC LIMIT 10")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	for rows.Next() {
		var r row
		rows.Scan(&r.email, &r.total)
		rows_data = append(rows_data, r)
		if r.total > maxTotal {
			maxTotal = r.total
		}
	}

	var text string
	for i, r := range rows_data {
		bar := ""
		if maxTotal > 0 {
			bar = "  " + progressBar(float64(r.total)/float64(maxTotal), 10)
		}
		text += fmt.Sprintf("%d. <code>%s</code> — %s%s\n", i+1, r.email, FormatBytes(r.total), bar)
	}

	if text == "" {
		text = "Нет данных"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "📊 <b>Top Traffic</b>\n\n"+text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showExpiring(chatID int64, msgID int) {
	deadline := time.Now().AddDate(0, 0, 7).UnixMilli()
	rows, err := db.Query("SELECT email, expiry_time FROM clients WHERE expiry_time > 0 AND expiry_time < ? ORDER BY expiry_time LIMIT 20", deadline)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	for rows.Next() {
		var email string
		var expiry int64
		rows.Scan(&email, &expiry)
		t := time.Unix(expiry/1000, 0)
		days := int(time.Until(t).Hours() / 24)
		bar := progressBar(float64(days)/7.0, 10)
		text += fmt.Sprintf("⚠️ <code>%s</code> — %s (%d дн.) %s\n", email, t.Format("02.01.2006"), days, bar)
	}

	if text == "" {
		text = "Нет истекающих клиентов в течение 7 дней"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "⚠️ <b>Expiring Soon</b>\n\n"+text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "⚙️ <b>Service</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("💾 Бэкап БД", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📄 IP логи", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🗺️ Статистика узлов", "nodes")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("♻️ Перезапустить Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔄 Сбросить весь трафик", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

// ═══════════════════════════════════════
//  ACTIONS
// ═══════════════════════════════════════

func backupDB(chatID int64, msgID int, cfg *Config) {
	backupPath := fmt.Sprintf("/tmp/x-ui-backup-%s.db", time.Now().Format("2006-01-02_15-04-05"))

	if _, err := db.Exec(fmt.Sprintf("VACUUM INTO '%s'", backupPath)); err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка бэкапа: "+err.Error()))
		return
	}

	doc := tgbotapi.NewDocument(chatID, tgbotapi.FilePath(backupPath))
	botAPI.Send(doc)
	os.Remove(backupPath)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Бэкап БД отправлен</b>")
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showIPList(chatID int64, msgID int) {
	rows, err := db.Query("SELECT client_email, ips FROM inbound_client_ips ORDER BY id DESC LIMIT 20")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	for rows.Next() {
		var email, ips string
		rows.Scan(&email, &ips)
		text += fmt.Sprintf("📋 <code>%s</code>: %s\n", email, ips)
	}

	if text == "" {
		text = "Нет записей"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "📄 <b>IP List</b>\n\n"+text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func restartXray(chatID int64, msgID int, cfg *Config) {
	cmd := exec.Command("systemctl", "restart", "x-ui")
	if err := cmd.Run(); err != nil {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ Ошибка: "+err.Error())
		msg.ReplyMarkup = backKeyboard()
		botAPI.Send(msg)
		return
	}
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Xray перезапущен</b>")
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func resetAllTraffic(chatID int64, msgID int) {
	db.Exec("UPDATE client_traffics SET up=0, down=0")
	restartXraySilent()
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Весь трафик сброшен</b>\n♻️ Xray перезапущен")
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

// ═══════════════════════════════════════
//  LINKS & QR
// ═══════════════════════════════════════


// ═══════════════════════════════════════
//  OUTBOUND CONNECTIONS (v2.4.0)
// ═══════════════════════════════════════


func showSettings(chatID int64, msgID int, cfg *Config) {
	text := "⚙️ <b>Настройки бота</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🌐 IP серверов", "setip")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showSetIP(chatID int64, msgID int, cfg *Config) {
	rows, err := db.Query("SELECT tag, COALESCE(NULLIF(remark,''), tag) FROM inbounds WHERE enable=1 ORDER BY tag")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	var kbRows [][]tgbotapi.InlineKeyboardButton
	for rows.Next() {
		var tag, name string
		rows.Scan(&tag, &name)
		ip := findServerIP(cfg, tag, name)
		var label string
		if ip != "" {
			label = fmt.Sprintf("%s ✅ %s", name, ip)
		} else {
			label = fmt.Sprintf("%s ❌ не задан", name)
		}
		kbRows = append(kbRows, tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData(label, "setip:"+tag),
		))
	}
	kbRows = append(kbRows, tgbotapi.NewInlineKeyboardRow(
		tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "settings"),
	))

	text := "🌐 <b>IP серверов</b>\n\nНажмите на inbound чтобы задать/изменить IP:"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: kbRows}
	botAPI.Send(msg)
}

func findServerIP(cfg *Config, tag, name string) string {
	// Ищем IP по tag (in-54244-tcp)
	if ip, ok := cfg.ServerIPs[tag]; ok && ip != "" {
		return ip
	}
	// Ищем по name/remark (🇳🇱1, Netherlands1)
	if ip, ok := cfg.ServerIPs[name]; ok && ip != "" {
		return ip
	}
	// Ищем по lowercase
	tagLow := strings.ToLower(tag)
	nameLow := strings.ToLower(name)
	for k, ip := range cfg.ServerIPs {
		kLow := strings.ToLower(k)
		if kLow == tagLow || kLow == nameLow {
			return ip
		}
		if strings.Contains(kLow, tagLow) || strings.Contains(tagLow, kLow) {
			return ip
		}
		if strings.Contains(kLow, nameLow) || strings.Contains(nameLow, kLow) {
			return ip
		}
	}
	return ""
}

func showOutbounds(chatID int64, msgID int, cfg *Config) {
	// Список серверов из config.json outbounds (как в панели 3X-UI)
	outbounds := getOutboundsList()

	// Трафик из БД по inbound (remark/tag) — best effort
	trafficMap := make(map[string][2]int64)
	rows, err := db.Query(`
		SELECT COALESCE(NULLIF(i.remark,''), i.tag) as name,
		       COALESCE(SUM(ct.up),0), COALESCE(SUM(ct.down),0)
		FROM inbounds i
		LEFT JOIN client_traffics ct ON ct.inbound_id = i.id
		WHERE i.enable = 1
		GROUP BY i.id`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var name string
			var up, down int64
			rows.Scan(&name, &up, &down)
			trafficMap[name] = [2]int64{up, down}
		}
	}

	type row struct{ tag, name, proto, ip string; up, down int64 }
	var rowsData []row
	var maxTotal int64
	for _, ob := range outbounds {
		var up, down int64
		if t, ok := trafficMap[ob.Tag]; ok {
			up, down = t[0], t[1]
		}
		rowsData = append(rowsData, row{tag: ob.Tag, name: ob.Tag, proto: ob.Protocol, ip: ob.Address, up: up, down: down})
		if t := up + down; t > maxTotal {
			maxTotal = t
		}
	}

	// Параллельный TCP probe по порту из config.json
	type pingResult struct{ tag, ip, ping string }
	pings := make(map[string]pingResult)
	if len(rowsData) > 0 {
		done := make(chan pingResult, len(rowsData))
		for _, r := range rowsData {
			go func(tag, ip string) {
				done <- pingResult{tag, ip, tcpLatencyStr(tag, ip)}
			}(r.tag, r.ip)
		}
		for range rowsData {
			res := <-done
			pings[res.tag] = res
		}
	}

	var text string
	if len(rowsData) == 0 {
		text = "Нет данных по outbound'ам"
	} else {
		for i, r := range rowsData {
			total := r.up + r.down
			bar := ""
			if maxTotal > 0 {
				bar = "  " + progressBar(float64(total)/float64(maxTotal), 10)
			}
			flag := "🌐"
			tl := strings.ToLower(r.tag)
			switch {
			case strings.Contains(tl, "nether"): flag = "🇳🇱"
			case strings.Contains(tl, "sweden"): flag = "🇸🇪"
			case strings.Contains(tl, "usa"):     flag = "🇺🇸"
			case strings.Contains(tl, "german"):  flag = "🇩🇪"
			case strings.Contains(tl, "russia"):  flag = "🇷🇺"
			}
			pr := pings[r.tag]
			text += fmt.Sprintf("%d. %s<code>%s</code>  %s\n   IP: %s\n   ↑ %s  ↓ %s  (%s)%s\n\n",
				i+1, flag, r.name, colorPing(pr.ping), pr.ip, FormatBytes(r.up), FormatBytes(r.down), FormatBytes(total), bar)
		}
	}

	kbRows := [][]tgbotapi.InlineKeyboardButton{
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀️ Назад", "back"),
		),
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "🌐 <b>Outbound Traffic</b>\n\n"+text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = &tgbotapi.InlineKeyboardMarkup{InlineKeyboard: kbRows}
	botAPI.Send(msg)
}

func showActiveConnections(chatID int64, msgID int) {
	cmd := exec.Command("ss", "-tunp", "state", "established")
	output, err := cmd.Output()
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка ss: "+err.Error()))
		return
	}

	lines := strings.Split(string(output), "\n")
	var text string
	count := 0

	for _, line := range lines[1:] {
		if line == "" || count >= 15 { break }
		fields := strings.Fields(line)
		if len(fields) < 5 { continue }
		peerAddr := fields[4]
		if strings.Contains(peerAddr, "127.0.0.1") || strings.Contains(peerAddr, "::1") { continue }
		localAddr := fields[3]
		process := ""
		if len(fields) > 5 { process = fields[5] }
		if len(process) > 30 { process = process[:30]+"..." }
		text += fmt.Sprintf("🔌 <code>%s</code> → <code>%s</code>\n   %s\n\n", localAddr, peerAddr, process)
		count++
	}

	if count == 0 { text = "Нет активных исходящих подключений" } else { text = fmt.Sprintf("🔌 <b>Active Connections</b> (%d)\n\n", count) + text }

	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showNodeStats(chatID int64, msgID int) {
	var count int
	db.QueryRow("SELECT COUNT(*) FROM nodes WHERE enable=1").Scan(&count)
	
	text := "🗺️ <b>Node Statistics</b>\n\n"
	if count == 0 {
		text += "Узлы не подключены\n\nИспользуйте панель 3x-ui для добавления удалённых узлов."
	} else {
		text += fmt.Sprintf("Подключено узлов: %d", count)
	}
	
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showClientLinks(chatID int64, msgID int, email string, cfg *Config) {
	client, err := getClientByEmail(email)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}
	if client.UUID == "" {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ UUID не найден")
		msg.ReplyMarkup = backKeyboard()
		botAPI.Send(msg)
		return
	}

	var port int
	var protocol string
	db.QueryRow(`SELECT i.port, i.protocol FROM client_inbounds ci
		JOIN inbounds i ON i.id=ci.inbound_id
		JOIN clients c ON c.id=ci.client_id
		WHERE LOWER(c.email)=LOWER(?) LIMIT 1`, email).Scan(&port, &protocol)
	if port == 0 {
		port = 443
	}

	link := fmt.Sprintf("vless://%s@%s:%d?encryption=none&security=tls&type=tcp&flow=xtls-rprx-vision&sni=%s#%s",
		client.UUID, cfg.Server.Host, port, cfg.Server.Host, client.Email)

	text := fmt.Sprintf("🔗 <b>Ссылка подключения</b>\n\n"+
		"📧 <code>%s</code>\n"+
		"🔌 Порт: <code>%d</code>\n"+
		"📡 Протокол: <code>%s</code>\n\n"+
		"<b>Ссылка</b> (удерживайте для копирования):\n<code>%s</code>",
		client.Email, port, protocol, link)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}

func showClientQR(chatID int64, msgID int, email string, cfg *Config) {
	client, err := getClientByEmail(email)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}
	if client.UUID == "" {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ UUID не найден")
		msg.ReplyMarkup = backKeyboard()
		botAPI.Send(msg)
		return
	}

	var port int
	db.QueryRow(`SELECT i.port FROM client_inbounds ci
		JOIN inbounds i ON i.id=ci.inbound_id
		JOIN clients c ON c.id=ci.client_id
		WHERE LOWER(c.email)=LOWER(?) LIMIT 1`, email).Scan(&port)
	if port == 0 {
		port = 443
	}

	link := fmt.Sprintf("vless://%s@%s:%d?encryption=none&security=tls&type=tcp&flow=xtls-rprx-vision&sni=%s#%s",
		client.UUID, cfg.Server.Host, port, cfg.Server.Host, client.Email)

	qrURL := fmt.Sprintf("https://api.qrserver.com/v1/create-qr-code/?size=400x400&data=%s", link)

	msg := tgbotapi.NewPhoto(chatID, tgbotapi.FileURL(qrURL))
	msg.Caption = fmt.Sprintf("📱 QR код для <code>%s</code>", client.Email)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = backKeyboard()
	botAPI.Send(msg)
}
