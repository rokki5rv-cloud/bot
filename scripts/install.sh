#!/bin/bash
set -e

# ═══════════════════════════════════════════
#  VERBOSE MODE — вывод каждого шага с временем
# ═══════════════════════════════════════════
log() {
    echo -e "$(date '+%H:%M:%S') $1"
}

log_ok()   { log "${GREEN}✅ $1${NC}"; }
log_err()  { log "${RED}❌ $1${NC}"; }
log_info() { log "${BLUE}ℹ️  $1${NC}"; }
log_warn() { log "${YELLOW}⚠️  $1${NC}"; }

# ═══════════════════════════════════════════
#  PIPE-DETECT: если запущен через curl | bash
#  — скачать себя и перезапустить
# ═══════════════════════════════════════════
if [ -z "$XUI_RELAUNCHED" ] && [ ! -t 0 ]; then
    log_info "Обнаружен pipe-режим (curl | bash)"
    TMP="/tmp/xui-bot-install-$$"
    log_info "Скачиваю скрипт в $TMP..."
    curl -sSL --connect-timeout 10 --max-time 30 \
        "https://raw.githubusercontent.com/rokki5rv-cloud/bot/main/scripts/install.sh" \
        -o "$TMP" || { log_err "Не удалось скачать скрипт"; exit 1; }
    chmod +x "$TMP"
    log_ok "Скрипт скачан ($(wc -c < "$TMP") байт)"
    log_info "Перезапускаю через терминал..."
    export XUI_RELAUNCHED=1
    if [ -e /dev/tty ]; then
        exec bash "$TMP" < /dev/tty
    else
        log_err "Нет /dev/tty — интерактив невозможен. Запустите: bash install.sh"
        exit 1
    fi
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
    echo -e "${CYAN}${BOLD}║        xui-bot installer  v2.3.0             ║${NC}"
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
    log_info "📥 Установка xui-bot..."
    log_info "Время начала: $(date '+%H:%M:%S')"

    [ "$EUID" -ne 0 ] && { log_err "Запустите от root"; return; }

    # Архитектура
    ARCH=$(uname -m)
    [ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"
    log_info "📦 Архитектура: $GOARCH"

    # Папки
    log_info "📁 Создаю папки..."
    mkdir -p "$INSTALL_DIR" "$CONFIG_DIR"
    log_ok "Папки созданы"

    # URL релиза
    log_info "🔍 Получаю URL последнего релиза..."
    LATEST_URL=$(curl -s --connect-timeout 10 --max-time 30 \
        "https://api.github.com/repos/$REPO/releases/latest" \
        | grep "browser_download_url.*linux-$GOARCH\"" \
        | cut -d '"' -f 4)

    [ -z "$LATEST_URL" ] && { log_err "Релиз не найден"; return; }
    log_ok "URL: $LATEST_URL"

    # Скачивание
    log_info "📥 Скачиваю бинарник..."
    curl -L --connect-timeout 10 --max-time 120 --progress-bar \
        "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE" || { log_err "Ошибка скачивания"; return; }
    chmod +x "$INSTALL_DIR/$SERVICE"
    log_ok "Бинарник: $(du -h "$INSTALL_DIR/$SERVICE" | cut -f1)"

    # Systemd
    log_info "⚙️  Создаю systemd-сервис..."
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
    log_ok "Systemd-сервис создан и включён"

    log_ok "✅ Установка завершена ($(date '+%H:%M:%S'))"
}

