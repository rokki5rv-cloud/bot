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
}

type ClientInfo struct {
	Email      string
	Enable     bool
	ExpiryTime int64
	TotalGB    int64
	Up         int64
	Down       int64
	Inbound    string
	LastOnline int64
}

type cpuStat struct {
	total uint64
	idle  uint64
}

var (
	db        *sql.DB
	botAPI    *tgbotapi.BotAPI
	adminIDs  []int64
	userState = make(map[int64]string)
)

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

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := botAPI.GetUpdatesChan(u)

	for update := range updates {
		if update.CallbackQuery != nil {
			handleCallback(update.CallbackQuery, cfg)
			continue
		}
		if update.Message != nil {
			if !isAdmin(update.Message.From.ID) {
				botAPI.Send(tgbotapi.NewMessage(update.Message.Chat.ID, "No access"))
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

func handleCommand(m *tgbotapi.Message, cfg *Config) {
	switch m.Command() {
	case "start", "help":
		showMain(m.Chat.ID, cfg)
	case "search":
		args := m.CommandArguments()
		if args == "" {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Use: /search <email>"))
			return
		}
		client, err := getClientByEmail(args)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Not found"))
			return
		}
		showClientInfo(m.Chat.ID, 0, client, cfg)
	}
}

func handleCallback(cb *tgbotapi.CallbackQuery, cfg *Config) {
	if !isAdmin(cb.From.ID) {
		answerCallback(cb, "No access")
		return
	}

	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID
	data := cb.Data

	switch {
	case data == "back" || data == "upd":
		answerCallback(cb, "")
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
	case strings.HasPrefix(data, "client:"):
		email := strings.TrimPrefix(data, "client:")
		answerCallback(cb, "")
		client, err := getClientByEmail(email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(chatID, "Client not found"))
			return
		}
		showClientInfo(chatID, msgID, client, cfg)
	case data == "reset_date":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			userState[cb.From.ID] = "awaiting_date:" + email
			answerCallback(cb, "Enter date")
			botAPI.Send(tgbotapi.NewMessage(chatID, "Enter date:\n02.02.2027 12:00\nor\n02.02.2027"))
		}
	case data == "reset_traffic":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			db.Exec("UPDATE client_traffics SET up=0, down=0 WHERE email=?", email)
			restartXraySilent()
			answerCallback(cb, "Reset + restart")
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
			answerCallback(cb, "Toggled + restart")
			client, err := getClientByEmail(email)
			if err == nil {
				showClientInfo(chatID, msgID, client, cfg)
			}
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
	case data == "backup":
		answerCallback(cb, "")
		backupDB(chatID, msgID, cfg)
	case data == "banlog":
		answerCallback(cb, "")
		showIPList(chatID, msgID)
	case data == "xray_restart":
		answerCallback(cb, "Restarting...")
		restartXray(chatID, msgID, cfg)
	case data == "traffic_reset":
		answerCallback(cb, "")
		resetAllTraffic(chatID, msgID)
	}
}

func handleTextInput(m *tgbotapi.Message, cfg *Config) {
	state, ok := userState[m.From.ID]
	if !ok {
		return
	}

	if strings.HasPrefix(state, "awaiting_date:") {
		email := strings.TrimPrefix(state, "awaiting_date:")
		input := strings.TrimSpace(m.Text)

		var parsed time.Time
		var err error
		parsed, err = time.Parse("02.01.2006 15:04", input)
		if err != nil {
			parsed, err = time.Parse("02.01.2006", input)
			if err == nil {
				parsed = parsed.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			}
		}

		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Bad format. Use: 02.02.2027 12:00"))
			return
		}

		dateMs := parsed.UnixMilli()
		_, err = db.Exec("UPDATE clients SET expiry_time=? WHERE email=?", dateMs, email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Error: "+err.Error()))
			return
		}
		restartXraySilent()

		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("Date updated: %s + Xray restarted", parsed.Format("02.01.2006 15:04"))))
		client, err := getClientByEmail(email)
		if err == nil {
			showClientInfo(m.Chat.ID, 0, client, cfg)
		}
	}
}

