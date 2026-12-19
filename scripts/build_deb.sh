#!/usr/bin/env bash
set -euo pipefail

PKG="bus-studio"
VER="0.2.1"
REV="1"
ARCH="arm64"

echo "[1/5] Running tests..."
go test -race ./...

echo "[2/5] Ensuring screenshots and 256x256 icon exist..."
go run ./cmd/shots -out assets/screenshots -icon assets/images/bus-studio-icon.png

echo "[3/5] Cross-compiling ${ARCH} static binary (CGO_ENABLED=0)..."
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o "dist/${PKG}" ./cmd/bus-studio

echo "[4/5] Staging Debian package (zero /etc/, zero postinst, non-root)..."
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

mkdir -p "${STAGE}/DEBIAN"
mkdir -p "${STAGE}/usr/share/APPLaunch/bin"
mkdir -p "${STAGE}/usr/share/APPLaunch/applications"
mkdir -p "${STAGE}/usr/share/APPLaunch/share/images"

install -m 0755 "dist/${PKG}" "${STAGE}/usr/share/APPLaunch/bin/${PKG}"
install -m 0644 "assets/images/bus-studio-icon.png" "${STAGE}/usr/share/APPLaunch/share/images/bus-studio-icon.png"

cat << 'EOF' > "${STAGE}/usr/share/APPLaunch/applications/bus-studio.desktop"
[Desktop Entry]
Type=Application
Name=Bus Studio
Comment=I2C/SPI/UART/Logic, ESP32-S3 Lab, Power Scope & 6-Model ML
Exec=/usr/share/APPLaunch/bin/bus-studio
Icon=/usr/share/APPLaunch/share/images/bus-studio-icon.png
Terminal=false
Sysplause=true
Categories=Utility;Development;
EOF
chmod 0644 "${STAGE}/usr/share/APPLaunch/applications/bus-studio.desktop"

cat << EOF > "${STAGE}/DEBIAN/control"
Package: ${PKG}
Version: ${VER}-${REV}
Section: utils
Priority: optional
Architecture: ${ARCH}
Maintainer: Zhenya <61760187+igenexxx@users.noreply.github.com>
Description: CardputerZero Pocket Bus, Logic Analyzer, ESP32-S3 Lab, Power Profiler & 6-Model ML (Pure Go)
 Non-root Linux I2C/SPI/UART/GPIO/PWM/ADC/bq27220 & ESP32-S3 Companion Studio (v0.2.1)
 featuring 16x8 I2C Bus Radar with 120+ WHO_AM_I chip ID & live register byte-diff/plotter,
 Read-Only SPI Flash JEDEC 0x9F & Shannon entropy inspector, Auto-Baud Smart UART Console,
 4-CH kernel-timestamped Logic Analyzer with protocol decoders & IEEE .vcd export, bq27220
 Battery & 5-CH m5ioe1 ADC Oscillograph, 4-CH Hardware PWM & Safe Grove/Ext 5V Rails,
 ESP32-S3 Native USB-Serial/JTAG & SLIP ROM Bootloader Lab (read-only eFuse ESPSecurityGrade
 audit, 0x8000 partition & redacted NVS audit, CrashDoctor Xtensa LX7 panic triage,
 HeapTracker OOM forecaster, non-invasive power/bootloop profiler, dual-gated flash backup
 and verified write), 9 Guided Wiring Missions, Smart Hardware Advisor, 6-model INT8 .czml
 ML Suite (Domains 23-28: BusSignalNet-1D, BusStreamNet-1D, BusPowerAE, ESPBootCrashNet-1D,
 ESPPowerProfileNet-1D, ESPFirmwareAuditNet-1D), BusEventBus, and opt-in 38-tool MCP.
EOF

echo "[5/5] Building dist/${PKG}_${VER}-${REV}_${ARCH}.deb..."
dpkg-deb --root-owner-group --build "${STAGE}" "dist/${PKG}_${VER}-${REV}_${ARCH}.deb"
ls -lh "dist/${PKG}_${VER}-${REV}_${ARCH}.deb"
