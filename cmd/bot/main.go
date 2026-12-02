package main

import (
	"log"
	"os"
	"time"

	"github.com/rokki5rv-cloud/bot/internal/bot"
	"github.com/rokki5rv-cloud/bot/internal/database"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3"
)

func main() {
	cfg := loadConfig()

	db, err := database.Open(cfg.Database.Sqlite.Path)
	if err != nil {
		log.Fatalf("❌ БД: %v", err)
	}

	botAPI, err := tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil {
		log.Fatalf("❌ Bot: %v", err)
	}
	log.Printf("✅ Авторизован: %s", botAPI.Self.UserName)

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := botAPI.GetUpdatesChan(u)

	for update := range updates {
		// Callback-кнопки
		if update.CallbackQuery != nil {
			handleCallback(botAPI, update.CallbackQuery, cfg, db)
			continue
		}

		// Команды
		if update.Message != nil && update.Message.IsCommand() {
			if !isAdmin(update.Message.From.ID, cfg.AdminIDs) {
				botAPI.Send(tgbotapi.NewMessage(update.Message.Chat.ID, "❌ Нет доступа"))
				continue
			}
			switch update.Message.Command() {
			case "start", "help":
				showMain(botAPI, update.Message.Chat.ID, cfg, db)
			}
			continue
		}

		// Текст (ввод даты)
		if update.Message != nil && update.Message.Text != "" {
			handleTextInput(botAPI, update.Message, cfg, db)
		}
	}
}

func showMain(b *tgbotapi.BotAPI, chatID int64, cfg *Config, db *sql.DB) {
	stats, _ := database.GetStats(db, cfg.Server.Host, cfg.Server.Version)
	text := fmt.Sprintf(
		"<b>🌐 Panel</b>\n\n"+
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
	msg := tgbotapi.NewEditMessageText(chatID, 0, text) // placeholder
	msg.ReplyMarkup = bot.MainKeyboard()
	b.Send(msg)
}

func handleCallback(b *tgbotapi.BotAPI, cb *tgbotapi.CallbackQuery, cfg *Config, db *sql.DB) {
	if !isAdmin(cb.From.ID, cfg.AdminIDs) {
		b.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, "Нет доступа"))
		return
	}
	chatID := cb.Message.Chat.ID
	msgID := cb.Message.MessageID

	switch cb.Data {
	case "back", "upd":
		showMain(b, chatID, cfg, db)
		b.AnswerCallbackQuery(tgbotapi.NewCallback(cb.ID, ""))
	case "srv":
		showServer(b, chatID, msgID, cfg, db)
	case "cli":
		showClientsMenu(b, chatID, msgID)
	case "traf":
		showTrafficMenu(b, chatID, msgID, db)
	case "serv":
		showMaintenanceMenu(b, chatID, msgID)
	case "xray_restart":
		restartXray(b, chatID, msgID, cfg)
	case "traffic_reset":
		resetTraffic(b, chatID, msgID, db)
	case "backup":
		backupDB(b, chatID, msgID, cfg)
	}
}

// Экраны (заглушки — реализуем по одному)
func showServer(b *tgbotapi.BotAPI, chatID int64, msgID int, cfg *Config, db *sql.DB) {
	text := "<b>🖥 Сервер</b>\n\n✅ <b>Состояние:</b> работает\n🟢 <b>Онлайн</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = bot.BackKeyboard()
	b.Send(msg)
}

func showClientsMenu(b *tgbotapi.BotAPI, chatID int64, msgID int) {
	text := "<b>👥 Клиенты</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("👥 Все клиенты", "all_clients")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("➕ Новый клиент", "new_client")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📢 Рассылка", "broadcast")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	b.Send(msg)
}

func showTrafficMenu(b *tgbotapi.BotAPI, chatID int64, msgID int, db *sql.DB) {
	text := "<b>🚦 Трафик</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📊 Топ по трафику", "top_traffic")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⚠️ Скоро конец", "expiring")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	b.Send(msg)
}

func showMaintenanceMenu(b *tgbotapi.BotAPI, chatID int64, msgID int) {
	text := "<b>⚙️ Обслуживание</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("💾 Бэкап БД", "backup")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("📄 Лог банов", "banlog")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("♻️ Restart Xray", "xray_restart")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("🔄 Сбросить весь трафик", "traffic_reset")),
		tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back")),
	)
	b.Send(msg)
}

func restartXray(b *tgbotapi.BotAPI, chatID int64, msgID int, cfg *Config) {
	// exec.Command("sh", "-c", cfg.Xray.RestartCommand)
	text := "<b>♻️ Xray перезапускается...</b>"
	msg := tgbotapi.NewEditMessageText(chatID, msgID, text)
	msg.ReplyMarkup = bot.BackKeyboard()
	b.Send(msg)
}

func resetTraffic(b *tgbotapi.BotAPI, chatID int64, msgID int, db *sql.DB) {
	if err := database.ResetAllTraffic(db); err != nil {
		b.Send(tgbotapi.NewMessage(chatID, "❌ "+err.Error()))
		return
	}
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "✅ <b>Трафик сброшен</b>")
	msg.ReplyMarkup = bot.BackKeyboard()
	b.Send(msg)
}

func backupDB(b *tgbotapi.BotAPI, chatID int64, msgID int, cfg *Config) {
	msg := tgbotapi.NewEditMessageText(chatID, msgID, "💾 <b>Бэкап создан</b>")
	msg.ReplyMarkup = bot.BackKeyboard()
	b.Send(msg)
}

func handleTextInput(b *tgbotapi.BotAPI, m *tgbotapi.Message, cfg *Config, db *sql.DB) {
	// логика ввода даты — как раньше
	_ = time.Now()
}
