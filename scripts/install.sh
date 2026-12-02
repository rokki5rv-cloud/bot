#!/bin/bash
set -e

# Цвета
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m'

REPO="rokki5rv-cloud/bot"
BINARY_NAME="xui-bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"
SERVICE_NAME="xui-bot"

echo -e "${CYAN}╔════════════════════════════════════════════╗${NC}"
echo -e "${CYAN}║     Установка xui Telegram Bot v1.2.0      ║${NC}"
echo -e "${CYAN}╚════════════════════════════════════════════╝${NC}"
echo ""

# Проверка root
if [ "$EUID" -ne 0 ]; then
    echo -e "${RED}❌ Запустите от root (sudo bash install.sh)${NC}"
    exit 1
fi

# Меню ввода токена
echo -e "${YELLOW}📱 Шаг 1: Настройка Telegram бота${NC}"
echo ""
echo "1. Откройте @BotFather в Telegram"
echo "2. Отправьте /newbot и следуйте инструкциям"
echo "3. Скопируйте токен (формат: 123456789:ABC...)"
echo ""
read -p "Вставьте токен бота: " BOT_TOKEN

if [ -z "$BOT_TOKEN" ]; then
    echo -e "${RED}❌ Токен не может быть пустым${NC}"
    exit 1
fi

echo ""
echo -e "${YELLOW}👤 Шаг 2: Настройка администратора${NC}"
echo ""
echo "1. Откройте @userinfobot в Telegram"
echo "2. Отправьте /start"
echo "3. Скопируйте ваш ID (число)"
echo ""
read -p "Введите ваш Telegram ID: " ADMIN_ID

if [ -z "$ADMIN_ID" ]; then
    echo -e "${RED}❌ ID не может быть пустым${NC}"
    exit 1
fi

# Проверка архитектуры
ARCH=$(uname -m)
case $ARCH in
    x86_64)  GOARCH="amd64" ;;
    aarch64) GOARCH="arm64" ;;
    *)       echo -e "${RED}❌ Неподдерживаемая архитектура: $ARCH${NC}"; exit 1 ;;
esac

echo ""
echo -e "${BLUE}📦 Архитектура: ${GOARCH}${NC}"
echo -e "${BLUE}📥 Загрузка последней версии...${NC}"

# Создание директорий
mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"

# Скачивание
LATEST_URL=$(curl -s "https://api.github.com/repos/$REPO/releases/latest" | grep "browser_download_url.*linux-$GOARCH\"" | cut -d '"' -f 4)

if [ -z "$LATEST_URL" ]; then
    echo -e "${RED}❌ Релиз не найден. Проверьте: https://github.com/$REPO/releases${NC}"
    exit 1
fi

curl -L "$LATEST_URL" -o "/tmp/$BINARY_NAME"
chmod +x "/tmp/$BINARY_NAME"
mv "/tmp/$BINARY_NAME" "$INSTALL_DIR/$BINARY_NAME"

echo -e "${GREEN}✅ Бинарник установлен${NC}"

# Создание конфига
cat > "$CONFIG_DIR/config.yaml" << CFGEOF
bot_token: "$BOT_TOKEN"

admin_ids:
  - $ADMIN_ID

database:
  type: "sqlite"
  sqlite:
    path: "/etc/x-ui/db/x-ui.db"

xray:
  config_path: "/usr/local/x-ui/bin/config.json"
  restart_command: "systemctl restart x-ui"

server:
  address: "localhost"
  port: 443
CFGEOF

echo -e "${GREEN}✅ Конфигурация создана${NC}"

# Симлинк
ln -sf "$CONFIG_DIR/config.yaml" "$INSTALL_DIR/config.yaml"

# Systemd сервис
cat > /etc/systemd/system/$SERVICE_NAME.service << SVCEOF
[Unit]
Description=xui Telegram Bot
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/$BINARY_NAME
Restart=always
RestartSec=10
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
SVCEOF

systemctl daemon-reload
systemctl enable $SERVICE_NAME

echo ""
echo -e "${CYAN}╔════════════════════════════════════════════╗${NC}"
echo -e "${CYAN}║          ✅ Установка завершена!           ║${NC}"
echo -e "${CYAN}╚════════════════════════════════════════════╝${NC}"
echo ""
echo -e "${GREEN}📝 Следующие шаги:${NC}"
echo ""
echo "  1. Запустить бота:"
echo -e "     ${CYAN}systemctl start $SERVICE_NAME${NC}"
echo ""
echo "  2. Проверить статус:"
echo -e "     ${CYAN}systemctl status $SERVICE_NAME${NC}"
echo ""
echo "  3. Просмотр логов:"
echo -e "     ${CYAN}journalctl -u $SERVICE_NAME -f${NC}"
echo ""
echo "  4. Открыть бота в Telegram:"
echo -e "     ${CYAN}https://t.me/$(echo $BOT_TOKEN | cut -d: -f1 | sed 's/[0-9]*//')${NC}"
echo ""
echo -e "${YELLOW}⚠️  Для удаления выполните:${NC}"
echo "  curl -sSL https://raw.githubusercontent.com/$REPO/main/scripts/uninstall.sh | bash"
echo ""
