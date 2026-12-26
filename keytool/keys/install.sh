#!/bin/sh
# install.sh - install the CC-A80 PWER/RESET/BOOT key adapter on the board (run as root).
# Usage: sh install.sh [--refresh-baseline] [--force-config] [--uninstall]
set -eu

HERE=$(cd "$(dirname "$0")" && pwd)
BIN_DIR=/usr/local/sbin
CFG_DIR=/etc/cca80-keys
STATE_DIR=/var/lib/cca80-keys
DOC_DIR=/usr/local/share/doc/cca80-keys
UNIT_DIR=/etc/systemd/system
LOGIND_DIR=/etc/systemd/logind.conf.d

REFRESH_BASELINE=0
FORCE_CONFIG=0
UNINSTALL=0
for a in "$@"; do
    case "$a" in
        --refresh-baseline) REFRESH_BASELINE=1 ;;
        --force-config) FORCE_CONFIG=1 ;;
        --uninstall) UNINSTALL=1 ;;
        *) echo "unknown argument: $a" >&2; exit 2 ;;
    esac
done

[ "$(id -u)" = "0" ] || { echo "must run as root" >&2; exit 1; }

if [ "$UNINSTALL" = "1" ]; then
    systemctl disable --now cca80-keyd.service cca80-resetboot.service 2>/dev/null || true
    rm -f "$UNIT_DIR/cca80-keyd.service" "$UNIT_DIR/cca80-resetboot.service" \
          "$LOGIND_DIR/10-cca80-keys.conf" \
          "$BIN_DIR/cca80-keyd" "$BIN_DIR/cca80-factory-reset"
    systemctl daemon-reload
    systemctl kill -s HUP systemd-logind.service 2>/dev/null || true
    echo "uninstalled (kept $CFG_DIR and $STATE_DIR/factory-baseline for reference)"
    exit 0
fi

for f in cca80-keyd cca80-factory-reset keyd.conf cca80-keyd.service cca80-resetboot.service 10-cca80-keys.conf README.md; do
    [ -f "$HERE/$f" ] || { echo "missing staging file: $HERE/$f" >&2; exit 1; }
done

echo "== installing binaries"
install -m 0755 "$HERE/cca80-keyd" "$BIN_DIR/cca80-keyd"
install -m 0755 "$HERE/cca80-factory-reset" "$BIN_DIR/cca80-factory-reset"

echo "== installing config / units / docs"
install -d -m 0755 "$CFG_DIR" "$DOC_DIR" "$LOGIND_DIR"
install -d -m 0700 "$STATE_DIR"
if [ ! -f "$CFG_DIR/keyd.conf" ] || [ "$FORCE_CONFIG" = "1" ]; then
    install -m 0644 "$HERE/keyd.conf" "$CFG_DIR/keyd.conf"
    echo "   $CFG_DIR/keyd.conf installed"
else
    echo "   $CFG_DIR/keyd.conf kept (use --force-config to overwrite)"
fi
install -m 0644 "$HERE/cca80-keyd.service" "$UNIT_DIR/cca80-keyd.service"
install -m 0644 "$HERE/cca80-resetboot.service" "$UNIT_DIR/cca80-resetboot.service"
install -m 0644 "$HERE/10-cca80-keys.conf" "$LOGIND_DIR/10-cca80-keys.conf"
install -m 0644 "$HERE/README.md" "$DOC_DIR/README.md"

echo "== reloading systemd / logind"
systemctl daemon-reload
systemctl kill -s HUP systemd-logind.service 2>/dev/null || true

echo "== enabling services"
systemctl enable cca80-keyd.service cca80-resetboot.service >/dev/null
systemctl restart cca80-keyd.service
systemctl restart cca80-resetboot.service
sleep 1

echo "== capturing factory baseline"
if [ ! -d "$STATE_DIR/factory-baseline/files" ] || [ "$REFRESH_BASELINE" = "1" ]; then
    "$BIN_DIR/cca80-factory-reset" --snapshot
else
    echo "   baseline already present (use --refresh-baseline to re-capture)"
fi

echo "== selftest (dry-run state machine, takes ~6s)"
"$BIN_DIR/cca80-keyd" selftest || { echo "SELFTEST FAILED" >&2; exit 1; }

echo "== status"
"$BIN_DIR/cca80-keyd" status
echo
echo "== recent keyd journal"
journalctl -u cca80-keyd -u cca80-resetboot -n 15 --no-pager 2>/dev/null || true
echo "INSTALL_OK"