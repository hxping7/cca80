package app

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"firerouter-panel/internal/auth"
	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

const testSSOKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func writeTestSSOKeyFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sso.key")
	if content != "" {
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func newIoTTestAppWithKeyFile(t *testing.T, upstream, keyFile string) *App {
	t.Helper()
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	salt := store.NewSalt()
	_ = st.Update(func(d *store.Data) {
		d.AdminSalt = salt
		d.AdminPasswordHash = store.HashPassword("admin123", salt)
	})
	hc := helperclient.New(helperclient.Config{})
	return New(Config{
		Store:         st,
		Helper:        hc,
		Version:       "test",
		IoTUpstream:   upstream,
		IoTSSOKeyFile: keyFile,
	})
}

func newIoTTestApp(t *testing.T, upstream string) (*App, string) {
	t.Helper()
	keyFile := writeTestSSOKeyFile(t, testSSOKey+"\n")
	a := newIoTTestAppWithKeyFile(t, upstream, keyFile)
	return a, loginPanelToken(t, a)
}

func loginPanelToken(t *testing.T, a *App) string {
	t.Helper()
	req := httptest.NewRequest("POST", "http://panel.test/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("panel login: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("panel login token: err=%v body=%s", err, rec.Body.String())
	}
	return out.Token
}

func expectedSSOMAC(key, username string) string {
	m := hmac.New(sha256.New, []byte(key))
	_, _ = m.Write([]byte(username))
	return hex.EncodeToString(m.Sum(nil))
}

func errorFields(t *testing.T, rec *httptest.ResponseRecorder) (code, message string) {
	t.Helper()
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("invalid JSON error body: %v body=%q", err, rec.Body.String())
	}
	return body.Error.Code, body.Error.Message
}

