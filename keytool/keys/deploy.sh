#!/bin/bash
# Deploy cca80-keys to the board and run install.sh there.
# Usage (from WSL): bash /mnt/e/work/cca80/keytool/keys/deploy.sh [--refresh-baseline|--force-config|--uninstall]
set -euo pipefail
cd "$(dirname "$0")"
BOARD=root@192.168.1.253
KEY=/home/hxp/.ssh/id_ed25519
SSH="ssh -i $KEY -o StrictHostKeyChecking=no -o ConnectTimeout=10"
SCP="scp -i $KEY -o StrictHostKeyChecking=no -o ConnectTimeout=10"

STAGE=/root/cca80-keys-stage
$SSH "$BOARD" "rm -rf $STAGE && mkdir -p $STAGE"
$SCP cca80-keyd cca80-factory-reset keyd.conf cca80-keyd.service cca80-resetboot.service 10-cca80-keys.conf install.sh README.md "$BOARD:$STAGE/"
$SSH "$BOARD" "cd $STAGE && sh install.sh $*" 2>&1
echo "DEPLOY_OK"