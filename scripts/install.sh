#!/bin/bash
set -e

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

echo ""
echo -e "${YELLOW}📱 Step 1: Bot token${NC}"
echo "   Open @BotFather → /newbot or /token"
echo ""
read -rp "   Paste token: " BOT_TOKEN
BOT_TOKEN=$(echo "$BOT_TOKEN" | tr -d '[:space:]')
if [ -z "$BOT_TOKEN" ]; then
    echo -e "${RED}❌ Token cannot be empty${NC}"
    exit 1
fi
echo -e "   ${GREEN}✓ Token saved${NC}"

echo ""
echo -e "${YELLOW}👤 Step 2: Admin Telegram ID${NC}"
echo "   Open @userinfobot → /start"
echo ""
read -rp "   Your ID: " ADMIN_ID
ADMIN_ID=$(echo "$ADMIN_ID" | tr -d '[:space:]')
if [ -z "$ADMIN_ID" ]; then
    echo -e "${RED}❌ ID cannot be empty${NC}"
    exit 1
fi
echo -e "   ${GREEN}✓ ID saved: $ADMIN_ID${NC}"

echo ""
read -rp "   Panel host [Enter for auto]: " PANEL_HOST
[ -z "$PANEL_HOST" ] && PANEL_HOST=$(hostname -f 2>/dev/null || echo "localhost")

ARCH=$(uname -m)
[ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"
echo -e "\n${BLUE}📦 Arch: ${GOARCH}${NC}"

mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"
LATEST_URL=$(curl -s "https://api.github.com/repos/$REPO/releases/latest" \
  | grep "browser_download_url.*linux-$GOARCH\"" | cut -d '"' -f 4)

[ -z "$LATEST_URL" ] && { echo -e "${RED}❌ Release not found${NC}"; exit 1; }

echo -e "${BLUE}📥 Downloading...${NC}"
curl -L "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE"
chmod +x "$INSTALL_DIR/$SERVICE"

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
    echo -e "${GREEN}✅ Config created${NC}"
fi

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
echo ""
