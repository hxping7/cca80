#!/bin/bash
# Deploy staged CC-A80 panel to the board over SSH from WSL.
# Usage: bash scripts/deploy.sh  (or via scripts/deploy.ps1)
set -euo pipefail

ROOT="/mnt/e/work/cca80/panel"
STAGE="$ROOT/dist/stage"
# SSH HOST 可用环境变量 FIREROUTER_HOST 覆盖（默认 192.168.1.253），便于修改管理 IP 后部署。
HOST="${FIREROUTER_HOST:-192.168.1.253}"
SSH_OPTS=(-o BatchMode=yes -o ConnectTimeout=10 -o UserKnownHostsFile=/dev/null -o StrictHostKeyChecking=no -o LogLevel=ERROR)

[ -f "$STAGE/firerouter-panel" ] || { echo "ERROR: $STAGE/firerouter-panel missing; run scripts/build.ps1 first" >&2; exit 1; }
[ -f "$STAGE/deploy/install-board.sh" ] || { echo "ERROR: staging deploy files missing" >&2; exit 1; }

echo "==> preflight SSH / management plane ($HOST)"
ssh "${SSH_OPTS[@]}" "root@$HOST" 'set -e
MGMT_CIDR=$(sed -n -E "s/^[[:space:]]*Address=([^[:space:]]+).*/\1/p" /etc/systemd/network/10-netplan-br0.network.d/10-mgmt-label.conf 2>/dev/null | head -n 1 || true)
if [ -z "$MGMT_CIDR" ] && [ -r /etc/firerouter/relayd.env ]; then
  MGMT_CIDR=$( ( . /etc/firerouter/relayd.env >/dev/null 2>&1 || true; printf "%s" "${MGMT_CIDR:-}" ) )
fi
[ -n "$MGMT_CIDR" ] || { echo "cannot determine current management CIDR" >&2; exit 1; }
ip -4 addr show dev br0 | grep -Fq "inet $MGMT_CIDR" && echo "br0 $MGMT_CIDR OK"
systemctl is-active relayd.service
systemctl is-active firerouter-relayd-guard.timer'

echo "==> upload and install (streaming tar over SSH)"
tar -C "$STAGE" -czf - . | ssh "${SSH_OPTS[@]}" "root@$HOST" '
  set -euo pipefail
  rm -rf /root/firerouter-panel-deploy
  mkdir -p /root/firerouter-panel-deploy
  tar -xzf - -C /root/firerouter-panel-deploy
  bash /root/firerouter-panel-deploy/deploy/install-board.sh
'

echo "==> post-deploy health check from WSL (port 80)"
for i in $(seq 1 20); do
  if curl -fsS --max-time 3 "http://$HOST/healthz" 2>/dev/null; then
    echo
    echo "DEPLOY_OK http://$HOST/"
    exit 0
  fi
  sleep 1
done
echo "ERROR: panel health check failed from WSL (port 80)" >&2
exit 1