#!/bin/bash

set -e

# Цвета
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

SERVICE_NAME="xui-bot"
INSTALL_DIR="/opt/xui-bot"
CONFIG_DIR="/etc/xui-bot"

echo -e "${YELLOW}🗑️  Удаление xui-bot...${NC}"

# Остановка сервиса
if systemctl is-active --quiet "$SERVICE_NAME"; then
    systemctl stop "$SERVICE_NAME"
    echo -e "${GREEN}✅ Сервис остановлен${NC}"
fi

# Отключение автозапуска
systemctl disable "$SERVICE_NAME" 2>/dev/null

# Удаление systemd файла
rm -f "/etc/systemd/system/${SERVICE_NAME}.service"
systemctl daemon-reload

# Удаление бинарника
rm -rf "$INSTALL_DIR"
echo -e "${GREEN}✅ Бинарник удалён${NC}"

echo ""
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
echo -e "${YELLOW}⚠️  Конфигурация сохранена в ${CONFIG_DIR}${NC}"
echo "Для полного удаления выполните:"
echo "  rm -rf ${CONFIG_DIR}"
echo "━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━"
