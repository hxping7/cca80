echo ===BT_SERVICE===
systemctl status bluetooth --no-pager -l | head -30
echo ===RFKILL===
rfkill list 2>&1 || true
echo ===HCICONFIG===
hciconfig -a 2>&1 || true
echo ===SYS===
ls -l /sys/class/bluetooth 2>&1
lsmod | grep -E 'bluetooth|hci|btrtl|btbcm' || true
echo ===DMESG===
dmesg | grep -iE 'bluetooth|hci|bcm|uart' | tail -25
echo ===NETPLAN_VER===
netplan --version 2>&1 || true
netplan help 2>&1 | head -20