func TestIoTProxyUnauthenticatedReturns401ForAPIAnd302ForPages(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	a, _ := newIoTTestApp(t, upstream.URL)

	for _, tc := range []struct {
		method string
		target string
	}{
		{"GET", "/iot/api/healthz"},
		{"GET", "/iot/api/auth/me"},
		{"GET", "/iot/api/events/stream?token=abc"},
		{"GET", "/iot/api/"},
		{"POST", "/iot/api/devices"},
	} {
		req := httptest.NewRequest(tc.method, "http://panel.test"+tc.target, nil)
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: status=%d want 401 body=%s", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s %s: Cache-Control=%q want no-store", tc.method, tc.target, cc)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s %s: Content-Type=%q", tc.method, tc.target, ct)
		}
		code, msg := errorFields(t, rec)
		if code != "sso_required" || msg != "请先登录 firerouter" {
			t.Fatalf("%s %s: error=%q/%q body=%s", tc.method, tc.target, code, msg, rec.Body.String())
		}
	}

	// 未登录页面导航（GET 非 /iot/api/）：
	//  - /iot 与 /iot/ 固定 302 到 /login?redirect=%2Fiot%2Fdevices（整合后的面板 SPA 设备页）；
	//  - 其余 /iot/* SPA 路径 302 到 /login?redirect=<QueryEscape(RequestURI)>。
	for _, tc := range []struct {
		target  string
		wantLoc string
	}{
		{"/iot", "/login?redirect=%2Fiot%2Fdevices"},
		{"/iot/", "/login?redirect=%2Fiot%2Fdevices"},
		{"/iot/?from=bookmark", "/login?redirect=%2Fiot%2Fdevices"},
		{"/iot/devices", "/login?redirect=" + url.QueryEscape("/iot/devices")},
		{"/iot/devices/dev-1", "/login?redirect=" + url.QueryEscape("/iot/devices/dev-1")},
		{"/iot/devices?room=%E9%AA%8C%E8%AF%81", "/login?redirect=" + url.QueryEscape("/iot/devices?room=%E9%AA%8C%E8%AF%81")},
		{"/iot/rules", "/login?redirect=" + url.QueryEscape("/iot/rules")},
		{"/iot/rules/new", "/login?redirect=" + url.QueryEscape("/iot/rules/new")},
		{"/iot/rules/r-1?x=1", "/login?redirect=" + url.QueryEscape("/iot/rules/r-1?x=1")},
		{"/iot/logs", "/login?redirect=" + url.QueryEscape("/iot/logs")},
		{"/iot/settings", "/login?redirect=" + url.QueryEscape("/iot/settings")},
		{"/iot/system", "/login?redirect=" + url.QueryEscape("/iot/system")},
	} {
		req := httptest.NewRequest("GET", "http://panel.test"+tc.target, nil)
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusFound {
			t.Fatalf("GET %s: status=%d want 302 body=%s", tc.target, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Location"); got != tc.wantLoc {
			t.Fatalf("GET %s: Location=%q want %q", tc.target, got, tc.wantLoc)
		}
		if !strings.HasPrefix(tc.wantLoc, "/login?redirect=%2F") {
			t.Fatalf("GET %s: non-relative/unescaped redirect %q", tc.target, tc.wantLoc)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET %s: Cache-Control=%q want no-store", tc.target, cc)
		}
	}
	// 非 GET 非 API 的 /iot 路径返回 JSON 405（未登录也一样，不转发上游）。
	for _, tc := range []struct{ method, target string }{
		{"POST", "/iot/devices"},
		{"PUT", "/iot/rules/new"},
		{"DELETE", "/iot/settings"},
		{"PATCH", "/iot/system"},
		{"OPTIONS", "/iot/devices/dev-1"},
	} {
		req := httptest.NewRequest(tc.method, "http://panel.test"+tc.target, nil)
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status=%d want 405 body=%s", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
			t.Fatalf("%s %s: Allow=%q want GET", tc.method, tc.target, allow)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("%s %s: Content-Type=%q want JSON", tc.method, tc.target, ct)
		}
		if code, _ := errorFields(t, rec); code != "method_not_allowed" {
			t.Fatalf("%s %s: error code=%q", tc.method, tc.target, code)
		}
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("unauthenticated/non-API requests reached upstream %d times, want 0", got)
	}

	// 精确检查编码结果：/iot/ 与 /iot 均固定回 /iot/devices。
	for _, target := range []string{"/iot/", "/iot"} {
		req := httptest.NewRequest("GET", "http://panel.test"+target, nil)
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if loc := rec.Header().Get("Location"); loc != "/login?redirect=%2Fiot%2Fdevices" {
			t.Fatalf("%s redirect = %q, want /login?redirect=%%2Fiot%%2Fdevices", target, loc)
		}
	}
}

