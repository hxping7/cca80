echo ===RUN_NETWORK===
ls -l /run/systemd/network/ 2>&1
for f in /run/systemd/network/*; do echo "### $f"; cat "$f"; done
echo ===NETPLAN_GENERATE_HELP===
netplan generate --help 2>&1 | head -30
echo ===IP_RULES===
ip rule show
echo ===IP_ROUTE_16800===
ip route show table 16800
echo ===LINK===
iw dev wlan0 link 2>&1 | head -20
echo ===WPA===
wpa_cli -i wlan0 status 2>&1 | head -20
echo ===TOOLS2===
for c in python3 useradd visudo systemctl journalctl file; do printf "%-12s" "$c"; command -v "$c" || echo -; done
echo ===PORTS_80_8080_8090_1883===
ss -lntp | grep -E ':(80|8080|8090|1883)\b' || echo free
echo ===VERSION===
netplan --version 2>&1 || true
networkctl --version 2>&1 || true