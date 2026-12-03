package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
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
		showServer(chatID, msgID)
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
			db.Exec("UPDATE xray_client_stats SET up=0, down=0 WHERE email=?", email)
			answerCallback(cb, "Reset")
			client, err := getClientByEmail(email)
			if err == nil {
				showClientInfo(chatID, msgID, client, cfg)
			}
		}
	case data == "toggle_client":
		answerCallback(cb, "WIP")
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
		_, err = db.Exec("UPDATE xray_client_stats SET expiry_time=? WHERE email=?", dateMs, email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "Error: "+err.Error()))
			return
		}

		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("Date updated: %s", parsed.Format("02.01.2006 15:04"))))
		client, err := getClientByEmail(email)
		if err == nil {
			showClientInfo(m.Chat.ID, 0, client, cfg)
		}
	}
}

func getClientByEmail(email string) (*ClientInfo, error) {
	var c ClientInfo
	err := db.QueryRow("SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, i.remark FROM xray_client_stats c LEFT JOIN xray_inbounds i ON c.inbound_id=i.id WHERE c.email=?", email).
		Scan(&c.Email, &c.Enable, &c.ExpiryTime, &c.TotalGB, &c.Up, &c.Down, &c.Inbound)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func showMain(chatID int64, cfg *Config) {
	var inbounds, clients, online int
	var up, down int64
	db.QueryRow("SELECT COUNT(*) FROM xray_inbounds WHERE enable=1").Scan(&inbounds)
	db.QueryRow("SELECT COUNT(*) FROM xray_client_stats").Scan(&clients)
	db.QueryRow("SELECT COUNT(*) FROM xray_online_clients").Scan(&online)
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM xray_inbounds").Scan(&up, &down)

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

	text := fmt.Sprintf("Panel - Client\n\nEmail: %s\nInbounds: %s\nActive: %s\nStatus: Offline\nEnabled: %s\nExpiry: %s\nUpload: %s\nDownload: %s\nTotal: %s",
		client.Email, client.Inbound, status, status, expiry, FormatBytes(client.Up), FormatBytes(client.Down), total)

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
			tgbotapi.NewInlineKeyboardButtonData("IP Log", "log_ip"),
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

func showServer(chatID int64, msgID int) {
	text := "Server\n\nStatus: working\nOnline"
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

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "Service"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	kb := tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Backup DB", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Ban log", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Restart Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Reset all traffic", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Back", "back")),
	)
	msg.ReplyMarkup = &kb
	botAPI.Send(msg)
}
