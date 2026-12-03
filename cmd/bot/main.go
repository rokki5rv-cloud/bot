package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/url"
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
	}
}

func handleCallback(cb *tgbotapi.CallbackQuery, cfg *Config) {
	if !isAdmin(cb.From.ID) {
		answerCallback(cb, "Нет доступа")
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
	case data == "search_email":
		answerCallback(cb, "")
		userState[cb.From.ID] = "awaiting_search_email"
		botAPI.Send(tgbotapi.NewMessage(chatID, "🔍 Введите email клиента:"))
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
			botAPI.Send(tgbotapi.NewMessage(chatID, "⏳ Введите новую дату:\n<b>02.02.2027 12:00</b>\nили\n<b>02.02.2027</b>"))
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
			msg := tgbotapi.NewEditMessageText(chatID, msgID, fmt.Sprintf("<b>📋 IP список</b>\n\n📧 <code>%s</code>\n\n%s", email, ips))
			msg.ParseMode = "HTML"
			kb := backKeyboard()
			msg.ReplyMarkup = &kb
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
			botAPI.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("🔢 Текущий лимит IP: <b>%d</b>\n\nВведите новое число (0 = безлимит):", currentLimit)))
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

func handleTextInput(m *tgbotapi.Message, cfg *Config) {
	state, ok := userState[m.From.ID]
	if !ok {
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
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Лимит IP изменён: %d\n♻️ Xray перезапущен", limit)))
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
		parsed, err = time.Parse("02.01.2006 15:04", input)
		if err != nil {
			parsed, err = time.Parse("02.01.2006", input)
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
		restartXraySilent()

		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Дата обновлена: %s\n♻️ Xray перезапущен", parsed.Format("02.01.2006 15:04"))))
		client, err := getClientByEmail(email)
		if err == nil {
			showClientInfo(m.Chat.ID, 0, client, cfg)
		}
	}
}

func getClientByEmail(email string) (*ClientInfo, error) {
	var c ClientInfo
	err := db.QueryRow(`
		SELECT c.email, COALESCE(c.uuid,''), c.enable, c.expiry_time, c.total_gb,
		       COALESCE(ct.up,0), COALESCE(ct.down,0),
		       COALESCE(ct.last_online,0),
		       COALESCE(GROUP_CONCAT(COALESCE(NULLIF(i.remark,''), i.tag), ', '), ''),
		       COALESCE(c.limit_ip, 0)
		FROM clients c
		LEFT JOIN client_traffics ct ON ct.email = c.email
		LEFT JOIN client_inbounds ci ON ci.client_id = c.id
		LEFT JOIN inbounds i ON i.id = ci.inbound_id
		WHERE LOWER(c.email) = LOWER(?)
		GROUP BY c.email
	`, email).Scan(&c.Email, &c.UUID, &c.Enable, &c.ExpiryTime, &c.TotalGB, &c.Up, &c.Down, &c.LastOnline, &c.Inbound, &c.LimitIP)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func buildVlessLink(client *ClientInfo, cfg *Config) string {
	params := url.Values{}
	params.Set("encryption", "none")
	params.Set("security", "tls")
	params.Set("type", "tcp")
	params.Set("flow", "xtls-rprx-vision")
	params.Set("sni", cfg.Server.Host)

	u := &url.URL{
		Scheme:   "vless",
		User:     url.User(client.UUID),
		Host:     cfg.Server.Host + ":443",
		RawQuery: params.Encode(),
		Fragment: client.Email,
	}
	return u.String()
}

func showClientLinks(chatID int64, msgID int, email string, cfg *Config) {
	client, err := getClientByEmail(email)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}

	if client.UUID == "" {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ UUID не найден для клиента")
		kb := backKeyboard()
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
		return
	}

	link := buildVlessLink(client, cfg)

	text := fmt.Sprintf("<b>🔗 Ссылки подключения</b>\n\n📧 <code>%s</code>\n\n<b>VLESS:</b>\n<code>%s</code>", client.Email, link)
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonURL("📋 Скопировать", link),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back"),
		),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showClientQR(chatID int64, msgID int, email string, cfg *Config) {
	client, err := getClientByEmail(email)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}

	if client.UUID == "" {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ UUID не найден для клиента")
		kb := backKeyboard()
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
		return
	}

	link := buildVlessLink(client, cfg)
	// Используем публичный API для генерации QR
	qrURL := fmt.Sprintf("https://api.qrserver.com/v1/create-qr-code/?size=400x400&data=%s", url.QueryEscape(link))

	msg := tgbotapi.NewPhoto(chatID, tgbotapi.FileURL(qrURL))
	msg.Caption = fmt.Sprintf("📱 QR код для <code>%s</code>", client.Email)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back"),
		),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showMain(chatID int64, cfg *Config) {
	var inbounds, clients, online int
	var up, down int64
	db.QueryRow("SELECT COUNT(*) FROM inbounds WHERE enable=1").Scan(&inbounds)
	db.QueryRow("SELECT COUNT(*) FROM clients WHERE enable=1").Scan(&clients)
	db.QueryRow("SELECT COUNT(*) FROM client_traffics WHERE last_online > ?", time.Now().Add(-5*time.Minute).Unix()).Scan(&online)
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM client_traffics").Scan(&up, &down)

	text := fmt.Sprintf("<b>🌐 Panel › Main</b>\n\n🖥 <b>Хост:</b> %s\n🚀 <b>Версия X-UI:</b> %s\n📡 <b>Inbounds:</b> %d\n👥 <b>Clients:</b> %d\n🌍 <b>Клиентов онлайн:</b> %d\n🚦 <b>Трафик:</b> %s (↑%s, ↓%s)",
		cfg.Server.Host, cfg.Server.Version, inbounds, clients, online,
		FormatBytes(up+down), FormatBytes(up), FormatBytes(down))

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	kb := mainKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func mainKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🖥 Сервер", "srv"),
			tgbotapi.NewInlineKeyboardButtonData("👥 Клиенты", "cli"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🚦 Трафик", "traf"),
			tgbotapi.NewInlineKeyboardButtonData("⚙️ Обслуживание", "serv"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔍 Поиск", "search_email"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", "upd"),
		),
	)
}

func backKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back"),
		),
	)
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
			expiry = fmt.Sprintf("📅 %s (ост. %d дн.)", t.Format("02.01.2006"), days)
		}
	}

	total := "∞ Безлимит"
	if client.TotalGB > 0 {
		total = fmt.Sprintf("%s / %s", FormatBytes(client.Up+client.Down), FormatBytes(client.TotalGB))
	} else {
		total = fmt.Sprintf("↑%s ↓%s / ∞", FormatBytes(client.Up), FormatBytes(client.Down))
	}

	onlineStatus := "🔴 Не в сети"
	if client.LastOnline > 0 && time.Unix(client.LastOnline, 0).After(time.Now().Add(-5*time.Minute)) {
		onlineStatus = "🟢 В сети"
	}

	ipLimit := "∞ Безлимит"
	if client.LimitIP > 0 {
		ipLimit = fmt.Sprintf("%d", client.LimitIP)
	}

	text := fmt.Sprintf("<b>📱 Panel › Client</b>\n\n📧 <b>Email:</b> %s\n🔗 <b>Inbounds:</b> %s\n🚩 <b>Активен:</b> %s\n🌐 <b>Статус:</b> %s\n💡 <b>Включён:</b> %s\n📅 <b>Дата окончания:</b> %s\n🔢 <b>Лимит IP:</b> %s\n⬆️ <b>Загрузка:</b> %s\n⬇️ <b>Скачивание:</b> %s\n📊 <b>Всего:</b> %s",
		client.Email, client.Inbound, status, onlineStatus, status, expiry, ipLimit, FormatBytes(client.Up), FormatBytes(client.Down), total)

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	kb := clientKeyboard(client.Email)
	if msgID > 0 {
		edit := tgbotapi.NewEditMessageText(chatID, msgID, text)
		edit.ParseMode = "HTML"
		edit.ReplyMarkup = &kb
		botAPI.Send(edit)
	} else {
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
	}
}

