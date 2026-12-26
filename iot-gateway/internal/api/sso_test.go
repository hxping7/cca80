package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testSSOKey    = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	testSSOKeyAlt = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
)

// testSSOSig is an independent implementation of the panel side of the
// contract: lowercase_hex(HMAC-SHA256(key, username)).
func testSSOSig(key, user string) string {
	m := hmac.New(sha256.New, []byte(key))
	m.Write([]byte(user))
	return hex.EncodeToString(m.Sum(nil))
}

// ssoHeaders builds the two headers the panel reverse proxy injects.
func ssoHeaders(key, user string) map[string]string {
	return map[string]string{SSOUserHeader: user, SSOAuthHeader: testSSOSig(key, user)}
}

// ssoDo sends a request with an explicit RemoteAddr (the only way to exercise
// the loopback-peer requirement) against h (e.pub = public /iot/ handler).
func ssoDo(e *apiEnv, h http.Handler, method, path string, body any, remote, token string, headers map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = remote
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return resp{code: rec.Code, body: rec.Body.Bytes(), hdr: rec.Header(), cook: rec.Result().Cookies()}
}

func mergeHdrs(parts ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, p := range parts {
		for k, v := range p {
			out[k] = v
		}
	}
	return out
}

// newSSOEnv: generated admin password => admin.must_change_password is TRUE,
// which lets every SSO test prove SSO is not gated by must_change_password.
// The key file is written with a trailing CRLF to pin the "trim whitespace"
// rule of the contract.
func newSSOEnv(t *testing.T, key string) (*apiEnv, string) {
	t.Helper()
	e := newAPIEnv(t, "")
	keyPath := filepath.Join(t.TempDir(), "sso.key")
	if key != "" {
		if err := os.WriteFile(keyPath, []byte(key+"\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	e.rebuildWithSSOKey(keyPath)
	return e, keyPath
}

// Valid SSO headers from loopback authenticate as the IoT admin user:
// /iot/api/auth/me returns 200 with "sso": true, the admin password-change
// gate is bypassed, and SSO wins over any stale bearer token / session cookie.
func TestSSOMeAndPriorityOverStaleCredentials(t *testing.T) {
	e, _ := newSSOEnv(t, testSSOKey)
	h := e.pub
	hdrs := ssoHeaders(testSSOKey, "alice")

	// Precondition: the mapped admin account is still flagged must_change_password.
	if u, _, ok, err := e.st.GetUser("admin"); err != nil || !ok || !u.MustChange {
		t.Fatalf("precondition: admin.MustChange = %v ok=%v err=%v, want true", u, ok, err)
	}

	// 1. me: 200 + sso:true, mapped to admin, panel user surfaced as sso_user.
	r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", hdrs)
	if r.code != 200 {
		t.Fatalf("sso me: %d %s", r.code, r.body)
	}
	m := r.json(t)
	if m["sso"] != true {
		t.Fatalf("sso me: sso=%v, want true (%s)", m["sso"], r.body)
	}
	if m["username"] != "admin" {
		t.Fatalf("sso me: username=%v, want admin", m["username"])
	}
	if m["sso_user"] != "alice" {
		t.Fatalf("sso me: sso_user=%v, want alice", m["sso_user"])
	}
	if m["must_change_password"] != false {
		t.Fatalf("sso me: must_change_password=%v, want false", m["must_change_password"])
	}

	// 2. Not blocked by must_change_password: protected reads succeed.
	if r := ssoDo(e, h, "GET", "/iot/api/devices", nil, "127.0.0.1:40001", "", hdrs); r.code != 200 {
		t.Fatalf("sso devices: %d %s", r.code, r.body)
	}
	if r := ssoDo(e, h, "GET", "/iot/api/rules", nil, "127.0.0.1:40001", "", hdrs); r.code != 200 {
		t.Fatalf("sso rules: %d %s", r.code, r.body)
	}

	// 3. IPv6 loopback and IPv4-mapped loopback are accepted as well.
	for _, remote := range []string{"[::1]:40002", "[::ffff:127.0.0.1]:40003", "127.0.0.2:40004"} {
		if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, remote, "", hdrs); r.code != 200 || r.json(t)["sso"] != true {
			t.Fatalf("sso me from %s: %d %s", remote, r.code, r.body)
		}
	}

	// 4. SSO takes priority over a stale/invalid IoT bearer token and/or cookie:
	//    an invalid old token must NOT block a valid SSO request.
	staleTok := strings.Repeat("deadbeef", 8) // 64 hex chars, not a real session
	cases := []struct {
		name  string
		token string
		extra map[string]string
	}{
		{"stale bearer token", staleTok, nil},
		{"stale session cookie", "", map[string]string{"Cookie": sessionCookie + "=stale-cookie-token"}},
		{"stale bearer + stale cookie", staleTok, map[string]string{"Cookie": sessionCookie + "=stale-cookie-token"}},
	}
	for _, c := range cases {
		hh := mergeHdrs(hdrs, c.extra)
		if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", c.token, hh); r.code != 200 || r.json(t)["sso"] != true {
			t.Fatalf("%s: me = %d %s", c.name, r.code, r.body)
		}
		if r := ssoDo(e, h, "GET", "/iot/api/devices", nil, "127.0.0.1:40001", c.token, hh); r.code != 200 {
			t.Fatalf("%s: devices = %d %s", c.name, r.code, r.body)
		}
	}

	// 5. No SSO headers -> original behaviour: 401 unauthorized (loopback or not).
	for _, remote := range []string{"127.0.0.1:40001", "192.0.2.10:5555"} {
		if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, remote, "", nil); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("no-auth me from %s: %d %s", remote, r.code, r.body)
		}
		if r := ssoDo(e, h, "GET", "/iot/api/devices", nil, remote, "", nil); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("no-auth devices from %s: %d %s", remote, r.code, r.body)
		}
	}

	// 6. Invalid old token alone (no SSO) -> 401 unauthorized, unchanged.
	if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", staleTok, nil); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("stale token only: %d %s", r.code, r.body)
	}
	if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", map[string]string{"Cookie": sessionCookie + "=stale"}); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("stale cookie only: %d %s", r.code, r.body)
	}

	// 7. The IoT login fallback still works; token sessions report sso:false.
	tok, lr := e.login(e.adminPW)
	if tok == "" {
		t.Fatalf("fallback login failed: %d %s", lr.code, lr.body)
	}
	if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", tok, nil); r.code != 200 || r.json(t)["sso"] != false {
		t.Fatalf("token me: %d %s", r.code, r.body)
	}
}

