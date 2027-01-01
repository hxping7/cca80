package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Panel-proxy SSO (single sign-on) between the FireRouter management panel
// (port 80, the only public entry) and firerouter-iot (loopback 127.0.0.1:8090).
//
// Contract (see docs/CONTRACT.md "SSO 单登录契约"):
//   - shared secret: /etc/firerouter/sso.key, root:firerouter-sso 0640, 64 lowercase
//     hex chars (32 random bytes, one optional trailing newline). Env override
//     FIREROUTER_IOT_SSO_KEY_FILE (or Deps.SSOKeyFile) for tests.
//   - the panel injects on every proxied /iot/api/* request:
//     X-FireRouter-User: <panel username>
//     X-FireRouter-Auth: lowercase_hex(HMAC-SHA256(key, username))
//     where key = file content with surrounding whitespace trimmed (bytes) and
//     username is the UTF-8 bytes of X-FireRouter-User.
//   - the IoT side accepts SSO only when the TCP peer (RemoteAddr) is loopback
//     (127.0.0.0/8 or ::1) AND the HMAC matches in constant time.
//   - a valid SSO header pair authenticates as the IoT admin account and takes
//     priority over any stale IoT bearer token / firerouteriot_session cookie.
//   - no SSO or a failed check keeps the original IoT auth / 401 "unauthorized".
const (
	// DefaultSSOKeyFile is the shared secret path provisioned by setup-sso-key.sh.
	DefaultSSOKeyFile = "/etc/firerouter/sso.key"
	// SSOKeyFileEnv overrides the secret path (tests / dev).
	SSOKeyFileEnv = "FIREROUTER_IOT_SSO_KEY_FILE"
	// SSOUserHeader / SSOAuthHeader are injected by the panel reverse proxy.
	SSOUserHeader = "X-FireRouter-User"
	SSOAuthHeader = "X-FireRouter-Auth"

	// ssoAdminUsername is the IoT account an SSO session maps to.
	ssoAdminUsername = "admin"

	// maxSSOUserLen bounds the accepted panel username (defensive).
	maxSSOUserLen = 128
)

// ssoAuthenticator verifies panel-injected SSO headers. The key file is read
// lazily and re-read when its mtime/size changes, so rotating the key on the
// board does not require restarting firerouter-iot.
type ssoAuthenticator struct {
	keyFile string

	mu      sync.Mutex
	key     []byte
	modTime time.Time
	size    int64
	loaded  bool
}

// resolveSSOKeyFile picks the secret path: explicit override > env > default.
func resolveSSOKeyFile(override string) string {
	if p := strings.TrimSpace(override); p != "" {
		return p
	}
	if p := strings.TrimSpace(os.Getenv(SSOKeyFileEnv)); p != "" {
		return p
	}
	return DefaultSSOKeyFile
}

func newSSOAuthenticator(override string) *ssoAuthenticator {
	return &ssoAuthenticator{keyFile: resolveSSOKeyFile(override)}
}

// currentKey returns the trimmed secret bytes, or nil when the file is missing,
// unreadable or empty (→ SSO disabled, IoT token auth only).
func (a *ssoAuthenticator) currentKey() []byte {
	fi, err := os.Stat(a.keyFile)
	if err != nil || fi.IsDir() {
		a.mu.Lock()
		a.key, a.loaded = nil, false
		a.mu.Unlock()
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.loaded && fi.ModTime().Equal(a.modTime) && fi.Size() == a.size {
		return a.key
	}
	raw, err := os.ReadFile(a.keyFile)
	if err != nil {
		a.key, a.loaded = nil, false
		return nil
	}
	k := strings.TrimSpace(string(raw))
	if k == "" {
		a.key = nil
	} else {
		a.key = []byte(k)
	}
	a.modTime, a.size, a.loaded = fi.ModTime(), fi.Size(), true
	return a.key
}

// available reports whether a usable shared secret is present.
func (a *ssoAuthenticator) available() bool {
	return a != nil && len(a.currentKey()) > 0
}

// ssoMAC computes lowercase_hex(HMAC-SHA256(key, username)).
func ssoMAC(key []byte, username string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(username))
	return hex.EncodeToString(m.Sum(nil))
}

// remoteIsLoopback reports whether remoteAddr (host:port, as in
// http.Request.RemoteAddr) is a loopback address: 127.0.0.0/8 or ::1.
// IPv4-mapped IPv6 (::ffff:127.0.0.1) is loopback as well (net.IP.IsLoopback).
func remoteIsLoopback(remoteAddr string) bool {
	host := strings.TrimSpace(remoteAddr)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// verify checks the SSO headers on r. It returns the panel username when the
// request comes from a loopback peer and the HMAC matches; otherwise "", false.
func (a *ssoAuthenticator) verify(r *http.Request) (string, bool) {
	if a == nil || r == nil {
		return "", false
	}
	if !remoteIsLoopback(r.RemoteAddr) {
		return "", false
	}
	user := strings.TrimSpace(r.Header.Get(SSOUserHeader))
	got := strings.TrimSpace(r.Header.Get(SSOAuthHeader))
	if user == "" || got == "" || len(user) > maxSSOUserLen {
		return "", false
	}
	if strings.ContainsAny(user, "\r\n\t") {
		return "", false
	}
	// Signature must be 64 hex chars (accept upper/mixed case on input, compare
	// the lowercase form); hmac.Equal is constant time.
	if len(got) != sha256.Size*2 {
		return "", false
	}
	got = strings.ToLower(got)
	key := a.currentKey()
	if len(key) == 0 {
		return "", false
	}
	want := ssoMAC(key, user)
	if !hmac.Equal([]byte(got), []byte(want)) {
		return "", false
	}
	return user, true
}
