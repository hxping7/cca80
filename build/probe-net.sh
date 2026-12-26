#!/bin/bash
# probe busybox 1.37.0 source mirrors
urls="
https://sources.buildroot.net/busybox-1.37.0.tar.bz2
https://busybox.net/downloads/busybox-1.37.0.tar.bz2
https://ghproxy.net/https://github.com/mirror/busybox/archive/refs/tags/1_37_0.tar.gz
https://ghfast.top/https://github.com/mirror/busybox/archive/refs/tags/1_37_0.tar.gz
https://gh-proxy.com/https://github.com/mirror/busybox/archive/refs/tags/1_37_0.tar.gz
https://hub.gitmirror.com/https://github.com/mirror/busybox/archive/refs/tags/1_37_0.tar.gz
https://github.com/mirror/busybox/archive/refs/tags/1_37_0.tar.gz
https://mirrors.tuna.tsinghua.edu.cn/linux/
"
for u in $urls; do
  out=$(timeout 15 curl -sS -L -r 0-199 --max-time 12 -o /tmp/probe.bin -w 'HTTP=%{http_code} SIZE=%{size_download}' "$u" 2>&1 | tail -c 60)
  echo "$u => $out"
done