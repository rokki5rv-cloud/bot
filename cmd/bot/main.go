package main

import (
	"log"
	"os"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"gopkg.in/yaml.v3"
)

type Config struct {
	BotToken string `yaml:"bot_token"`
}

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

func main() {
	// Пытаемся загрузить конфиг из файла
	cfg, err := loadConfig("config.yaml")
	if err != nil {
		log.Printf("Не удалось загрузить config.yaml: %v", err)
		log.Println("Используем TELEGRAM_TOKEN из переменной окружения")
		
		token := os.Getenv("TELEGRAM_TOKEN")
		if token == "" {
			log.Fatal("Укажите TELEGRAM_TOKEN в config.yaml или переменной окружения")
		}
		
		cfg = &Config{BotToken: token}
	}

	bot, err := tgbotapi.NewBotAPI(cfg.BotToken)
	if err != nil {
		log.Panic(err)
	}

	bot.Debug = false
	log.Printf("Authorized on account %s", bot.Self.UserName)

	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	updates := bot.GetUpdatesChan(u)

	for update := range updates {
		if update.Message != nil {
			msg := tgbotapi.NewMessage(update.Message.Chat.ID, "Привет! Я независимый бот для 3x-ui. 🚀")
			bot.Send(msg)
		}
	}
}
