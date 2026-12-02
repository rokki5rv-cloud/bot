package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	_ "github.com/mattn/go-sqlite3"
	"gopkg.in/yaml.v3"
)

type Config struct {
	BotToken string `yaml:"bot_token"`
	AdminIDs []int  `yaml:"admin_ids"`
	Database struct {
		Type   string `yaml:"type"`
		Sqlite struct {
			Path string `yaml:"path"`
		} `yaml:"sqlite"`
	} `yaml:"database"`
}

var (
	db        *sql.DB
	bot       *tgbotapi.BotAPI
	adminIDs  []int
	userState = make(map[int64]string)
)

func loadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func isAdmin(userID int) bool {
	for _, id := range adminIDs {
		if id == userID {
			return true
		}
	}
	return false
}

func initDB(path string) error {
	var err error
	db, err = sql.Open("sqlite3", path)
	if err != nil {
		return err
	}
	return db.Ping()
}

func getClients() ([]map[string]interface{}, error) {
	query := `
		SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, i.remark as inbound_name
		FROM xray_client_stats c
		LEFT JOIN xray_inbounds i ON c.inbound_id = i.id
		ORDER BY c.email
	`
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clients []map[string]interface{}
	for rows.Next() {
		var email string
		var enable bool
		var expiryTime, totalGB, up, down int64
		var inboundName sql.NullString

		err := rows.Scan(&email, &enable, &expiryTime, &totalGB, &up, &down, &inboundName)
		if err != nil {
			continue
		}

		client := map[string]interface{}{
			"email":       email,
			"enable":      enable,
			"expiry_time": expiryTime,
			"total_gb":    totalGB,
			"up":          up,
			"down":        down,
			"inbound":     inboundName.String,
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func searchClient(email string) (map[string]interface{}, error) {
	query := `
		SELECT c.email, c.enable, c.expiry_time, c.total_gb, c.up, c.down, i.remark as inbound_name
		FROM xray_client_stats c
		LEFT JOIN xray_inbounds i ON c.inbound_id = i.id
		WHERE c.email LIKE ?
	`
	rows, err := db.Query(query, "%"+email+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if rows.Next() {
		var clientEmail string
		var enable bool
		var expiryTime, totalGB, up, down int64
		var inboundName sql.NullString

		err := rows.Scan(&clientEmail, &enable, &expiryTime, &totalGB, &up, &down, &inboundName)
		if err != nil {
			return nil, err
		}

		return map[string]interface{}{
			"email":       clientEmail,
			"enable":      enable,
			"expiry_time": expiryTime,
			"total_gb":    totalGB,
			"up":          up,
			"down":        down,
			"inbound":     inboundName.String,
		}, nil
	}
	return nil, fmt.Errorf("клиент не найден")
}

func formatBytes(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)
	switch {
	case bytes >= TB:
		return fmt.Sprintf("%.2f TB", float64(bytes)/TB)
	case bytes >= GB:
		return fmt.Sprintf("%.2f GB", float64(bytes)/GB)
	case bytes >= MB:
		return fmt.Sprintf("%.2f MB", float64(bytes)/MB)
	case bytes >= KB:
		return fmt.Sprintf("%.2f KB", float64(bytes)/KB)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

func formatExpiry(expiryTime int64) string {
	if expiryTime == 0 {
		return "∞ (бессрочно)"
	}
	t := time.Unix(expiryTime/1000, 0)
	if t.Before(time.Now()) {
		return fmt.Sprintf("❌ Истёк (%s)", t.Format("02.01.2006 15:04"))
	}
	days := int(time.Until(t).Hours() / 24)
	return fmt.Sprintf("%s (осталось %d дн.)", t.Format("02.01.2006 15:04"), days)
}

func sendNotice(chatID int64, text string) {
	msg := tgbotapi.NewMessage(chatID, text)
	msg.ParseMode = "HTML"
	bot.Send(msg)
}

func handleStart(chatID int64) {
	text := "👋 <b>Привет, администратор!</b>\n\n"
	text += "Я бот для управления панелью 3x-ui.\n\n"
	text += "<b>Доступные команды:</b>\n"
	text += "/clients - список всех клиентов\n"
	text += "/search <email> - поиск клиента\n"
	text += "/reset_date <email> - сбросить дату expiration\n"
	text += "/stats - статистика сервера\n"
	text += "/help - эта справка"
	sendNotice(chatID, text)
}

func handleClients(chatID int64) {
	clients, err := getClients()
	if err != nil {
		sendNotice(chatID, fmt.Sprintf("❌ Ошибка получения клиентов: %v", err))
		return
	}
	if len(clients) == 0 {
		sendNotice(chatID, "📭 Клиенты не найдены")
		return
	}
	text := fmt.Sprintf("📊 <b>Клиенты (%d):</b>\n\n", len(clients))
	for i, client := range clients {
		if i >= 20 {
			text += "\n... и ещё " + strconv.Itoa(len(clients)-20)
			break
		}
		email := client["email"].(string)
		enable := client["enable"].(bool)
		expiryTime := client["expiry_time"].(int64)
		totalGB := client["total_gb"].(int64)
		up := client["up"].(int64)
		down := client["down"].(int64)
		status := "✅"
		if !enable {
			status = "❌"
		}
		text += fmt.Sprintf("%s <b>%s</b>\n", status, email)
		text += fmt.Sprintf("   📤↑ %s | 📥↓ %s\n", formatBytes(up), formatBytes(down))
		if totalGB > 0 {
			text += fmt.Sprintf("   📦 Лимит: %s\n", formatBytes(totalGB))
		}
		text += fmt.Sprintf("   ⏰ %s\n\n", formatExpiry(expiryTime))
	}
	sendNotice(chatID, text)
}

func handleSearch(chatID int64, email string) {
	if email == "" {
		sendNotice(chatID, "⚠️ Использование: /search <email>")
		return
	}
	client, err := searchClient(email)
	if err != nil {
		sendNotice(chatID, fmt.Sprintf("❌ %v", err))
		return
	}
	emailStr := client["email"].(string)
	enable := client["enable"].(bool)
	expiryTime := client["expiry_time"].(int64)
	totalGB := client["total_gb"].(int64)
	up := client["up"].(int64)
	down := client["down"].(int64)
	inbound := client["inbound"].(string)
	status := "✅ Активен"
	if !enable {
		status = "❌ Отключён"
	}
	text := fmt.Sprintf("🔍 <b>Результат поиска:</b>\n\n")
	text += fmt.Sprintf("<b>Email:</b> %s\n", emailStr)
	text += fmt.Sprintf("<b>Статус:</b> %s\n", status)
	text += fmt.Sprintf("<b>Inbound:</b> %s\n", inbound)
	text += fmt.Sprintf("<b>Трафик:</b> ↑ %s / ↓ %s\n", formatBytes(up), formatBytes(down))
	if totalGB > 0 {
		text += fmt.Sprintf("<b>Лимит:</b> %s\n", formatBytes(totalGB))
	}
	text += fmt.Sprintf("<b>Истекает:</b> %s\n", formatExpiry(expiryTime))
	sendNotice(chatID, text)
}

func handleResetDate(chatID int64, email string, userID int64) {
	if email == "" {
		sendNotice(chatID, "⚠️ Использование: /reset_date <email>")
		return
	}
	_, err := searchClient(email)
	if err != nil {
		sendNotice(chatID, fmt.Sprintf("❌ %v", err))
		return
	}
	userState[userID] = "awaiting_custom_date:" + email
	sendNotice(chatID, "⏳ Введите точную дату и время в формате:\n<b>02.02.2027 12:00</b>\n\nИли только дату:\n<b>02.02.2027</b>")
}

func handleTextMessage(chatID int64, text string, userID int64) {
	state, exists := userState[userID]
	if !exists {
		sendNotice(chatID, "⚠️ Неизвестная команда. Используйте /help")
		return
	}
	if strings.HasPrefix(state, "awaiting_custom_date:") {
		email := strings.TrimPrefix(state, "awaiting_custom_date:")
		input := strings.TrimSpace(text)
		var parsedDate time.Time
		var err error
		parsedDate, err = time.Parse("02.01.2006 15:04", input)
		if err != nil {
			parsedDate, err = time.Parse("02.01.2006", input)
			if err == nil {
				parsedDate = parsedDate.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			}
		}
		if err != nil {
			sendNotice(chatID, "❌ Ошибка формата. Введите дату как:\n<b>02.02.2027 12:00</b>\nили\n<b>02.02.2027</b>")
			return
		}
		dateMs := parsedDate.UnixMilli()
		query := "UPDATE xray_client_stats SET expiry_time = ? WHERE email = ?"
		_, err = db.Exec(query, dateMs, email)
		if err != nil {
			sendNotice(chatID, fmt.Sprintf("❌ Ошибка обновления: %v", err))
			return
		}
		delete(userState, userID)
		text := fmt.Sprintf("✅ Дата успешно обновлена!\n\n<b>Email:</b> %s\n<b>Новая дата:</b> %s", email, parsedDate.Format("02.01.2006 15:04"))
		sendNotice(chatID, text)
		handleSearch(chatID, email)
	}
}

func main() {
	configPath := os.Getenv("XUI_BOT_CONFIG")
	if configPath == "" {
		configPath = "config.yaml"
	}
	var token string
	cfg, err := loadConfig(configPath)
	if err == nil && cfg.BotToken != "" {
		token = cfg.BotToken
		adminIDs = cfg.AdminIDs
		log.Printf("✅ Токен загружен из %s", configPath)
		log.Printf("👥 Администраторы: %v", adminIDs)
	} else {
		log.Printf("⚠️  Не удалось загрузить %s: %v", configPath, err)
		token = os.Getenv("TELEGRAM_TOKEN")
	}
	if token == "" {
		log.Fatal("❌ Токен не найден")
	}
	if len(adminIDs) == 0 {
		log.Fatal("❌ Не указаны admin_ids")
	}
	dbPath := cfg.Database.Sqlite.Path
	if dbPath == "" {
		dbPath = "/etc/x-ui/db/x-ui.db"
	}
	if err := initDB(dbPath); err != nil {
		log.Printf("⚠️  БД недоступна: %v", err)
	} else {
		log.Printf("✅ БД подключена: %s", dbPath)
	}
	var err2 error
	bot, err2 = tgbotapi.NewBotAPI(token)
	if err2 != nil {
		log.Fatalf("❌ Ошибка инициализации бота: %v", err2)
	}
	bot.Debug = false
	log.Printf("✅ Бот авторизован: %s", bot.Self.UserName)
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := bot.GetUpdatesChan(u)
	for update := range updates {
		if update.Message != nil {
			if !isAdmin(update.Message.From.ID) {
				log.Printf("⚠️  Попытка доступа: %d", update.Message.From.ID)
				msg := tgbotapi.NewMessage(update.Message.Chat.ID, "❌ У вас нет доступа")
				bot.Send(msg)
				continue
			}
			if update.Message.Text != "" && update.Message.Command() == "" {
				handleTextMessage(update.Message.Chat.ID, update.Message.Text, update.Message.From.ID)
				continue
			}
			switch update.Message.Command() {
			case "start":
				handleStart(update.Message.Chat.ID)
			case "help":
				text := "📋 <b>Доступные команды:</b>\n\n"
				text += "/clients - список всех клиентов\n"
				text += "/search <email> - поиск клиента\n"
				text += "/reset_date <email> - сбросить дату expiration\n"
				text += "/stats - статистика сервера\n"
				text += "/help - эта справка"
				sendNotice(update.Message.Chat.ID, text)
			case "clients":
				handleClients(update.Message.Chat.ID)
			case "search":
				args := update.Message.CommandArguments()
				handleSearch(update.Message.Chat.ID, args)
			case "reset_date":
				args := update.Message.CommandArguments()
				handleResetDate(update.Message.Chat.ID, args, update.Message.From.ID)
			case "stats":
				text := "📊 <b>Статистика сервера:</b>\n\n"
				text += "Функция в разработке..."
				sendNotice(update.Message.Chat.ID, text)
			default:
				if update.Message.Command() != "" {
					sendNotice(update.Message.Chat.ID, "⚠️ Неизвестная команда. Используйте /help")
				}
			}
		}
	}
}