func getClientByEmail(email string) (*ClientInfo, error) {
	var c ClientInfo
	err := db.QueryRow(`
		SELECT c.email, c.enable, c.expiry_time, c.total_gb,
		       COALESCE(ct.up,0), COALESCE(ct.down,0),
		       COALESCE(ct.last_online,0),
		       GROUP_CONCAT(i.remark, ', ')
		FROM clients c
		LEFT JOIN client_traffics ct ON ct.email = c.email
		LEFT JOIN client_inbounds ci ON ci.client_id = c.id
		LEFT JOIN inbounds i ON i.id = ci.inbound_id
		WHERE LOWER(c.email) = LOWER(?)
		GROUP BY c.email
	`, email).Scan(&c.Email, &c.Enable, &c.ExpiryTime, &c.TotalGB, &c.Up, &c.Down, &c.LastOnline, &c.Inbound)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func showMain(chatID int64, cfg *Config) {
	var inbounds, clients, online int
	var up, down int64
	db.QueryRow("SELECT COUNT(*) FROM inbounds WHERE enable=1").Scan(&inbounds)
	db.QueryRow("SELECT COUNT(*) FROM clients WHERE enable=1").Scan(&clients)
	db.QueryRow("SELECT COUNT(*) FROM client_traffics WHERE last_online > ?", time.Now().Add(-5*time.Minute).Unix()).Scan(&online)
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM client_traffics").Scan(&up, &down)

	text := fmt.Sprintf("Panel - Main\n\nHost: %s\nVersion: %s\nInbounds: %d\nClients: %d\nOnline: %d\nTraffic: %s (up %s, down %s)",
		cfg.Server.Host, cfg.Server.Version, inbounds, clients, online,
		FormatBytes(up+down), FormatBytes(up), FormatBytes(down))

	msg := tgbotapi.NewMessage(chatID, text)
	kb := mainKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func mainKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Server", "srv"),
			tgbotapi.NewInlineKeyboardButtonData("Clients", "cli"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Traffic", "traf"),
			tgbotapi.NewInlineKeyboardButtonData("Service", "serv"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Refresh", "upd"),
		),
	)
}

func backKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Back", "back"),
		),
	)
}

func showClientInfo(chatID int64, msgID int, client *ClientInfo, cfg *Config) {
	userState[chatID] = "viewing:" + client.Email

	status := "Yes"
	if !client.Enable {
		status = "No"
	}

	expiry := "Unlimited"
	if client.ExpiryTime > 0 {
		t := time.Unix(client.ExpiryTime/1000, 0)
		if t.Before(time.Now()) {
			expiry = fmt.Sprintf("Expired (%s)", t.Format("02.01.2006"))
		} else {
			days := int(time.Until(t).Hours() / 24)
			expiry = fmt.Sprintf("%s (%d days left)", t.Format("02.01.2006"), days)
		}
	}

	total := "Unlimited"
	if client.TotalGB > 0 {
		total = fmt.Sprintf("%s / %s", FormatBytes(client.Up+client.Down), FormatBytes(client.TotalGB))
	} else {
		total = fmt.Sprintf("up %s down %s / Unlimited", FormatBytes(client.Up), FormatBytes(client.Down))
	}

	onlineStatus := "Offline"
	if client.LastOnline > 0 && time.Unix(client.LastOnline, 0).After(time.Now().Add(-5*time.Minute)) {
		onlineStatus = "Online"
	}

	text := fmt.Sprintf("Panel - Client\n\nEmail: %s\nInbounds: %s\nActive: %s\nStatus: %s\nEnabled: %s\nExpiry: %s\nUpload: %s\nDownload: %s\nTotal: %s",
		client.Email, client.Inbound, status, onlineStatus, status, expiry, FormatBytes(client.Up), FormatBytes(client.Down), total)

	kb := clientKeyboard(client.Email)
	if msgID > 0 {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
	}
}