// Bad / forged / mismatched signatures are rejected with the original
// 401 {"error":{"code":"unauthorized"}}.
func TestSSOHMACFailures(t *testing.T) {
	e, _ := newSSOEnv(t, testSSOKey)
	h := e.pub
	good := testSSOSig(testSSOKey, "alice")
	cases := []struct {
		name string
		hdrs map[string]string
	}{
		{"signature of another user", map[string]string{SSOUserHeader: "bob", SSOAuthHeader: good}},
		{"wrong user for signature", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: testSSOSig(testSSOKey, "bob")}},
		{"signed with wrong key", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: testSSOSig(testSSOKeyAlt, "alice")}},
		{"signature of empty user", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: testSSOSig(testSSOKey, "")}},
		{"forged random hex", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: strings.Repeat("ab", 32)}},
		{"bit-flipped signature", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: flipFirstHex(good)}},
		{"missing auth header", map[string]string{SSOUserHeader: "alice"}},
		{"missing user header", map[string]string{SSOAuthHeader: good}},
		{"empty user with valid empty-user signature", map[string]string{SSOUserHeader: "", SSOAuthHeader: testSSOSig(testSSOKey, "")}},
		{"truncated signature", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: good[:63]}},
		{"over-long signature", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: good + "0"}},
		{"non-hex signature", map[string]string{SSOUserHeader: "alice", SSOAuthHeader: strings.Repeat("z", 64)}},
		{"uppercase-permuted header with wrong case-mix", map[string]string{SSOUserHeader: "admin", SSOAuthHeader: good}},
	}
	for _, c := range cases {
		if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", c.hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("%s: me = %d %s", c.name, r.code, r.body)
		}
		if r := ssoDo(e, h, "GET", "/iot/api/devices", nil, "127.0.0.1:40001", "", c.hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("%s: devices = %d %s", c.name, r.code, r.body)
		}
	}
	// Control: the genuine header pair is accepted (rules out a broken harness).
	if r := ssoDo(e, h, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(testSSOKey, "alice")); r.code != 200 || r.json(t)["sso"] != true {
		t.Fatalf("control valid sso: %d %s", r.code, r.body)
	}
}