func TestIoTProxyAuthenticatedInjectsSSOStripsSpoofedHeadersAndLegacyCredentials(t *testing.T) {
	type captured struct {
		method, path, rawQuery     string
		authz, ssoUser, ssoAuth    string
		userHeaders, authHeaders   []string
		cookie, csrf, xUpstream    string
		fwdHost, fwdProto, fwdPort string
		fwdFor, forwarded          string
		bodyLen                    int
	}
	got := make(chan captured, 1)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- captured{
			method: r.Method, path: r.URL.Path, rawQuery: r.URL.RawQuery,
			authz: r.Header.Get("Authorization"), ssoUser: r.Header.Get("X-FireRouter-User"), ssoAuth: r.Header.Get("X-FireRouter-Auth"),
			userHeaders: r.Header.Values("X-FireRouter-User"), authHeaders: r.Header.Values("X-FireRouter-Auth"),
			cookie: r.Header.Get("Cookie"), csrf: r.Header.Get("X-CSRF"), xUpstream: r.Header.Get("X-Upstream"),
			fwdHost: r.Header.Get("X-Forwarded-Host"), fwdProto: r.Header.Get("X-Forwarded-Proto"), fwdPort: r.Header.Get("X-Forwarded-Port"),
			fwdFor: r.Header.Get("X-Forwarded-For"), forwarded: r.Header.Get("Forwarded"), bodyLen: len(body),
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream", "iot")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "body_len": len(body)})
	}))
	defer upstream.Close()
	a, token := newIoTTestApp(t, upstream.URL)

	payload := bytes.Repeat([]byte("a"), 1300*1024) // ≥1MiB：面板中间件不得拦截
	req := httptest.NewRequest("POST", "http://panel.test/iot/api/devices?room=%E9%AA%8C%E8%AF%81&x=1", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token) // 合法面板 Bearer，但转发前必须剥除
	req.Header.Set("Cookie", "theme=dark; firerouteriot_session=client-cookie; firerouter_session="+token+"; lang=zh")
	req.Header.Set("X-CSRF", "1")
	// 客户端伪造 SSO 头（含多个值/非规范大小写），转发前必须全部剥除。
	req.Header.Set("X-FireRouter-User", "spoof-user")
	req.Header.Set("X-FireRouter-Auth", "deadbeef")
	req.Header["x-firerouter-user"] = []string{"spoof-a", "spoof-b"}
	req.Header["X-FIREROUTER-AUTH"] = []string{"spoof-c", "spoof-d"}
	req.Header.Set("X-Forwarded-Host", "console.example.test")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-Port", "443")
	req.Header.Set("X-Forwarded-For", "10.0.0.8")
	req.Header.Set("Forwarded", "for=10.0.0.8;proto=https")

	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Upstream") != "iot" {
		t.Fatalf("response header X-Upstream missing: %q", rec.Header().Get("X-Upstream"))
	}
	c := <-got
	if c.method != "POST" || c.path != "/iot/api/devices" {
		t.Fatalf("upstream got %s %s, want POST /iot/api/devices", c.method, c.path)
	}
	if c.rawQuery != "room=%E9%AA%8C%E8%AF%81&x=1" {
		t.Fatalf("query altered: %q", c.rawQuery)
	}
	if c.authz != "" {
		t.Fatalf("Authorization leaked to upstream: %q", c.authz)
	}
	wantMAC := expectedSSOMAC(testSSOKey, "admin")
	if c.ssoUser != "admin" || c.ssoAuth != wantMAC {
		t.Fatalf("SSO headers = user %q auth %q, want admin / %q", c.ssoUser, c.ssoAuth, wantMAC)
	}
	if len(c.userHeaders) != 1 || c.userHeaders[0] != "admin" || len(c.authHeaders) != 1 || c.authHeaders[0] != wantMAC {
		t.Fatalf("spoofed SSO headers not fully stripped: user=%v auth=%v", c.userHeaders, c.authHeaders)
	}
	if strings.Contains(c.cookie, "firerouteriot_session") {
		t.Fatalf("legacy firerouteriot_session leaked: %q", c.cookie)
	}
	for _, want := range []string{"firerouter_session=" + token, "theme=dark", "lang=zh"} {
		if !strings.Contains(c.cookie, want) {
			t.Fatalf("cookie %q missing from upstream Cookie %q", want, c.cookie)
		}
	}
	if c.csrf != "1" {
		t.Fatalf("X-CSRF not preserved: %q", c.csrf)
	}
	if c.fwdHost != "console.example.test" || c.fwdProto != "https" || c.fwdPort != "443" {
		t.Fatalf("X-Forwarded-* not preserved: host=%q proto=%q port=%q", c.fwdHost, c.fwdProto, c.fwdPort)
	}
	if !strings.Contains(c.fwdFor, "10.0.0.8") || !strings.Contains(c.forwarded, "for=10.0.0.8") {
		t.Fatalf("X-Forwarded-For/Forwarded not preserved: xff=%q forwarded=%q", c.fwdFor, c.forwarded)
	}
	if c.bodyLen != len(payload) {
		t.Fatalf("upstream body length = %d, want %d", c.bodyLen, len(payload))
	}
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if int(resp["body_len"].(float64)) != len(payload) {
		t.Fatalf("response body len = %v", resp["body_len"])
	}
}

