& E:\work\cca80\build\serial-run.ps1 -Interrupt -Commands @(
  'export TERM=linux PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin',
  'echo HELLO_CCA80; id; grep " / " /proc/mounts',
  'ip -4 addr show wlan0; ip route; iw dev wlan0 link 2>&1 | head -8'
) -WaitsMs @(600, 1200, 1500) -TailMs 600