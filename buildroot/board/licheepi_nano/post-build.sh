#!/bin/sh
set -e

IMAGES_DIR="${BINARIES_DIR}"

mkdir -p "${IMAGES_DIR}/boot"
cp "${IMAGES_DIR}/zImage" "${IMAGES_DIR}/boot/zImage"
cp "${IMAGES_DIR}/suniv-f1c100s-licheepi-nano.dtb" "${IMAGES_DIR}/boot/suniv-f1c100s-licheepi-nano.dtb"

# dhcpcd starts before WiFi is associated and falls back to link-local; S39wifi runs udhcpc instead.
grep -q '^denyinterfaces wlan0' "${TARGET_DIR}/etc/dhcpcd.conf" 2>/dev/null || echo 'denyinterfaces wlan0' >> "${TARGET_DIR}/etc/dhcpcd.conf"

# wpa_supplicant's sample config joins any open network; the real one is copied onto the board separately.
rm -f "${TARGET_DIR}/etc/wpa_supplicant.conf"
