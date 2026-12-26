#!/bin/bash
# Cross-compile cca80-keyd (static armhf) inside WSL Ubuntu-22.04.
# Usage: bash /mnt/e/work/cca80/keytool/keys/build.sh
set -euo pipefail
cd "$(dirname "$0")"
CC=${CC:-arm-linux-gnueabihf-gcc}
$CC -static -O2 -Wall -Wextra -o cca80-keyd cca80-keyd.c
ls -l cca80-keyd
file cca80-keyd || true
sha256sum cca80-keyd