func clientKeyboard(email string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Refresh", "client:"+email),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Reset Traffic", "reset_traffic"),
			tgbotapi.NewInlineKeyboardButtonData("Traffic Limit", "limit_traffic"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Change Expiry Date", "reset_date"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("IP List", "ip_list"),
			tgbotapi.NewInlineKeyboardButtonData("IP Limit", "limit_ip"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Links", "links"),
			tgbotapi.NewInlineKeyboardButtonData("QR code", "qr"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("On/Off", "toggle_client"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Back", "back"),
		),
	)
}

func showServer(chatID int64, msgID int, cfg *Config) {
	cpu1 := readCPU()
	time.Sleep(500 * time.Millisecond)
	cpu2 := readCPU()
	cpu := calcCPU(cpu1, cpu2)
	mem := readRAM()
	uptime := readUptime()

	text := fmt.Sprintf("Server\n\nStatus: working\nCPU: %.1f%%\nRAM: %.1f%%\nUptime: %dh %dm", cpu, mem, uptime/3600, (uptime%3600)/60)
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showClientsMenu(chatID int64, msgID int) {
	text := "Clients"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("All clients", "all_clients")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("New client", "new_client")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Broadcast", "broadcast")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Back", "back")),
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
		botAPI.Send(tgbotapi.NewMessage(chatID, "Error: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	for rows.Next() {
		var email string
		var enable bool
		rows.Scan(&email, &enable)
		icon := "✅"
		if !enable {
			icon = "❌"
		}
		text += fmt.Sprintf("%s %s\n", icon, email)
	}

	page := offset/20 + 1
	totalPages := (count + 19) / 20
	header := fmt.Sprintf("Clients (page %d/%d, total %d):\n\n", page, totalPages, count)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, header+text)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Prev", "clients_prev"),
			tgbotapi.NewInlineKeyboardButtonData("Next", "clients_next"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Back", "back"),
		),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTrafficMenu(chatID int64, msgID int) {
	text := "Traffic"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Top traffic", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Expiring soon", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Back", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTopTraffic(chatID int64, msgID int) {
	rows, err := db.Query("SELECT email, up+down as total FROM client_traffics ORDER BY total DESC LIMIT 10")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "Error: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	i := 1
	for rows.Next() {
		var email string
		var total int64
		rows.Scan(&email, &total)
		text += fmt.Sprintf("%d. %s - %s\n", i, email, FormatBytes(total))
		i++
	}

	if text == "" {
		text = "No traffic data"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "Top 10 by traffic:\n\n"+text)
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showExpiring(chatID int64, msgID int) {
	deadline := time.Now().AddDate(0, 0, 7).UnixMilli()
	rows, err := db.Query("SELECT email, expiry_time FROM clients WHERE expiry_time > 0 AND expiry_time < ? ORDER BY expiry_time LIMIT 20", deadline)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "Error: "+err.Error()))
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
		text += fmt.Sprintf("⚠️ %s - %s (%d days)\n", email, t.Format("02.01.2006"), days)
	}

	if text == "" {
		text = "No expiring clients in 7 days"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "Expiring in 7 days:\n\n"+text)
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "Service"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Backup DB", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("IP List", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Restart Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Reset all traffic", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Back", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func backupDB(chatID int64, msgID int, cfg *Config) {
	backupPath := fmt.Sprintf("/tmp/x-ui-backup-%s.db", time.Now().Format("2006-01-02_15-04-05"))

	if _, err := db.Exec(fmt.Sprintf("VACUUM INTO '%s'", backupPath)); err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "Backup error: "+err.Error()))
		return
	}

	doc := tgbotapi.NewDocument(chatID, tgbotapi.FilePath(backupPath))
	botAPI.Send(doc)
	os.Remove(backupPath)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "Backup sent (with WAL)")
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showIPList(chatID int64, msgID int) {
	rows, err := db.Query("SELECT client_email, ips FROM inbound_client_ips ORDER BY id DESC LIMIT 20")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "Error: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	for rows.Next() {
		var email, ips string
		rows.Scan(&email, &ips)
		text += fmt.Sprintf("📋 %s: %s\n", email, ips)
	}

	if text == "" {
		text = "No IP logs"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "IP List (last 20):\n\n"+text)
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func restartXray(chatID int64, msgID int, cfg *Config) {
	cmd := exec.Command("systemctl", "restart", "x-ui")
	if err := cmd.Run(); err != nil {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "Restart failed: "+err.Error())
		kb := backKeyboard()
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
		return
	}
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ Xray restarted")
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func resetAllTraffic(chatID int64, msgID int) {
	db.Exec("UPDATE client_traffics SET up=0, down=0")
	restartXraySilent()
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "All traffic reset + Xray restarted")
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}
