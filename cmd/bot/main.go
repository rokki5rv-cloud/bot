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
		log.Fatalf("❌ Config: %v", err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		log.Fatalf("❌ YAML: %v", err)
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

func main() {
	cfg := loadConfig()
	adminIDs = cfg.AdminIDs

	var err error
	db, err = sql.Open("sqlite3", cfg.Database.Sqlite.Path)
	if err != nil {
		log.Fatalf("❌ БД: %v", err)
	}
	if err := db.Ping(); err != nil {
		log.Fatalf("❌ БД ping: %v", err)
	}
	log.Printf("✅ БД: %s", cfg.Database.Sqlite.Path)

	botAPI, err = tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil {
		log.Fatalf("❌ Bot: %v", err)
	}
	log.Printf("✅ Авторизован: %s", botAPI.Self.UserName)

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
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "⚠️ /search <email>"))
			return
		}
		clients, err := searchClients(args)
		if err != nil || len(clients) == 0 {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Не найдено"))
			return
		}
		showClientInfo(m.Chat.ID, 0, clients[0].Email, cfg)
	}
}

func handleCallback(cb *tgbotapi.CallbackQuery, cfg *Config) {
	if !isAdmin(cb.From.ID) {
		botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Нет доступа"))
		return
	}

	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID
	data := cb.Data

	switch {
	case data == "back" || data == "upd":
		showMain(chatID, cfg)
	case data == "srv":
		showServer(chatID, msgID)
	case data == "cli":
		showClientsMenu(chatID, msgID)
	case data == "traf":
		showTrafficMenu(chatID, msgID)
	case data == "serv":
		showMaintenanceMenu(chatID, msgID)
	case strings.HasPrefix(data, "client:"):
		email := strings.TrimPrefix(data, "client:")
		showClientInfo(chatID, msgID, email, cfg)
	case data == "reset_date":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			userState[cb.From.ID] = "awaiting_date:" + email
			botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Введите дату"))
			botAPI.Send(tgbotapi.NewMessage(chatID, "⏳ Введите дату:\n<b>02.02.2027 12:00</b>\nили\n<b>02.02.2027</b>"))
		}
	case data == "reset_traffic":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			db.Exec("UPDATE xray_client_stats SET up=0, down=0 WHERE email=?", email)
			botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Сброшено"))
			showClientInfo(chatID, msgID, email, cfg)
		}
	case data == "toggle_client":
		botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "В разработке"))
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
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Ошибка формата. Введите:\n<b>02.02.2027 12:00</b>"))
			return
		}

		dateMs := parsed.UnixMilli()
		_, err = db.Exec("UPDATE xray_client_stats SET expiry_time=? WHERE email=?", dateMs, email)
		if err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ "+err.Error()))
			return
		}

		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, fmt.Sprintf("✅ Дата обновлена: %s", parsed.Format("02.01.2006 15:04"))))
		showClientInfo(m.Chat.ID, 0, email, cfg)
	}
}

func showMain(chatID int64, cfg *Config) {
	var inbounds, clients, online int
	var up, down int64
	db.QueryRow("SELECT COUNT(*) FROM xray_inbounds WHERE enable=1").Scan(&inbounds)
	db.QueryRow("SELECT COUNT(*) FROM xray_client_stats").Scan(&clients)
	db.QueryRow("SELECT COUNT(*) FROM xray_online_clients").Scan(&online)
	db.QueryRow("SELECT COALESCE(SUM(up),0), COALESCE(SUM(down),0) FROM xray_inbounds").Scan(&up, &down)

	text := fmt.Sprintf("<b>🌐 Panel › Main</b>\n\n🖥 <b>Хост:</b> %s\n🚀 <b>Версия:</b> %s\n📡 <b>Inbounds:</b> %d\n👥 <b>Clients:</b> %d\n🌍 <b>Онлайн:</b> %d\n🚦 <b>Трафик:</b> %s (↑%s, ↓%s)",
		cfg.Server.Host, cfg.Server.Version, inbounds, clients, online,
		FormatBytes(up+down), FormatBytes(up), FormatBytes(down))

	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = &mainKeyboard()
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
			tgbotapi.NewInlineKeyboardButtonData("🔄 Обновить", "upd"),
		),
	)
}

func backKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back"),
		),
	)
}

func showClientInfo(chatID int64, msgID int, email string, cfg *Config) {
	var cEmail, inbound string
	var enable bool
	var expiryTime, totalGB, up, down int64

	err := db.QueryRow("SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, i.remark FROM xray_client_stats c LEFT JOIN xray_inbounds i ON c.inbound_id=i.id WHERE c.email=?", email).
		Scan(&cEmail, &enable, &expiryTime, &totalGB, &up, &down, &inbound)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}

	userState[chatID] = "viewing:" + email

	status := "✅ Да"
	if !enable {
		status = "❌ Нет"
	}

	expiry := "∞ Безлимит"
	if expiryTime > 0 {
		t := time.Unix(expiryTime/1000, 0)
		if t.Before(time.Now()) {
			expiry = fmt.Sprintf("❌ Истёк (%s)", t.Format("02.01.2006"))
		} else {
			days := int(time.Until(t).Hours() / 24)
			expiry = fmt.Sprintf("%s (ост. %d дн.)", t.Format("02.01.2006"), days)
		}
	}

	total := "∞ Безлимит"
	if totalGB > 0 {
		total = fmt.Sprintf("%s / %s", FormatBytes(up+down), FormatBytes(totalGB))
	} else {
		total = fmt.Sprintf("↑%s ↓%s / ∞", FormatBytes(up), FormatBytes(down))
	}

	text := fmt.Sprintf("<b>📱 Panel › Client</b>\n\n📧 <b>Email:</b> %s\n🔗 <b>Inbounds:</b> %s\n🚩 <b>Активен:</b> %s\n🌐 <b>Статус:</b> Не в сети\n💡 <b>Активен:</b> %s\n📅 <b>Дата окончания:</b> %s\n⬆️ <b>Загрузка:</b> %s\n⬇️ <b>Загрузка:</b> %s\n📊 <b>Всего:</b> %s",
		cEmail, inbound, status, status, expiry, FormatBytes(up), FormatBytes(down), total)

	if msgID > 0 {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = &clientKeyboard(email)
		botAPI.Send(msg)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = &clientKeyboard(email)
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
			tgbotapi.NewInlineKeyboardButtonData("📅 Изменить дату окончания", "reset_date"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("📋 Лог IP", "log_ip"),
			tgbotapi.NewInlineKeyboardButtonData("🔢 Лимит IP", "limit_ip"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("🔗 Links", "links"),
			tgbotapi.NewInlineKeyboardButtonData("📱 QR code", "qr"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⚡ Вкл./Выкл.", "toggle_client"),
		),
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back"),
		),
	)
}

func showServer(chatID int64, msgID int) {
	text := "<b>🖥 Сервер</b>\n\n✅ <b>Состояние:</b> работает\n🟢 <b>Онлайн</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = &backKeyboard()
	botAPI.Send(msg)
}

func showClientsMenu(chatID int64, msgID int) {
	text := "<b>👥 Клиенты</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = &tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("👥 Все клиенты", "all_clients")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("➕ Новый клиент", "new_client")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📢 Рассылка", "broadcast")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	botAPI.Send(msg)
}

func showTrafficMenu(chatID int64, msgID int) {
	text := "<b>🚦 Трафик</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = &tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📊 Топ по трафику", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⚠️ Скоро конец", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	botAPI.Send(msg)
}

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "<b>⚙️ Обслуживание</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = &tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("💾 Бэкап БД", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📄 Лог банов", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("♻️ Restart Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔄 Сбросить весь трафик", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	botAPI.Send(msg)
}

func searchClients(query string) ([]map[string]interface{}, error) {
	rows, err := db.Query("SELECT email FROM xray_client_stats WHERE email LIKE ? LIMIT 20", "%"+query+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var clients []map[string]interface{}
	for rows.Next() {
		var email string
		if rows.Scan(&email) == nil {
			clients = append(clients, map[string]interface{}{"email": email})
		}
	}
	return clients, nil
}
