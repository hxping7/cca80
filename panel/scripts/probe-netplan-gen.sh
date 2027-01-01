set -e
TMP=$(mktemp -d /tmp/cca80-netplan-test.XXXXXX)
mkdir -p "$TMP/etc/netplan"
cp /etc/netplan/*.yaml "$TMP/etc/netplan/"
echo "=== generate temp root ==="
netplan generate --root-dir "$TMP" 2>&1 && echo GEN_OK || echo GEN_FAIL
find "$TMP" -maxdepth 5 -type f | sort | head -30
echo "=== test hidden key ==="
TMP2=$(mktemp -d /tmp/cca80-netplan-hidden.XXXXXX)
mkdir -p "$TMP2/etc/netplan"
cp /etc/netplan/*.yaml "$TMP2/etc/netplan/"
python3 - "$TMP2/etc/netplan/20-firerouter.yaml" <<'PY'
import sys,re
p=sys.argv[1]
s=open(p).read()
s2=re.sub(r'(password:\s*"[^"]*")', r'\1\n          hidden: true', s, count=1)
open(p,'w').write(s2)
PY
netplan generate --root-dir "$TMP2" 2>&1 && echo HIDDEN_OK || echo HIDDEN_FAIL
rm -rf "$TMP" "$TMP2"
echo DONE