func flipFirstHex(s string) string {
	if strings.HasPrefix(s, "0") {
		return "1" + s[1:]
	}
	return "0" + s[1:]
}

// A correct header pair from a non-loopback peer is rejected (RemoteAddr is the
// only trust anchor; the panel proxy is the sole legitimate caller via 127.0.0.1).
func TestSSONonLoopbackRejected(t *testing.T) {
	e, _ := newSSOEnv(t, testSSOKey)
	hdrs := ssoHeaders(testSSOKey, "alice")
	for _, remote := range []string{"192.0.2.10:5555", "192.168.1.50:40000", "10.0.0.7:1234", "203.0.113.9:80", "[2001:db8::1]:443", "0.0.0.0:1"} {
		if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, remote, "", hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("sso me from %s: %d %s", remote, r.code, r.body)
		}
		if r := ssoDo(e, e.pub, "GET", "/iot/api/devices", nil, remote, "", hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("sso devices from %s: %d %s", remote, r.code, r.body)
		}
	}
}

func TestRemoteIsLoopback(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:40001", true},
		{"127.0.0.1", true},
		{"127.0.0.2:1", true},
		{"127.255.255.254:65535", true},
		{"[::1]:443", true},
		{"::1", true},
		{"[::ffff:127.0.0.1]:5555", true},
		{"192.168.1.253:5555", false},
		{"192.0.2.10:5555", false},
		{"10.0.0.1:80", false},
		{"0.0.0.0:1", false},
		{"[::]:80", false},
		{"[2001:db8::1]:80", false},
		{"[::ffff:192.168.1.2]:80", false},
		{"", false},
		{"garbage", false},
		{"127.0.0.1.example:80", false},
	}
	for _, c := range cases {
		if got := remoteIsLoopback(c.addr); got != c.want {
			t.Errorf("remoteIsLoopback(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}

// No key file (missing, empty or whitespace-only) disables SSO: forged headers
// are ignored, 401 unauthorized stays, and the IoT login fallback keeps working.
func TestSSOWithoutKeyFallsBackToIoTAuth(t *testing.T) {
	hdrs := ssoHeaders(testSSOKey, "alice")

	// (a) key file missing entirely — newAPIEnv points SSOKeyFile at a nonexistent path.
	e := newAPIEnv(t, "")
	if e.srv.sso.available() {
		t.Fatalf("precondition: SSO should be unavailable without a key file")
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("missing key me: %d %s", r.code, r.body)
	}
	// IoT login fallback via the public /iot/ handler still works.
	lr := ssoDo(e, e.pub, "POST", "/iot/api/auth/login", map[string]any{"username": "admin", "password": e.adminPW}, "127.0.0.1:40001", "", nil)
	if lr.code != 200 {
		t.Fatalf("fallback login: %d %s", lr.code, lr.body)
	}
	tok := lr.json(t)["token"].(string)
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", tok, nil); r.code != 200 || r.json(t)["sso"] != false {
		t.Fatalf("fallback me: %d %s", r.code, r.body)
	}

	// (b) key file present but empty / whitespace-only -> disabled as well.
	for _, content := range []string{"", "   \n\t\r\n", "\n"} {
		e2 := newAPIEnv(t, "")
		kp := filepath.Join(t.TempDir(), "sso.key")
		if err := os.WriteFile(kp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		e2.rebuildWithSSOKey(kp)
		if e2.srv.sso.available() {
			t.Fatalf("whitespace-only key %q must disable SSO", content)
		}
		if r := ssoDo(e2, e2.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", hdrs); r.code != 401 || errCode(t, r) != "unauthorized" {
			t.Fatalf("whitespace key %q: %d %s", content, r.code, r.body)
		}
		if r := ssoDo(e2, e2.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(content, "alice")); r.code != 401 {
			t.Fatalf("whitespace key %q signed with itself: %d %s", content, r.code, r.body)
		}
	}
}

// SSO-authenticated writes still require X-CSRF: 1 (SSO is not bearer-token
// style; the viaBearer bypass does not apply). SSO logout revokes nothing in
// the IoT session store; password change is refused with sso_managed.
func TestSSORequiresCSRFForWrites(t *testing.T) {
	e, _ := newSSOEnv(t, testSSOKey)
	hdrs := ssoHeaders(testSSOKey, "alice")
	withCSRF := mergeHdrs(hdrs, map[string]string{"X-CSRF": "1"})
	badCSRF := mergeHdrs(hdrs, map[string]string{"X-CSRF": "true"})

	// Writes without a valid X-CSRF are rejected before any handler runs.
	for _, h := range []map[string]string{hdrs, badCSRF} {
		if r := ssoDo(e, e.pub, "POST", "/iot/api/auth/logout", map[string]any{}, "127.0.0.1:40001", "", h); r.code != 403 || errCode(t, r) != "csrf_failed" {
			t.Fatalf("sso logout without csrf: %d %s", r.code, r.body)
		}
		if r := ssoDo(e, e.pub, "POST", "/iot/api/auth/password", map[string]any{"old_password": e.adminPW, "new_password": "NewPass12345"}, "127.0.0.1:40001", "", h); r.code != 403 || errCode(t, r) != "csrf_failed" {
			t.Fatalf("sso password without csrf: %d %s", r.code, r.body)
		}
	}

	// A real IoT session (fallback login) must survive an SSO logout.
	tok, lr := e.login(e.adminPW)
	if tok == "" {
		t.Fatalf("fallback login failed: %d %s", lr.code, lr.body)
	}

	// SSO logout with X-CSRF: 200 {"ok":true,"sso":true}, and no Set-Cookie
	// (there is no IoT cookie to clear in SSO mode).
	out := ssoDo(e, e.pub, "POST", "/iot/api/auth/logout", map[string]any{}, "127.0.0.1:40001", "", withCSRF)
	if out.code != 200 {
		t.Fatalf("sso logout: %d %s", out.code, out.body)
	}
	om := out.json(t)
	if om["ok"] != true || om["sso"] != true {
		t.Fatalf("sso logout body: %s", out.body)
	}
	if len(out.cook) != 0 {
		t.Fatalf("sso logout must not set cookies: %+v", out.cook)
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", tok, nil); r.code != 200 || r.json(t)["sso"] != false {
		t.Fatalf("IoT session revoked by SSO logout: %d %s", r.code, r.body)
	}

	// SSO password change: refused (sso_managed) and admin password unchanged.
	pr := ssoDo(e, e.pub, "POST", "/iot/api/auth/password", map[string]any{"old_password": e.adminPW, "new_password": "NewPass12345"}, "127.0.0.1:40001", "", withCSRF)
	if pr.code != 403 || errCode(t, pr) != "sso_managed" {
		t.Fatalf("sso password: %d %s", pr.code, pr.body)
	}
	if _, lr2 := e.login(e.adminPW); lr2.code != 200 {
		t.Fatalf("admin password was mutated by an SSO request: %d %s", lr2.code, lr2.body)
	}

	// SSO-authenticated read + a state-changing write that needs CSRF:
	// POST /iot/api/rules without X-CSRF is csrf_failed; with X-CSRF it passes auth.
	if r := ssoDo(e, e.pub, "POST", "/iot/api/rules", map[string]any{}, "127.0.0.1:40001", "", hdrs); r.code != 403 || errCode(t, r) != "csrf_failed" {
		t.Fatalf("sso create rule without csrf: %d %s", r.code, r.body)
	}
	if r := ssoDo(e, e.pub, "POST", "/iot/api/rules", map[string]any{"name": "sso-rule", "enabled": false, "conditions": []any{}, "actions": []any{}}, "127.0.0.1:40001", "", withCSRF); r.code == 401 || r.code == 403 {
		t.Fatalf("sso create rule with csrf should pass auth: %d %s", r.code, r.body)
	}
}

// Rotating/removing the key file takes effect without restarting the server.
func TestSSOKeyFileReloadWithoutRestart(t *testing.T) {
	e, keyPath := newSSOEnv(t, testSSOKey)
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(testSSOKey, "alice")); r.code != 200 {
		t.Fatalf("before rotation: %d %s", r.code, r.body)
	}
	// Different length guarantees a size change => reload regardless of mtime granularity.
	newKey := testSSOKeyAlt + "00"
	if err := os.WriteFile(keyPath, []byte(newKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(testSSOKey, "alice")); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("old key after rotation: %d %s", r.code, r.body)
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(newKey, "alice")); r.code != 200 || r.json(t)["sso"] != true {
		t.Fatalf("new key after rotation: %d %s", r.code, r.body)
	}
	// Removing the key disables SSO again.
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(newKey, "alice")); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("after removal: %d %s", r.code, r.body)
	}
	// Re-creating it re-enables SSO.
	if err := os.WriteFile(keyPath, []byte(testSSOKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := ssoDo(e, e.pub, "GET", "/iot/api/auth/me", nil, "127.0.0.1:40001", "", ssoHeaders(testSSOKey, "alice")); r.code != 200 {
		t.Fatalf("after re-create: %d %s", r.code, r.body)
	}
}

// Wire format of the signature + env/config key path resolution.
func TestSSOMACFormatAndKeyFileResolution(t *testing.T) {
	got := ssoMAC([]byte(testSSOKey), "alice")
	if want := testSSOSig(testSSOKey, "alice"); got != want {
		t.Fatalf("ssoMAC = %q, want %q", got, want)
	}
	if len(got) != 64 || strings.ToLower(got) != got {
		t.Fatalf("ssoMAC must be 64 lowercase hex chars: %q", got)
	}
	// Key bytes are the trimmed file content, username is its UTF-8 bytes.
	a := newSSOAuthenticator("")
	if a.keyFile != DefaultSSOKeyFile {
		t.Fatalf("default key file = %q, want %q", a.keyFile, DefaultSSOKeyFile)
	}
	t.Setenv(SSOKeyFileEnv, "/tmp/env-sso.key")
	if a := newSSOAuthenticator(""); a.keyFile != "/tmp/env-sso.key" {
		t.Fatalf("env key file = %q, want /tmp/env-sso.key", a.keyFile)
	}
	if a := newSSOAuthenticator("/tmp/explicit.key"); a.keyFile != "/tmp/explicit.key" {
		t.Fatalf("explicit key file = %q, want /tmp/explicit.key", a.keyFile)
	}
	// No key configured -> verify never panics or accepts.
	if _, ok := (&ssoAuthenticator{keyFile: filepath.Join(t.TempDir(), "absent.key")}).verify(httptest.NewRequest("GET", "/", nil)); ok {
		t.Fatalf("verify with missing key must be false")
	}
}
