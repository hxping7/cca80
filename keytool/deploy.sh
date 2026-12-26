#!/bin/bash
# 把 keymon 部署到 CC-A80 板端 /usr/local/bin/keymon
# 在 WSL 里运行:  bash /mnt/e/work/cca80/keytool/deploy.sh
set -euo pipefail
cd "$(dirname "$0")"
HOST="${HOST:-192.168.1.253}"
KEY="${SSH_KEY:-/home/hxp/.ssh/id_ed25519}"
SSH_OPTS=(-i "$KEY" -o BatchMode=yes -o ConnectTimeout=10 -o StrictHostKeyChecking=no -o LogLevel=ERROR)

[ -x keymon ] || bash ./build.sh

scp "${SSH_OPTS[@]}" keymon "root@$HOST:/usr/local/bin/keymon"
ssh "${SSH_OPTS[@]}" "root@$HOST" 'chmod 755 /usr/local/bin/keymon; /usr/local/bin/keymon --version'
echo "DEPLOY_OK  (板端运行: ssh root@$HOST 然后 keymon)"