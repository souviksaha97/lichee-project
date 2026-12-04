#!/bin/sh
# Build for the board (ARMv5) and install it. Usage: tools/deploy.sh [board-ip]
# Asks for the root password (or set SSH_ASKPASS). Also refreshes the copy in the Buildroot
# overlay so a freshly built SD card image has the same program.
set -e
BOARD=${1:-192.168.178.110}
cd "$(dirname "$0")/.."
OUT=$(mktemp -d)/presence-lights
GOOS=linux GOARCH=arm GOARM=5 go build -trimpath -ldflags="-s -w" -o "$OUT" .
ssh root@"$BOARD" 'cat > /usr/bin/presence-lights.new && chmod +x /usr/bin/presence-lights.new && mv /usr/bin/presence-lights.new /usr/bin/presence-lights && /etc/init.d/S60presence-lights restart' < "$OUT"
cp "$OUT" ~/Personal/buildroot/board/sipeed/licheepi_nano/rootfs_overlay/usr/bin/presence-lights
echo "deployed"
