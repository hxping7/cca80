#!/bin/bash
# 交叉编译 CC-A80 (armv7 hard-float) 用的 keymon 静态二进制
# 在 WSL 里运行:  bash /mnt/e/work/cca80/keytool/build.sh
set -euo pipefail
cd "$(dirname "$0")"
CC="${CC:-arm-linux-gnueabihf-gcc}"
"$CC" -O2 -static -Wall -o keymon keymon.c
ls -l keymon
file keymon 2>/dev/null || true