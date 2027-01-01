#!/bin/bash
# setup-sso-key.sh — idempotent provisioning of the FireRouter panel <-> firerouter-iot
# single-sign-on (SSO) shared secret. Runs as root ON THE BOARD.
#
# Contract (docs/CONTRACT.md "SSO 单登录契约"):
#   /etc/firerouter/            root:root            0755
#   /etc/firerouter/sso.key     root:firerouter-sso  0640   64 lowercase hex chars (32 random bytes + "\n")
#   group firerouter-sso        system group, members: firerouter (panel), firerouter-iot (gateway)
#
# Idempotent:
#   - group / dir / membership are created only when missing (existing dir mode
#     and key ownership/mode are corrected in place; nothing else is touched);
#   - an existing non-empty key file is REUSED byte-for-byte (never overwritten,
#     so the panel and the gateway keep the same secret across reinstalls);
#   - a key is generated only when the file is missing or empty.
#
# Env overrides (tests / dev):
#   SSO_KEY_FILE  key path            (default /etc/firerouter/sso.key; its dirname becomes the 0755 root:root dir)
#   SSO_GROUP     system group        (default firerouter-sso)
#   SSO_USERS     space separated users to add to the group (default "firerouter firerouter-iot"; missing users are skipped)
set -euo pipefail

SSO_KEY_FILE="${SSO_KEY_FILE:-/etc/firerouter/sso.key}"
SSO_GROUP="${SSO_GROUP:-firerouter-sso}"
SSO_USERS="${SSO_USERS:-firerouter firerouter-iot}"
SSO_DIR="$(dirname "$SSO_KEY_FILE")"

log() { echo "[sso] $*"; }
die() { echo "[sso] ERROR: $*" >&2; exit 1; }

[ "$(id -u)" = "0" ] || die "must run as root on the board"
command -v groupadd >/dev/null 2>&1 || die "groupadd not found"
command -v od >/dev/null 2>&1 || die "od (coreutils) not found"

# --- 1. system group (idempotent) -------------------------------------------
if getent group "$SSO_GROUP" >/dev/null 2>&1; then
	log "group $SSO_GROUP already exists"
else
	groupadd --system "$SSO_GROUP"
	log "created system group $SSO_GROUP"
fi

# --- 2. key directory root:root 0755 (idempotent; content untouched) --------
if [ ! -d "$SSO_DIR" ]; then
	install -d -m 0755 -o root -g root "$SSO_DIR"
	log "created directory $SSO_DIR (root:root 0755)"
else
	chown root:root "$SSO_DIR"
	chmod 0755 "$SSO_DIR"
	log "directory $SSO_DIR present (ensured root:root 0755)"
fi

# --- 3. shared secret: create once, never overwrite an existing key ---------
if [ -s "$SSO_KEY_FILE" ]; then
	action="reused"
else
	# 32 random bytes -> 64 lowercase hex chars (+ trailing newline).
	tmp="$(mktemp "${SSO_KEY_FILE}.tmp.XXXXXX")"
	trap 'rm -f "$tmp"' EXIT
	( umask 077; head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' > "$tmp"; printf '\n' >> "$tmp" )
	chown root:"$SSO_GROUP" "$tmp"
	chmod 0640 "$tmp"
	mv -f "$tmp" "$SSO_KEY_FILE"
	trap - EXIT
	action="generated"
fi
chown root:"$SSO_GROUP" "$SSO_KEY_FILE"
chmod 0640 "$SSO_KEY_FILE"

# Validate format without ever printing the key itself.
if tr -d '\r\n' < "$SSO_KEY_FILE" | grep -Eq '^[0-9a-f]{64}$'; then
	keyfmt="64-hex ok"
else
	keyfmt="WARN: not 64 lowercase hex chars (left untouched)"
fi
log "key $SSO_KEY_FILE $action (owner=$(stat -c '%U:%G' "$SSO_KEY_FILE") mode=$(stat -c '%a' "$SSO_KEY_FILE") bytes=$(stat -c '%s' "$SSO_KEY_FILE") $keyfmt)"
log "KEY_SHA256=$(sha256sum "$SSO_KEY_FILE" | awk '{print $1}')"

# --- 4. group membership (idempotent; skip users that do not exist) ---------
for u in $SSO_USERS; do
	if id "$u" >/dev/null 2>&1; then
		if id -nG "$u" 2>/dev/null | tr ' ' '\n' | grep -qx "$SSO_GROUP"; then
			log "user $u already in group $SSO_GROUP"
		else
			usermod -aG "$SSO_GROUP" "$u"
			log "user $u added to group $SSO_GROUP"
		fi
	else
		log "note: user $u not present on this host; skipped group membership"
	fi
done

log "done"