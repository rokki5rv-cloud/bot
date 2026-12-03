#!/bin/bash
set -e

# ═══════════════════════════════════════════
#  Если запущен через pipe (curl | bash) —
#  скачать себя в /tmp и перезапустить
# ═══════════════════════════════════════════
if [ ! -t 0 ]; then
    TMP="/tmp/xui-bot-install-$$"
    curl -sSL "https://raw.githubusercontent.com/rokki5rv-cloud/bot/main/scripts/install.sh" -o "$TMP"
    chmod +x "$TMP"
    exec bash "$TMP" "$@"
fi

RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
BLUE='\033[0;34m'; CYAN='\033[0;36m'; BOLD='\033[1m'; NC='\033[0m'

REPO="rokki5rv-cloud/bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"
SERVICE="xui-bot"

show_menu() {
    echo ""
    echo -e "${CYAN}${BOLD}╔══════════════════════════════════════════════╗${NC}"
    echo -e "${CYAN}${BOLD}║        xui-bot installer  v2.2.0             ║${NC}"
    echo -e "${CYAN}${BOLD}╚══════════════════════════════════════════════╝${NC}"
    echo ""
    echo -e "${YELLOW}Выберите действие:${NC}"
    echo "  1) Установить бота"
    echo "  2) Обновить бота"
    echo "  3) Удалить бота"
    echo "  4) Настроить (токен/ID)"
    echo "  5) Выйти"
    echo ""
    read -rp "Ваш выбор [1-5]: " choice
}

install_bot() {
    echo ""
    echo -e "${YELLOW}📥 Установка xui-bot...${NC}"

    [ "$EUID" -ne 0 ] && { echo -e "${RED}❌ Запустите от root${NC}"; return; }

    ARCH=$(uname -m)
    [ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"
    echo -e "${BLUE}📦 Архитектура: ${GOARCH}${NC}"

    mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"

    LATEST_URL=$(curl -s "https://api.github.com/repos/$REPO/releases/latest" \
      | grep "browser_download_url.*linux-$GOARCH\"" | cut -d '"' -f 4)

    [ -z "$LATEST_URL" ] && { echo -e "${RED}❌ Релиз не найден${NC}"; return; }

    echo -e "${BLUE}📥 Скачиваю...${NC}"
    curl -L "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE"
    chmod +x "$INSTALL_DIR/$SERVICE"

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

    echo -e "${GREEN}✅ Бинарник установлен${NC}"
}

update_bot() {
    echo ""
    echo -e "${YELLOW}🔄 Обновление xui-bot...${NC}"

    [ ! -d "$INSTALL_DIR" ] && { echo -e "${RED}❌ Сначала установите (опция 1)${NC}"; return; }

    systemctl stop $SERVICE 2>/dev/null

    ARCH=$(uname -m)
    [ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"

    LATEST_URL=$(curl -s "https://api.github.com/repos/$REPO/releases/latest" \
      | grep "browser_download_url.*linux-$GOARCH\"" | cut -d '"' -f 4)

    [ -z "$LATEST_URL" ] && { echo -e "${RED}❌ Релиз не найден${NC}"; return; }

    curl -L "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE"
    chmod +x "$INSTALL_DIR/$SERVICE"

    systemctl start $SERVICE

    echo -e "${GREEN}✅ Обновлено и запущено${NC}"
}

uninstall_bot() {
    echo ""
    echo -e "${YELLOW}🗑️  Удаление xui-bot...${NC}"
    read -rp "Вы уверены? [y/N]: " confirm

    if [[ "$confirm" =~ ^[Yy]$ ]]; then
        systemctl stop $SERVICE 2>/dev/null
        systemctl disable $SERVICE 2>/dev/null
        rm -f /etc/systemd/system/$SERVICE.service
        rm -rf "$INSTALL_DIR"
        rm -rf "$CONFIG_DIR"
        systemctl daemon-reload
        echo -e "${GREEN}✅ Удалено${NC}"
    else
        echo "Отмена"
    fi
}

configure_bot() {
    echo ""
    echo -e "${YELLOW}⚙️  Настройка xui-bot...${NC}"

    if [ ! -d "$INSTALL_DIR" ]; then
        echo -e "${RED}❌ Сначала установите бота (опция 1)${NC}"
        return
    fi

    echo ""
    echo -e "${YELLOW}📱 Шаг 1: Bot token${NC}"
    echo "   Откройте @BotFather -> /newbot или /token"
    echo ""
    read -rp "   Вставьте токен: " BOT_TOKEN
    BOT_TOKEN=$(echo "$BOT_TOKEN" | tr -d '[:space:]')

    if [ -z "$BOT_TOKEN" ]; then
        echo -e "${RED}❌ Токен не может быть пустым${NC}"
        return
    fi
    echo -e "   ${GREEN}✓ Токен сохранён${NC}"

    echo ""
    echo -e "${YELLOW}👤 Шаг 2: Admin Telegram ID${NC}"
    echo "   Откройте @userinfobot -> /start"
    echo ""
    read -rp "   Ваш ID: " ADMIN_ID
    ADMIN_ID=$(echo "$ADMIN_ID" | tr -d '[:space:]')

    if [ -z "$ADMIN_ID" ]; then
        echo -e "${RED}❌ ID не может быть пустым${NC}"
        return
    fi
    echo -e "   ${GREEN}✓ ID сохранён: $ADMIN_ID${NC}"

    echo ""
    read -rp "   Хост панели [Enter для авто]: " PANEL_HOST
    [ -z "$PANEL_HOST" ] && PANEL_HOST=$(hostname -f 2>/dev/null || echo "localhost")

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

    chmod 600 "$CONFIG_DIR/config.yaml"
    echo -e "${GREEN}✅ Конфиг сохранён: $CONFIG_DIR/config.yaml${NC}"

    echo ""
    read -rp "Запустить бота сейчас? [Y/n]: " start_now
    if [[ ! "$start_now" =~ ^[Nn]$ ]]; then
        systemctl restart $SERVICE
        echo -e "${GREEN}✅ Бот запущен${NC}"
    fi
}

# ═══════════════════════════════════════════
#  ГЛАВНЫЙ ЦИКЛ
# ═══════════════════════════════════════════

# Если конфиг не существует — сразу предложить настройку
NEED_CONFIG=0
if [ ! -f "$CONFIG_DIR/config.yaml" ] && [ -d "$INSTALL_DIR" ]; then
    NEED_CONFIG=1
fi

while true; do
    # После установки бинарника без конфига — сразу в настройку
    if [ "$NEED_CONFIG" -eq 1 ]; then
        echo ""
        echo -e "${YELLOW}⚠️  Бот установлен, но конфиг не найден${NC}"
        echo -e "${YELLOW}⚙️  Переходим к настройке...${NC}"
        configure_bot
        NEED_CONFIG=0
        continue
    fi

    show_menu

    case $choice in
        1) install_bot; NEED_CONFIG=1 ;;
        2) update_bot ;;
        3) uninstall_bot ;;
        4) configure_bot ;;
        5) echo -e "${GREEN}До свидания!${NC}"; exit 0 ;;
        *) echo -e "${RED}Неверный выбор${NC}" ;;
    esac

    echo ""
    read -rp "Нажмите Enter для продолжения..."
done