func TestIoTProxyBearerOnlySessionWorksAndNoLegacyCookie(t *testing.T) {
	type captured struct{ authz, cookie, user, sig, path string }
	got := make(chan captured, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got <- captured{authz: r.Header.Get("Authorization"), cookie: r.Header.Get("Cookie"), user: r.Header.Get("X-FireRouter-User"), sig: r.Header.Get("X-FireRouter-Auth"), path: r.URL.Path}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	a, token := newIoTTestApp(t, upstream.URL)

	req := httptest.NewRequest("GET", "http://panel.test/iot/api/healthz", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	// 同时带一个失效的面板 Cookie 与旧 IoT Cookie，Bearer 仍应作为有效会话通过。
	req.Header.Set("Cookie", "firerouter_session=stale-invalid; firerouteriot_session=legacy; keep=1")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("Bearer-only /iot/api/healthz: status=%d body=%s", rec.Code, rec.Body.String())
	}
	c := <-got
	if c.path != "/iot/api/healthz" || c.user != "admin" || c.sig != expectedSSOMAC(testSSOKey, "admin") {
		t.Fatalf("upstream got %+v", c)
	}
	if c.authz != "" {
		t.Fatalf("Bearer Authorization leaked: %q", c.authz)
	}
	if strings.Contains(c.cookie, "firerouteriot_session") || !strings.Contains(c.cookie, "keep=1") {
		t.Fatalf("cookie filtering wrong: %q", c.cookie)
	}
	if !strings.Contains(c.cookie, "firerouter_session=stale-invalid") {
		t.Fatalf("other panel cookie not preserved: %q", c.cookie)
	}
}

func TestIoTProxyFailsClosedWhenSSOKeyUnavailable(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	cases := []struct {
		name    string
		keyFile func(t *testing.T) string
	}{
		{"missing", func(t *testing.T) string { return writeTestSSOKeyFile(t, "") }},
		{"unreadable-directory", func(t *testing.T) string { return t.TempDir() }},
		{"empty", func(t *testing.T) string { return writeTestSSOKeyFile(t, "\n") }},
		{"malformed", func(t *testing.T) string { return writeTestSSOKeyFile(t, "not-a-valid-64-hex-key\n") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keyFile := tc.keyFile(t)
			a := newIoTTestAppWithKeyFile(t, upstream.URL, keyFile)
			token := loginPanelToken(t, a)

			for _, target := range []string{"/iot/api/healthz", "/iot/api/devices", "/iot/api/events/stream"} {
				req := httptest.NewRequest("GET", "http://panel.test"+target, nil)
				req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
				rec := httptest.NewRecorder()
				a.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusServiceUnavailable {
					t.Fatalf("%s %s: status=%d want 503 body=%s", tc.name, target, rec.Code, rec.Body.String())
				}
				if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
					t.Fatalf("%s %s: Cache-Control=%q want no-store", tc.name, target, cc)
				}
				code, msg := errorFields(t, rec)
				if code != "sso_unavailable" || msg != "SSO 密钥不可用" {
					t.Fatalf("%s %s: error=%q/%q body=%s", tc.name, target, code, msg, rec.Body.String())
				}
			}
			// 面板 SPA 的 /iot/ 入口不访问 IoT 上游、不需要 SSO key：已登录仍 302 /iot/devices。
			req := httptest.NewRequest("GET", "http://panel.test/iot/", nil)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
			rec := httptest.NewRecorder()
			a.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/iot/devices" {
				t.Fatalf("%s: GET /iot/ with unavailable key: status=%d location=%q", tc.name, rec.Code, rec.Header().Get("Location"))
			}
		})
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("fail-closed requests reached upstream %d times, want 0", got)
	}
}

