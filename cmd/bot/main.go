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

func main() {
	// Загрузка конфига (для теста берём токен из переменной окружения или файла)
	token := os.Getenv("TELEGRAM_TOKEN")
	if token == "" {
		log.Fatal("Укажите TELEGRAM_TOKEN в переменных окружения или config.yaml")
	}

	bot, err := tgbotapi.NewBotAPI(token)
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