func clientKeyboard(email string) tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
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
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back"),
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

	text := fmt.Sprintf("<b>🖥 Panel › Server</b>\n\n✅ <b>Состояние:</b> работает\n🧠 <b>CPU:</b> %.1f%%\n💾 <b>RAM:</b> %.1f%%\n⏱️ <b>Uptime:</b> %s", cpu, mem, formatUptime(uptime))
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showClientsMenu(chatID int64, msgID int) {
	text := "<b>👥 Panel › Clients</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("👥 Все клиенты", "all_clients")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("➕ Новый клиент", "new_client")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📢 Рассылка", "broadcast")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back")),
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
	for rows.Next() {
		var email string
		var enable bool
		rows.Scan(&email, &enable)
		icon := "✅"
		if !enable {
			icon = "❌"
		}
		text += fmt.Sprintf("%s <code>%s</code>\n", icon, email)
	}

	page := offset/20 + 1
	totalPages := (count + 19) / 20
	if totalPages == 0 {
		totalPages = 1
	}
	header := fmt.Sprintf("<b>👥 Panel › Clients</b>\n<b>Стр. %d/%d, всего %d</b>\n\n", page, totalPages, count)

	msg := tgbotapi.NewEditMessageText(chatID, msgID, header+text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("◀ Назад", "clients_prev"),
			tgbotapi.NewInlineKeyboardButtonData("Вперёд ▶", "clients_next"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ В меню", "back"),
		),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTrafficMenu(chatID int64, msgID int) {
	text := "<b>🚦 Panel › Traffic</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📊 Топ по трафику", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⚠️ Скоро истекают", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showTopTraffic(chatID int64, msgID int) {
	rows, err := db.Query("SELECT email, up+down as total FROM client_traffics ORDER BY total DESC LIMIT 10")
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Ошибка: "+err.Error()))
		return
	}
	defer rows.Close()

	var text string
	i := 1
	for rows.Next() {
		var email string
		var total int64
		rows.Scan(&email, &total)
		text += fmt.Sprintf("%d. <code>%s</code> — %s\n", i, email, FormatBytes(total))
		i++
	}

	if text == "" {
		text = "Нет данных"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "<b>📊 Panel › Top Traffic</b>\n\n"+text)
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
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
		text += fmt.Sprintf("⚠️ <code>%s</code> — %s (%d дн.)\n", email, t.Format("02.01.2006"), days)
	}

	if text == "" {
		text = "Нет истекающих клиентов в течение 7 дней"
	}

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "<b>⚠️ Panel › Expiring Soon</b>\n\n"+text)
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "<b>⚙️ Panel › Service</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ParseMode = "HTML"
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("💾 Бэкап БД", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📄 IP логи", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("♻️ Перезапустить Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔄 Сбросить весь трафик", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Назад", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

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
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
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

	msg := tgbotapi.NewEditMessageText(chatID, msgID, "<b>📄 Panel › IP List</b>\n\n"+text)
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func restartXray(chatID int64, msgID int, cfg *Config) {
	cmd := exec.Command("systemctl", "restart", "x-ui")
	if err := cmd.Run(); err != nil {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, "❌ Ошибка перезапуска: "+err.Error())
		kb := backKeyboard()
		msg.ReplyMarkup = &kb
		botAPI.Send(msg)
		return
	}
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Xray перезапущен</b>")
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}

func resetAllTraffic(chatID int64, msgID int) {
	db.Exec("UPDATE client_traffics SET up=0, down=0")
	restartXraySilent()
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Весь трафик сброшен</b>\n♻️ Xray перезапущен")
	msg.ParseMode = "HTML"
	kb := backKeyboard()
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}
