#!/bin/bash

set -e

# Цвета для вывода
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Переменные
REPO="rokki5rv-cloud/bot"
BINARY_NAME="xui-bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"
SERVICE_NAME="xui-bot"
SYSTEMD_FILE="/etc/systemd/system/${SERVICE_NAME}.service"

# Функция вывода
log_info() {
    echo -e "${BLUE}[INFO]${NC} $1"
}

log_success() {
    echo -e "${GREEN}[SUCCESS]${NC} $1"
}

log_warn() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

# Проверка прав root
if [ "$EUID" -ne 0 ]; then
    log_error "Этот скрипт должен быть запущен от имени root"
    echo "Используйте: sudo bash install.sh"
    exit 1
fi

log_info "🚀 Начинаем установку ${BINARY_NAME}..."

# Определение архитектуры
ARCH=$(uname -m)
case $ARCH in
    x86_64)  GOARCH="amd64" ;;
    aarch64) GOARCH="arm64" ;;
    armv7l)  GOARCH="arm" ;;
    *)       log_error "Неподдерживаемая архитектура: $ARCH"; exit 1 ;;
esac

log_info "📦 Архитектура: ${GOARCH}"

# Создание директорий
mkdir -p "$INSTALL_DIR"
mkdir -p "$CONFIG_DIR"

# Скачивание последней версии
log_info "📥 Загрузка последней версии из GitHub..."
LATEST_RELEASE_URL="https://api.github.com/repos/${REPO}/releases/latest"
DOWNLOAD_URL=$(curl -s "$LATEST_RELEASE_URL" | grep "browser_download_url.*linux-${GOARCH}\"" | cut -d '"' -f 4)

if [ -z "$DOWNLOAD_URL" ]; then
    log_error "Не удалось найти релиз для архитектуры ${GOARCH}"
    log_error "Проверьте: https://github.com/${REPO}/releases"
    exit 1
fi

log_info "📡 URL загрузки: ${DOWNLOAD_URL}"

# Скачивание бинарника
TEMP_FILE=$(mktemp)
curl -L "$DOWNLOAD_URL" -o "$TEMP_FILE"

if [ $? -ne 0 ]; then
    log_error "Ошибка при скачивании бинарника"
    rm -f "$TEMP_FILE"
    exit 1
fi

# Установка бинарника
chmod +x "$TEMP_FILE"
mv "$TEMP_FILE" "${INSTALL_DIR}/${BINARY_NAME}"

log_success "Бинарник установлен в ${INSTALL_DIR}/${BINARY_NAME}"

# Создание конфигурации
if [ ! -f "${CONFIG_DIR}/config.yaml" ]; then
    log_info "⚙️  Создание конфигурации по умолчанию..."
    cat > "${CONFIG_DIR}/config.yaml" << 'CFGEOF'
# Конфигурация xui-bot
# Получите токен у @BotFather в Telegram

bot_token: "ВСТАВЬТЕ_СЮДА_ТОКЕН_ОТ_BOTFATHER"

# Настройки базы данных 3x-ui
database:
  type: "sqlite"  # sqlite или mysql
  sqlite:
    path: "/etc/x-ui/db/x-ui.db"
  mysql:
    host: "localhost"
    port: 3306
    user: "xui"
    password: "password"
    dbname: "xui"

# Настройки Xray
xray:
  config_path: "/usr/local/x-ui/bin/config.json"
  restart_command: "systemctl restart x-ui"

# Настройки сервера
server:
  address: "your-server.com"
  port: 443
CFGEOF
    
    log_warn "⚠️  ВАЖНО: Отредактируйте конфигурацию!"
    log_warn "   nano ${CONFIG_DIR}/config.yaml"
    log_warn "   Укажите токен бота и настройки БД"
else
    log_info "⚙️  Конфигурация уже существует, пропускаем создание"
fi

# Создание systemd сервиса
log_info "🔧 Создание systemd сервиса..."
cat > "$SYSTEMD_FILE" << SVCEOF
[Unit]
Description=xui Telegram Bot
After=network.target

[Service]
Type=simple
User=root
WorkingDirectory=${INSTALL_DIR}
ExecStart=${INSTALL_DIR}/${BINARY_NAME}
Restart=always
RestartSec=10
StandardOutput=journal
StandardError=journal

[Install]
WantedBy=multi-user.target
SVCEOF

# Перезагрузка systemd
systemctl daemon-reload
systemctl enable "$SERVICE_NAME"

log_success "✅ Установка завершена!"
echo ""
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo "📝 Следующие шаги:"
echo ""
echo "1. Отредактируйте конфигурацию:"
echo "   nano ${CONFIG_DIR}/config.yaml"
echo ""
echo "2. Запустите бота:"
echo "   systemctl start ${SERVICE_NAME}"
echo ""
echo "3. Проверьте статус:"
echo "   systemctl status ${SERVICE_NAME}"
echo ""
echo "4. Просмотр логов в реальном времени:"
echo "   journalctl -u ${SERVICE_NAME} -f"
echo ""
echo "5. Остановка бота:"
echo "   systemctl stop ${SERVICE_NAME}"
echo ""
echo "6. Удаление бота:"
echo "   curl -sSL https://raw.githubusercontent.com/${REPO}/main/scripts/uninstall.sh | bash"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