update_bot() {
    echo ""
    log_info "🔄 Обновление xui-bot..."
    log_info "Время начала: $(date '+%H:%M:%S')"

    [ ! -d "$INSTALL_DIR" ] && { log_err "Сначала установите (опция 1)"; return; }

    log_info "⏹  Останавливаю сервис..."
    systemctl stop $SERVICE 2>/dev/null
    log_ok "Сервис остановлен"

    ARCH=$(uname -m)
    [ "$ARCH" = "x86_64" ] && GOARCH="amd64" || GOARCH="arm64"

    LATEST_URL=$(curl -s --connect-timeout 10 --max-time 30 \
        "https://api.github.com/repos/$REPO/releases/latest" \
        | grep "browser_download_url.*linux-$GOARCH\"" \
        | cut -d '"' -f 4)

    [ -z "$LATEST_URL" ] && { log_err "Релиз не найден"; return; }

    log_info "📥 Скачиваю новую версию..."
    curl -L --connect-timeout 10 --max-time 120 --progress-bar \
        "$LATEST_URL" -o "$INSTALL_DIR/$SERVICE" || { log_err "Ошибка скачивания"; return; }
    chmod +x "$INSTALL_DIR/$SERVICE"
    log_ok "Бинарник обновлён"

    log_info "▶️  Запускаю сервис..."
    systemctl start $SERVICE
    log_ok "✅ Обновление завершено ($(date '+%H:%M:%S'))"
}

uninstall_bot() {
    echo ""
    log_info "🗑️  Удаление xui-bot..."
    read -rp "Вы уверены? [y/N]: " confirm

    if [[ "$confirm" =~ ^[Yy]$ ]]; then
        systemctl stop $SERVICE 2>/dev/null
        systemctl disable $SERVICE 2>/dev/null
        rm -f /etc/systemd/system/$SERVICE.service
        rm -rf "$INSTALL_DIR"
        rm -rf "$CONFIG_DIR"
        systemctl daemon-reload
        log_ok "✅ Удалено"
    else
        log_info "Отмена"
    fi
}

configure_bot() {
    echo ""
    log_info "⚙️  Настройка xui-bot..."

    if [ ! -d "$INSTALL_DIR" ]; then
        log_err "Сначала установите бота (опция 1)"
        return
    fi

    echo ""
    log_info "📱 Шаг 1: Bot token"
    echo "   Откройте @BotFather -> /newbot или /token"
    echo ""
    read -rp "   Вставьте токен: " BOT_TOKEN
    BOT_TOKEN=$(echo "$BOT_TOKEN" | tr -d '[:space:]')

    if [ -z "$BOT_TOKEN" ]; then
        log_err "Токен не может быть пустым"
        return
    fi
    log_ok "Токен принят"

    echo ""
    log_info "👤 Шаг 2: Admin Telegram ID"
    echo "   Откройте @userinfobot -> /start"
    echo ""
    read -rp "   Ваш ID: " ADMIN_ID
    ADMIN_ID=$(echo "$ADMIN_ID" | tr -d '[:space:]')

    if [ -z "$ADMIN_ID" ]; then
        log_err "ID не может быть пустым"
        return
    fi
    log_ok "ID принят: $ADMIN_ID"

    echo ""
    read -rp "   Хост панели [Enter для авто]: " PANEL_HOST
    [ -z "$PANEL_HOST" ] && PANEL_HOST=$(hostname -f 2>/dev/null || echo "localhost")
    log_info "Хост: $PANEL_HOST"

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
    log_ok "✅ Конфиг сохранён: $CONFIG_DIR/config.yaml"

    echo ""
    read -rp "Запустить бота сейчас? [Y/n]: " start_now
    if [[ ! "$start_now" =~ ^[Nn]$ ]]; then
        systemctl restart $SERVICE
        sleep 2
        if systemctl is-active --quiet $SERVICE; then
            log_ok "✅ Бот запущен и работает"
        else
            log_err "❌ Бот не запустился. Проверьте: journalctl -u $SERVICE -n 20"
        fi
    fi
}

# ═══════════════════════════════════════════
#  ГЛАВНЫЙ ЦИКЛ
# ═══════════════════════════════════════════

NEED_CONFIG=0
if [ ! -f "$CONFIG_DIR/config.yaml" ] && [ -d "$INSTALL_DIR" ]; then
    NEED_CONFIG=1
fi

while true; do
    if [ "$NEED_CONFIG" -eq 1 ]; then
        echo ""
        log_warn "⚠️  Бот установлен, но конфиг не найден"
        log_info "⚙️  Переходим к настройке..."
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
        5) log_ok "До свидания!"; exit 0 ;;
        *) log_err "Неверный выбор" ;;
    esac

    echo ""
    read -rp "Нажмите Enter для продолжения..."
done
