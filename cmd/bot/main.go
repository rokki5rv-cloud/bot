package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/rokki5rv-cloud/bot/internal/bot"
	"github.com/rokki5rv-cloud/bot/internal/database"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	BotToken string `yaml:"bot_token"`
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
	if path == "" { path = "config.yaml" }
	
	data, _ := os.ReadFile(path)
	var cfg Config
	yaml.Unmarshal(data, &cfg)
	return &cfg
}

func isAdmin(id int64, ids []int64) bool {
	for _, i := range ids { if i == id { return true } }
	return false
}

func main() {
	cfg := loadConfig()
	adminIDs = cfg.AdminIDs
	
	var err error
	db, err = sql.Open("sqlite3", cfg.Database.Sqlite.Path)
	if err != nil { log.Fatalf("❌ БД: %v", err) }
	
	botAPI, err = tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil { log.Fatalf("❌ Bot: %v", err) }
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
			if !isAdmin(update.Message.From.ID, adminIDs) {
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
		clients, _ := database.SearchClientsByEmail(db, args)
		if len(clients) == 0 {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ Не найдено"))
			return
		}
		// Показываем первого
		showClientInfo(m.Chat.ID, 0, clients[0].Email, cfg)
	}
}

func handleCallback(cb *tgbotapi.CallbackQuery, cfg *Config) {
	if !isAdmin(cb.From.ID, adminIDs) {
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
		showServer(chatID, msgID, cfg)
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
		// Извлекаем email из состояния
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			userState[cb.From.ID] = "awaiting_date:" + email
			botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Введите дату"))
			botAPI.Send(tgbotapi.NewMessage(chatID, 
				"⏳ Введите дату в формате:\n<b>02.02.2027 12:00</b>\nили\n<b>02.02.2027</b>"))
		}
	case data == "reset_traffic":
		if state, ok := userState[cb.From.ID]; ok && strings.HasPrefix(state, "viewing:") {
			email := strings.TrimPrefix(state, "viewing:")
			database.ResetClientTraffic(db, email)
			botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Сброшено"))
			showClientInfo(chatID, msgID, email, cfg)
		}
	case data == "toggle_client":
		// TODO: переключение enable/disable
		botAPI.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "В разработке"))
	}
}

func handleTextInput(m *tgbotapi.Message, cfg *Config) {
	state, ok := userState[m.From.ID]
	if !ok { return }
	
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
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, 
				"❌ Ошибка формата. Введите:\n<b>02.02.2027 12:00</b>"))
			return
		}
		
		dateMs := parsed.UnixMilli()
		if err := database.UpdateClientExpiry(db, email, dateMs); err != nil {
			botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, "❌ "+err.Error()))
			return
		}
		
		delete(userState, m.From.ID)
		botAPI.Send(tgbotapi.NewMessage(m.Chat.ID, 
			fmt.Sprintf("✅ Дата обновлена: %s", parsed.Format("02.01.2006 15:04"))))
		showClientInfo(m.Chat.ID, 0, email, cfg)
	}
}

// === ЭКРАНЫ ===

func showMain(chatID int64, cfg *Config) {
	stats, _ := database.GetStats(db, cfg.Server.Host, cfg.Server.Version)
	text := fmt.Sprintf(
		"<b>🌐 Panel › Main</b>\n\n"+
			"🖥 <b>Хост:</b> %s\n"+
			"🚀 <b>Версия X-UI:</b> %s\n"+
			"📡 <b>Inbounds:</b> %d\n"+
			"👥 <b>Clients:</b> %d\n"+
			"🌍 <b>Онлайн:</b> %d\n"+
			"🚦 <b>Трафик:</b> %s (↑%s, ↓%s)",
		stats.Host, stats.Version, stats.Inbounds, stats.Clients, stats.Online,
		bot.FormatBytes(stats.TrafficUp+stats.TrafficDown),
		bot.FormatBytes(stats.TrafficUp), bot.FormatBytes(stats.TrafficDown),
	)
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	msg.ReplyMarkup = bot.MainKeyboard()
	botAPI.Send(msg)
}

func showClientInfo(chatID int64, msgID int, email string, cfg *Config) {
	client, err := database.GetClientByEmail(db, email)
	if err != nil {
		botAPI.Send(tgbotapi.NewMessage(chatID, "❌ Клиент не найден"))
		return
	}
	
	// Сохраняем состояние для кнопок
	userState[chatID] = "viewing:" + email
	
	status := "✅ Да"
	if !client.Enable { status = "❌ Нет" }
	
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
	
	total := "∞ Безлимит"
	if client.TotalGB > 0 {
		total = fmt.Sprintf("%s / %s", 
			bot.FormatBytes(client.Up+client.Down), 
			bot.FormatBytes(client.TotalGB))
	} else {
		total = fmt.Sprintf("↑%s ↓%s / ∞", 
			bot.FormatBytes(client.Up), bot.FormatBytes(client.Down))
	}
	
	text := fmt.Sprintf(
		"<b>📱 Panel › Client</b>\n\n"+
			"📧 <b>Email:</b> %s\n"+
			"🔗 <b>Inbounds:</b> %s\n"+
			"🚩 <b>Активен:</b> %s\n"+
			"🌐 <b>Статус:</b> Не в сети\n"+
			"💡 <b>Активен:</b> %s\n"+
			"📅 <b>Дата окончания:</b> %s\n"+
			"⬆️ <b>Загрузка:</b> %s\n"+
			"⬇️ <b>Загрузка:</b> %s\n"+
			"📊 <b>Всего:</b> %s",
		client.Email, client.Inbound, status, status, expiry,
		bot.FormatBytes(client.Up), bot.FormatBytes(client.Down), total,
	)
	
	if msgID > 0 {
		msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = clientKeyboard(email)
		botAPI.Send(msg)
	} else {
		msg := tgbotapi.NewMessage(chatID, text)
		msg.ParseMode = "HTML"
		msg.ReplyMarkup = clientKeyboard(email)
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

// Заглушки для других экранов
func showServer(chatID int64, msgID int, cfg *Config) {
	text := "<b>🖥 Сервер</b>\n\n✅ <b>Состояние:</b> работает\n🟢 <b>Онлайн</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = bot.BackKeyboard()
	botAPI.Send(msg)
}

func showClientsMenu(chatID int64, msgID int) {
	text := "<b>👥 Клиенты</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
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
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📊 Топ по трафику", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⚠️ Скоро конец", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	botAPI.Send(msg)
}

func showMaintenanceMenu(chatID int64, msgID int) {
	text := "<b>⚙️ Обслуживание</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("💾 Бэкап БД", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📄 Лог банов", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("♻️ Restart Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔄 Сбросить весь трафик", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	botAPI.Send(msg)
}
