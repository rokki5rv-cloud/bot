#!/bin/bash
set -e

# Цвета
RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
BLUE='\033[0;34m'; CYAN='\033[0;36m'; BOLD='\033[1m'; NC='\033[0m'

REPO="rokki5rv-cloud/bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"
SERVICE="xui-bot"

echo -e "${CYAN}${BOLD}╔══════════════════════════════════════════════╗${NC}"
echo -e "${CYAN}${BOLD}║        xui-bot installer  v1.6.0             ║${NC}"
echo -e "${CYAN}${BOLD}╚══════════════════════════════════════════════╝${NC}"

[ "$EUID" -ne 0 ] && { echo -e "${RED}❌ Run as root${NC}"; exit 1; }

# === Поле 1: токен ===
echo ""
echo -e "${YELLOW}📱 Step 1: Bot token${NC}"
echo "   1. Open @BotFather in Telegram"
echo "   2. /newbot or /token"
echo "   3. Paste token here (format: 123456:AAH...)"
echo ""
while true; do
    read -rp "   Bot token: " BOT_TOKEN
    BOT_TOKEN=$(echo "$BOT_TOKEN" | tr -d '[:space:]')
    if [[ "$BOT_TOKEN" == *":"* ]] && [[ ${#BOT_TOKEN} -gt 20 ]]; then
        echo -e "   ${GREEN}✓ Token format OK${NC}"
        break
    fi
    echo -e "   ${RED}✗ Wrong format. Example: 123456789:AAHxxxxxxxxxxxxxxxx${NC}"
done

# === Поле 2: admin id ===
echo ""
echo -e "${YELLOW}👤 Step 2: Admin Telegram ID${NC}"
echo "   1. Open @userinfobot in Telegram"
echo "   2. Send /start"
echo "   3. Paste your numeric ID"
echo ""
while true; do
    read -rp "   Admin ID: " ADMIN_ID
    ADMIN_ID=$(echo "$ADMIN_ID" | tr -d '[:space:]')
    if [[ -n "$ADMIN_ID" ]] && [[ "$ADMIN_ID" =~ ^[0-9]+$ ]]; then
        echo -e "   ${GREEN}✓ ID format OK${NC}"
        break
    fi
    echo -e "   ${RED}✗ Enter a number (e.g. 987654321) or press Enter to skip${NC}"
done

# === Поле 3: host (опционально) ===
echo ""
read -rp "   Panel host [press Enter for auto]: " PANEL_HOST
[ -z "$PANEL_HOST" ] && PANEL_HOST=$(hostname -f 2>/dev/null || echo "localhost")

# === Архитектура ===
ARCH=$(uname -m)
[ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"
echo ""
echo -e "${BLUE}📦 Arch: ${GOARCH}${NC}"

# === Скачивание ===
mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"
LATEST_URL=$(curl -s "https://api.github.com/repos/$REPO/releases/latest" \
  | grep "browser_download_url.*linux-$GOARCH\"" | cut -d '"' -f 4)

[ -z "$LATEST_URL" ] && { echo -e "${RED}❌ Release not found${NC}"; exit 1; }

echo -e "${BLUE}📥 Downloading...${NC}"
curl -L "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE"
chmod +x "$INSTALL_DIR/$SERVICE"

# === Конфиг (только на сервере, НЕ в git) ===
if [ -f "$CONFIG_DIR/config.yaml" ]; then
    echo -e "${YELLOW}⚠️  config.yaml exists — keeping it${NC}"
else
    cat > "$CONFIG_DIR/config.yaml" << CFGEOF
bot_token: "$BOT_TOKEN"

admin_ids:
  - $ADMIN_ID

database:
  type: "sqlite"
  sqlite:
    path: "/etc/x-ui/x-ui.db"

xray:
  restart_command: "systemctl restart x-ui"

server:
  host: "$PANEL_HOST"
  panel_version: "3.12.0"
CFGEOF
    echo -e "${GREEN}✅ Config created: $CONFIG_DIR/config.yaml${NC}"
fi

# === Systemd ===
cat > /etc/systemd/system/$SERVICE.service << SVCEOF
[Unit]
Description=xui Telegram Bot
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=$INSTALL_DIR
ExecStart=$INSTALL_DIR/$SERVICE
Restart=always
RestartSec=10

[Install]
WantedBy=multi-user.target
SVCEOF

ln -sf "$CONFIG_DIR/config.yaml" "$INSTALL_DIR/config.yaml"

systemctl daemon-reload
systemctl enable $SERVICE
systemctl restart $SERVICE

echo ""
echo -e "${GREEN}${BOLD}╔══════════════════════════════════════════════╗${NC}"
echo -e "${GREEN}${BOLD}║              ✅ Installed!                   ║${NC}"
echo -e "${GREEN}${BOLD}╚══════════════════════════════════════════════╝${NC}"
echo ""
echo -e "  ${CYAN}systemctl status $SERVICE${NC}"
echo -e "  ${CYAN}journalctl -u $SERVICE -f${NC}"
echo -e "  ${CYAN}nano $CONFIG_DIR/config.yaml${NC}  (edit later)"
echo ""
