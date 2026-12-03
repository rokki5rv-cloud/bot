# 🤖 xui-bot

Telegram-бот для управления панелью **3x-ui** (v3.12.0+).

## 🚀 Возможности

- 📊 Мониторинг сервера (CPU, RAM, Uptime) с прогресс-барами
- 👥 Управление клиентами: поиск, вкл/выкл, дата, трафик, IP
- 🔗 Ссылки подключения (vless) и QR-коды
- 💾 Бэкап базы данных
- ♻️ Перезапуск Xray
- 📢 Рассылка и создание клиентов (в разработке)

## 📋 Требования

- Linux (x86_64 или arm64)
- Root-доступ
- 3x-ui панель v3.12.0+
- Telegram-бот через @BotFather

## 🛠️ Установка

    curl -sSL https://raw.githubusercontent.com/rokki5rv-cloud/bot/main/scripts/install.sh | bash

Скрипт предложит меню:
1. Установить бота
2. Обновить бота
3. Удалить бота
4. Настроить (токен/ID)
5. Выйти

После установки выберите **4) Настроить** для ввода токена и admin ID.

## 📱 Команды

| Команда | Описание |
|---------|----------|
| /start | Главное меню |
| /search <email> | Поиск клиента |
| /status | Статус бота |
| /ping | Проверка БД |

## 🔐 Безопасность

- Токен и admin_id хранятся только на сервере (/etc/xui-bot/config.yaml)
- .gitignore блокирует коммит секретов
- Авторизация по Telegram ID

## 🗑️ Удаление

    systemctl stop xui-bot
    systemctl disable xui-bot
    rm /etc/systemd/system/xui-bot.service
    rm -rf /opt/xui-bot /etc/xui-bot
    systemctl daemon-reload

## 📄 Лицензия

MIT
