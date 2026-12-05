#!/bin/bash
set -euo pipefail

# ═══════════════════════════════════════════
#  xui-bot installer — единая точка входа
#  Установка, обновление, настройка
# ═══════════════════════════════════════════

REPO="rokki5rv-cloud/bot"
BIN_NAME="xui-bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"
SERVICE_FILE="/etc/systemd/system/xui-bot.service"
DB_PATH="/etc/x-ui/x-ui.db"

# Цвета
RED='\033[0;31m'; GREEN='\033[0;32m'; BLUE='\033[0;34m'; NC='\033[0m'

log_ok()   { echo -e "$(date '+%H:%M:%S') ${GREEN}✅ $1${NC}"; }
log_err()  { echo -e "$(date '+%H:%M:%S') ${RED}❌ $1${NC}"; }
log_info() { echo -e "$(date '+%H:%M:%S') ${BLUE}ℹ️  $1${NC}"; }

# Автоопределение архитектуры
detect_arch() {
    case "$(uname -m)" in
        x86_64|amd64) echo "amd64" ;;
        aarch64|arm64) echo "arm64" ;;
        *) log_err "Неподдерживаемая архитектура: $(uname -m)"; exit 1 ;;
    esac
}

# Получить версию из GitHub API
get_latest_version() {
    local v
    v=$(curl -sf "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null \
        | grep '"tag_name"' | sed -E 's/.*"v?([^"]+)".*/\1/')
    echo "${v:-unknown}"
}

# Скачать бинарник
download_binary() {
    local arch="$1"
    local url="https://github.com/${REPO}/releases/latest/download/${BIN_NAME}-linux-${arch}"
    log_info "Скачиваю ${url}..."
    curl -fSL -o "${INSTALL_DIR}/${BIN_NAME}" "$url"
    chmod +x "${INSTALL_DIR}/${BIN_NAME}"
    log_ok "Бинарник скачан"
}

# Создать systemd сервис
create_service() {
    cat > "$SERVICE_FILE" << EOF
[Unit]
Description=xui Telegram Bot
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=${INSTALL_DIR}
ExecStart=${INSTALL_DIR}/${BIN_NAME}
Restart=always
RestartSec=10
Environment=XUI_BOT_CONFIG=${CONFIG_DIR}/config.yaml

[Install]
WantedBy=multi-user.target
EOF
    systemctl daemon-reload
    log_ok "Systemd сервис создан"
}

# Меню
show_menu() {
    local ver
    ver=$(get_latest_version)
    echo ""
    echo "╔══════════════════════════════════════╗"
    echo "║     xui-bot installer  v${ver}      ║"
    echo "╚══════════════════════════════════════╝"
    echo ""
    echo "Выберите действие:"
    echo "  1) Установить бота"
    echo "  2) Обновить бота"
    echo "  3) Удалить бота"
    echo "  4) Настроить (токен/ID)"
    echo "  5) Выйти"
    echo ""
}

# Установка
do_install() {
    log_info "🚀 Установка xui-bot..."
    
    mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"
    
    local arch
    arch=$(detect_arch)
    download_binary "$arch"
    create_service
    
    # Создать дефолтный config если нет
    if [ ! -f "${CONFIG_DIR}/config.yaml" ]; then
        cat > "${CONFIG_DIR}/config.yaml" << EOF
bot_token: ""
admin_ids: []
database:
  type: sqlite
  sqlite:
    path: ${DB_PATH}
xray:
  restart_command: systemctl restart x-ui
server:
  host: ""
  panel_version: v3.12.0
server_ips: {}
language: ru
EOF
        log_ok "Создан ${CONFIG_DIR}/config.yaml — отредактируйте через пункт 4"
    fi
    
    systemctl enable xui-bot
    systemctl start xui-bot
    log_ok "✅ Установка завершена. Настройте токен через пункт 4"
}

# Обновление
do_update() {
    log_info "🔄 Обновление xui-bot..."
    
    local arch
    arch=$(detect_arch)
    
    systemctl stop xui-bot 2>/dev/null || true
    download_binary "$arch"
    systemctl start xui-bot
    
    log_ok "✅ Обновление завершено"
}

# Удаление
do_uninstall() {
    log_info "🗑 Удаление xui-bot..."
    systemctl stop xui-bot 2>/dev/null || true
    systemctl disable xui-bot 2>/dev/null || true
    rm -f "$SERVICE_FILE"
    rm -rf "$INSTALL_DIR"
    systemctl daemon-reload
    log_ok "✅ Удалено (config.yaml сохранён в ${CONFIG_DIR})"
}

# Настройка
do_configure() {
    log_info "⚙️  Настройка..."
    
    local cfg="${CONFIG_DIR}/config.yaml"
    if [ ! -f "$cfg" ]; then
        log_err "config.yaml не найден. Сначала установите бота (пункт 1)"
        return
    fi
    
    read -p "Bot token: " token
    read -p "Admin ID (через запятую): " admins
    
    sed -i "s|bot_token:.*|bot_token: \"${token}\"|" "$cfg"
    sed -i "s|admin_ids:.*|admin_ids: [${admins}]|" "$cfg"
    
    systemctl restart xui-bot
    log_ok "✅ Настройка применена"
}

# MAIN
if [ ! -t 0 ]; then
    log_info "Обнаружен pipe-режим (curl | bash)"
    SCRIPT_PATH="/tmp/xui-bot-install-$$.sh"
    curl -fsSL "https://raw.githubusercontent.com/${REPO}/main/scripts/install.sh" -o "$SCRIPT_PATH"
    chmod +x "$SCRIPT_PATH"
    exec "$SCRIPT_PATH" "$@"
fi

while true; do
    show_menu
    read -p "Ваш выбор [1-5]: " choice
    case "$choice" in
        1) do_install ;;
        2) do_update ;;
        3) do_uninstall ;;
        4) do_configure ;;
        5) log_ok "До свидания!"; exit 0 ;;
        *) log_err "Неверный выбор" ;;
    esac
    echo ""
    read -p "Нажмите Enter для продолжения..."
done
