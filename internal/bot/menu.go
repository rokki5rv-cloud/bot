package bot

import (
	"fmt"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// Главное меню с кнопками навигации
func MainKeyboard() tgbotapi.InlineKeyboardMarkup {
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

func BackKeyboard() tgbotapi.InlineKeyboardMarkup {
	return tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("⬅️ Back", "back"),
		),
	)
}

// Форматирование байт
func FormatBytes(b int64) string {
	const KB, MB, GB, TB = 1024, 1024*1024, 1024*1024*1024, 1024*1024*1024*1024
	switch {
	case b >= TB: return fmt.Sprintf("%.2fTB", float64(b)/TB)
	case b >= GB: return fmt.Sprintf("%.2fGB", float64(b)/GB)
	case b >= MB: return fmt.Sprintf("%.2fMB", float64(b)/MB)
	case b >= KB: return fmt.Sprintf("%.2fKB", float64(b)/KB)
	default: return fmt.Sprintf("%dB", b)
	}
}