func TestIoTProxyUsesEnvSSOKeyFileOverride(t *testing.T) {
	keyFile := writeTestSSOKeyFile(t, testSSOKey+"\n")
	t.Setenv("FIREROUTER_IOT_SSO_KEY_FILE", keyFile)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-FireRouter-Auth") != expectedSSOMAC(testSSOKey, "admin") {
			t.Errorf("upstream SSO auth = %q", r.Header.Get("X-FireRouter-Auth"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()
	// 显式为空 -> 由 FIREROUTER_IOT_SSO_KEY_FILE 决定路径。
	a := newIoTTestAppWithKeyFile(t, upstream.URL, "")
	token := loginPanelToken(t, a)
	req := httptest.NewRequest("GET", "http://panel.test/iot/api/healthz", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestIoTSPARoutesServePanelSPAAndNoIoTIndependentFrontend(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if r.URL.Path == "/iot/api/healthz" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":"ok","version":"test"}`)
			return
		}
		// 任何非 API 页面/静态请求都不应到达 IoT 上游（旧独立 IoT 前端已下线）。
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<div id="app">IOT-CONSOLE</div>`)
	}))
	defer upstream.Close()
	a, token := newIoTTestApp(t, upstream.URL)

	// 已登录 GET /iot 与 /iot/：302 到面板 SPA 的 /iot/devices（不再 301 到独立 IoT 页面）。
	for _, target := range []string{"/iot", "/iot/", "/iot/?from=bookmark", "/iot?from=bookmark"} {
		req := httptest.NewRequest("GET", "http://panel.test"+target, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/iot/devices" {
			t.Fatalf("GET %s: status=%d location=%q want 302 /iot/devices", target, rec.Code, rec.Header().Get("Location"))
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("GET %s: Cache-Control=%q want no-store", target, cc)
		}
	}

	// 已登录其余 /iot/* 非 API GET：直接服务面板 SPA（firerouter 壳），不代理 IoT 独立页面/静态资源。
	for _, target := range []string{
		"/iot/devices",
		"/iot/devices/dev-1",
		"/iot/devices/dev-1?tab=telemetry",
		"/iot/rules",
		"/iot/rules/new",
		"/iot/rules/r-1",
		"/iot/logs",
		"/iot/settings",
		"/iot/system",
		"/iot/#/login-placeholder", // 服务端只看到 /iot/ 时已由上面 302 到 /iot/devices
	} {
		if strings.Contains(target, "#") {
			continue
		}
		req := httptest.NewRequest("GET", "http://panel.test"+target, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		body := rec.Body.String()
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d want 200 body=%s", target, rec.Code, body)
		}
		if !strings.Contains(body, "firerouter") {
			t.Fatalf("GET %s: body is not panel firerouter SPA: %q", target, body)
		}
		if strings.Contains(body, "IOT-CONSOLE") || strings.Contains(body, "iot-static") {
			t.Fatalf("GET %s: leaked independent IoT frontend: %q", target, body)
		}
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("logged-in SPA page requests reached IoT upstream %d times, want 0", got)
	}

	// 旧独立 IoT 静态资源已下线：匿名与已登录都必须 404 JSON（no-store），不得 302/SPA/代理上游。
	legacyStatic := []string{
		"/iot/manifest.webmanifest",
		"/iot/sw.js",
		"/iot/styles.css",
		"/iot/favicon.svg",
		"/iot/js/",
		"/iot/js/app.js",
		"/iot/js/app.js?v=1",
		"/iot/js",
		"/iot/index.html",
	}
	for _, authed := range []bool{false, true} {
		for _, target := range legacyStatic {
			req := httptest.NewRequest("GET", "http://panel.test"+target, nil)
			if authed {
				req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
			}
			rec := httptest.NewRecorder()
			a.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("GET %s (authed=%v): status=%d want 404 body=%s", target, authed, rec.Code, rec.Body.String())
			}
			if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
				t.Fatalf("GET %s (authed=%v): Cache-Control=%q want no-store", target, authed, cc)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Fatalf("GET %s (authed=%v): Content-Type=%q want application/json", target, authed, ct)
			}
			if loc := rec.Header().Get("Location"); loc != "" {
				t.Fatalf("GET %s (authed=%v): Location=%q want empty (no redirect)", target, authed, loc)
			}
			body := rec.Body.String()
			if strings.Contains(body, "firerouter") && strings.Contains(body, "<html") {
				t.Fatalf("GET %s (authed=%v): returned SPA HTML: %q", target, authed, body)
			}
			var env struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(body), &env); err != nil {
				t.Fatalf("GET %s (authed=%v): body is not JSON: %v body=%q", target, authed, err, body)
			}
			if env.Error.Code != "not_found" || !strings.Contains(env.Error.Message, "旧独立 IoT 静态资源已下线") {
				t.Fatalf("GET %s (authed=%v): error=%+v want not_found + legacy message", target, authed, env.Error)
			}
		}
		// 非 GET 到 legacy 静态路径同样 404 JSON（不属于合法 SPA 路由）。
		req := httptest.NewRequest("POST", "http://panel.test/iot/manifest.webmanifest", nil)
		if authed {
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		}
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("POST /iot/manifest.webmanifest (authed=%v): status=%d want 404 body=%s", authed, rec.Code, rec.Body.String())
		}
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("legacy static requests reached IoT upstream %d times, want 0", got)
	}

	// 面板自己的 manifest 保持 200 JSON（与 /iot/manifest.webmanifest 的 404 形成对照）。
	req := httptest.NewRequest("GET", "http://panel.test/manifest.webmanifest", nil)
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /manifest.webmanifest: status=%d want 200", rec.Code)
	}
	var manifest map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
		t.Fatalf("GET /manifest.webmanifest: not JSON: %v body=%q", err, rec.Body.String())
	}
	if manifest["name"] != "firerouter" {
		t.Fatalf("GET /manifest.webmanifest: name=%v want firerouter", manifest["name"])
	}

	// 非 GET 非 API（已登录）：JSON 405，Allow: GET，不转发上游。
	for _, tc := range []struct{ method, target string }{
		{"POST", "/iot/devices"},
		{"PUT", "/iot/rules/r-1"},
		{"DELETE", "/iot/settings"},
		{"PATCH", "/iot/system"},
		{"OPTIONS", "/iot/logs"},
	} {
		req := httptest.NewRequest(tc.method, "http://panel.test"+tc.target, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s %s: status=%d want 405 body=%s", tc.method, tc.target, rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("%s %s: Allow=%q", tc.method, tc.target, rec.Header().Get("Allow"))
		}
		if code, _ := errorFields(t, rec); code != "method_not_allowed" {
			t.Fatalf("%s %s: error code=%q", tc.method, tc.target, code)
		}
	}
	if got := upstreamHits.Load(); got != 0 {
		t.Fatalf("non-GET non-API reached IoT upstream %d times, want 0", got)
	}

	// /iot/api/* 仍然走受保护代理（行为/SSO 契约不变），可到达 IoT 上游。
	req = httptest.NewRequest("GET", "http://panel.test/iot/api/healthz", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("GET /iot/api/healthz: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := upstreamHits.Load(); got != 1 {
		t.Fatalf("API request upstream hits = %d, want 1", got)
	}

	// 非 /iot 前缀的 /iotx 仍走面板 SPA，不被误代理（也无需登录）。
	req = httptest.NewRequest("GET", "http://panel.test/iotx", nil)
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "firerouter") {
		t.Fatalf("/iotx should stay panel SPA: %d", rec.Code)
	}
	// 面板 /api/ 鉴权不受影响。
	req = httptest.NewRequest("GET", "http://panel.test/api/system/status", nil)
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("panel API auth unaffected check: status=%d", rec.Code)
	}
}

func TestIoTProxySSEStreamsHelloWithSSO(t *testing.T) {
	release := make(chan struct{})
	gotReq := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/iot/api/events/stream" || r.URL.RawQuery != "token=abc" {
			http.NotFound(w, r)
			return
		}
		gotReq <- r.Header.Get("X-FireRouter-User") + "|" + r.Header.Get("X-FireRouter-Auth")
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "no flush", 500)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: hello\ndata: {\"version\":\"test\"}\n\n")
		fl.Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "event: device.online\ndata: {\"device_id\":\"d1\"}\n\n")
		fl.Flush()
	}))
	defer upstream.Close()

	a, token := newIoTTestApp(t, upstream.URL)
	panel := httptest.NewServer(a.Handler())
	defer panel.Close()

	req, err := http.NewRequest("GET", panel.URL+"/iot/api/events/stream?token=abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE headers: status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	type readResult struct {
		lines string
		err   error
	}
	gotHello := make(chan readResult, 1)
	go func() {
		br := bufio.NewReader(resp.Body)
		var b strings.Builder
		for i := 0; i < 3; i++ {
			line, err := br.ReadString('\n')
			b.WriteString(line)
			if err != nil {
				gotHello <- readResult{b.String(), err}
				return
			}
		}
		gotHello <- readResult{b.String(), nil}
	}()
	select {
	case res := <-gotHello:
		if res.err != nil || !strings.Contains(res.lines, "event: hello") || !strings.Contains(res.lines, `"version":"test"`) {
			t.Fatalf("SSE hello not streamed before upstream completed: lines=%q err=%v", res.lines, res.err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("timed out waiting for SSE hello through panel proxy (buffered?)")
	}
	close(release)

	if got := <-gotReq; got != "admin|"+expectedSSOMAC(testSSOKey, "admin") {
		t.Fatalf("SSE upstream SSO headers = %q", got)
	}
}

func TestIoTProxyUpstreamUnavailable(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := upstream.URL
	upstream.Close()

	a, token := newIoTTestApp(t, deadURL)
	req := httptest.NewRequest("GET", "http://panel.test/iot/api/healthz", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body=%s)", rec.Code, rec.Body.String())
	}
	code, _ := errorFields(t, rec)
	if code != "iot_unavailable" {
		t.Fatalf("error code = %q body=%s", code, rec.Body.String())
	}
}

func TestPanelCookieOnlyLogoutRevokesIoTAccess(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer upstream.Close()
	a, token := newIoTTestApp(t, upstream.URL)

	// 同源裸 POST（仅 Cookie，无 Content-Type / 无 X-CSRF / 空 body），模拟 IoT SSO 前端退出调用。
	req := httptest.NewRequest("POST", "http://panel.test/api/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cookie-only logout: status=%d body=%s", rec.Code, rec.Body.String())
	}
	setCookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(setCookie, auth.CookieName+"=") || !strings.Contains(strings.ToLower(setCookie), "max-age=0") {
		t.Fatalf("logout did not clear panel cookie: Set-Cookie=%q", setCookie)
	}

	// 已注销的 Cookie 立即失效：/iot/ 与 /iot/devices 都回到面板登录页（目标 /iot/devices）。
	for _, target := range []string{"/iot/", "/iot/devices"} {
		req = httptest.NewRequest("GET", "http://panel.test"+target, nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		rec = httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/login?redirect=%2Fiot%2Fdevices" {
			t.Fatalf("after logout %s: status=%d location=%q", target, rec.Code, rec.Header().Get("Location"))
		}
	}
	// 已注销的 Cookie 访问 API 也立即 401 sso_required。
	req = httptest.NewRequest("GET", "http://panel.test/iot/api/healthz", nil)
	req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	rec = httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout /iot/api/healthz: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if code, _ := errorFields(t, rec); code != "sso_required" {
		t.Fatalf("after logout error code = %q", code)
	}
}
