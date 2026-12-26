#!/bin/bash
# probe busybox 1.37.0 sources on domestic mirrors / gitee (direct, no proxy) and via proxy
urls="
https://gitee.com/mirrors/busybox/archive/1_37_0.tar.gz
https://gitee.com/mirrors/busybox/archive/1_36_1.tar.gz
https://mirrors.ustc.edu.cn/busybox/busybox-1.37.0.tar.bz2
https://mirrors.ustc.edu.cn/busybox/downloads/busybox-1.37.0.tar.bz2
https://mirror.nju.edu.cn/busybox/busybox-1.37.0.tar.bz2
https://mirrors.nju.edu.cn/busybox/busybox-1.37.0.tar.bz2
https://mirrors.bfsu.edu.cn/busybox/busybox-1.37.0.tar.bz2
https://mirrors.aliyun.com/busybox/busybox-1.37.0.tar.bz2
https://repo.huaweicloud.com/busybox/busybox-1.37.0.tar.bz2
https://mirrors.sustech.edu.cn/busybox/busybox-1.37.0.tar.bz2
"
for u in $urls; do
  out=$(env -u https_proxy -u http_proxy -u HTTPS_PROXY -u HTTP_PROXY timeout 12 curl -sS -L -k -r 0-199 --max-time 10 -o /tmp/probe.bin -w 'HTTP=%{http_code} SIZE=%{size_download}' "$u" 2>&1 | tail -c 50)
  echo "DIRECT $u => $out"
done