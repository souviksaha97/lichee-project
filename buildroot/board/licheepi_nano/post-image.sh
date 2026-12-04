#!/bin/bash
set -e

IMAGES_DIR="${BINARIES_DIR}"
BOOT_DIR="${BUILD_DIR}/boot"

mkdir -p "${BOOT_DIR}"
cp "${BINARIES_DIR}/zImage" "${BOOT_DIR}/"
cp "${BINARIES_DIR}"/*.dtb "${BOOT_DIR}/" 2>/dev/null || true

mkfs.vfat -n "boot" -S 512 "${IMAGES_DIR}/boot.vfat" 65536
mcopy -i "${IMAGES_DIR}/boot.vfat" -s "${BOOT_DIR}"/* ::/
