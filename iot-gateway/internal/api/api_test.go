package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/config"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/registry"
	"firerouter-iot/internal/store"
)

// ---------- fakes ----------

type fakeAdapter struct {
	name string
	mu   sync.Mutex
	cmds []adapter.Command
	err  error
}

func (f *fakeAdapter) Name() string                    { return f.name }
func (f *fakeAdapter) Start(ctx context.Context) error { return nil }
func (f *fakeAdapter) Stop(ctx context.Context) error  { return nil }
func (f *fakeAdapter) Discover(ctx context.Context) ([]adapter.DeviceCandidate, error) {
	return nil, nil
}
func (f *fakeAdapter) Command(ctx context.Context, dev *model.Device, cmd adapter.Command) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
	return f.err
}

type fakeRules struct {
	mu    sync.Mutex
	rules map[string]*model.Rule
	logs  []*model.RuleLog
	seq   int
}

func newFakeRules() *fakeRules { return &fakeRules{rules: map[string]*model.Rule{}} }

func (f *fakeRules) List() []*model.Rule {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*model.Rule, 0, len(f.rules))
	for _, r := range f.rules {
		cp := *r
		out = append(out, &cp)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}
func (f *fakeRules) Get(id string) (*model.Rule, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[id]
	if !ok {
		return nil, false
	}
	cp := *r
	return &cp, true
}
func (f *fakeRules) Create(r *model.Rule) (*model.Rule, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, errors.New("name 必填")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	cp := *r
	cp.ID = "rule-0000000" + string(rune('0'+f.seq))
	cp.CreatedAt = time.Now().UnixMilli()
	cp.UpdatedAt = cp.CreatedAt
	f.rules[cp.ID] = &cp
	out := cp
	return &out, nil
}
func (f *fakeRules) Update(id string, r *model.Rule) (*model.Rule, error) {
	if strings.TrimSpace(r.Name) == "" {
		return nil, errors.New("name 必填")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	old, ok := f.rules[id]
	if !ok {
		return nil, errors.New("规则不存在")
	}
	cp := *r
	cp.ID = id
	cp.CreatedAt = old.CreatedAt
	cp.UpdatedAt = time.Now().UnixMilli()
	cp.LastTriggeredAt = old.LastTriggeredAt
	f.rules[id] = &cp
	out := cp
	return &out, nil
}
func (f *fakeRules) Delete(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.rules[id]; !ok {
		return errors.New("规则不存在")
	}
	delete(f.rules, id)
	return nil
}
func (f *fakeRules) RunNow(ctx context.Context, id string) (*model.RuleLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rules[id]
	if !ok {
		return nil, errors.New("规则不存在")
	}
	l := &model.RuleLog{ID: int64(len(f.logs) + 1), RuleID: id, RuleName: r.Name, TS: time.Now().UnixMilli(), Status: "success", Trigger: "manual", Steps: []model.ActionStep{{Type: "notify", OK: true, TS: 1}}}
	f.logs = append(f.logs, l)
	cp := *l
	return &cp, nil
}
func (f *fakeRules) Logs(ruleID string, limit int) ([]*model.RuleLog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []*model.RuleLog{}
	for i := len(f.logs) - 1; i >= 0; i-- {
		l := f.logs[i]
		if ruleID == "" || l.RuleID == ruleID {
			cp := *l
			out = append(out, &cp)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

type mqttApplied struct {
	Username      string
	Role          string
	Enabled       bool
	Topics        []string
	DeviceAddress string
}

type fakeMQTT struct {
	status    any
	reconf    bool
	err       error
	applied   []mqttApplied
	dropCount int
}

func (f *fakeMQTT) StatusJSON() any { return f.status }
func (f *fakeMQTT) Summary() map[string]any {
	return map[string]any{"enabled": true, "running": true, "bind": "0.0.0.0", "port": 1883, "clients": 1, "subscriptions": 2, "msgs_received": 3, "msgs_sent": 4, "error": ""}
}
func (f *fakeMQTT) Reconfigure(ctx context.Context, enabled bool, bind string, port int) error {
	f.reconf = true
	return f.err
}
func (f *fakeMQTT) ApplyUserChange(u model.MQTTUser, deviceAddress string) int {
	f.applied = append(f.applied, mqttApplied{
		Username: u.Username, Role: u.Role, Enabled: u.Enabled,
		Topics: append([]string(nil), u.Topics...), DeviceAddress: deviceAddress,
	})
	return f.dropCount
}

type fakeBLE struct {
	mu        sync.Mutex
	avail     bool
	reason    string
	errText   string
	recoverOK bool
	scans     int
	readErr   error
}

func (f *fakeBLE) StatusJSON() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]any{"enabled": true, "available": f.avail, "state": map[bool]string{true: "available", false: "unavailable"}[f.avail],
		"controller": map[string]any{"hci": "hci0", "powered": f.avail}, "error": f.errText, "reason_code": f.reason, "discovered_count": 2}
}
func (f *fakeBLE) Summary() map[string]any {
	return map[string]any{"available": f.avail, "state": "unavailable", "controller": "hci0", "error": f.errText}
}
func (f *fakeBLE) Available() (bool, string, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.avail, f.reason, f.errText
}
func (f *fakeBLE) Recover(ctx context.Context) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]any{"success": f.recoverOK, "steps": []any{map[string]any{"name": "hciconfig_up", "ok": f.recoverOK, "detail": "hci0 DOWN"}}, "controller": map[string]any{"hci": "hci0"}}, nil
}
func (f *fakeBLE) StartScan(ctx context.Context, duration time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.avail {
		return &ServiceError{Status: http.StatusConflict, Code: "ble_unavailable", Message: "hci0 DOWN: BCM: Reset failed (-110)"}
	}
	f.scans++
	return nil
}
func (f *fakeBLE) StopScan() error { return nil }
func (f *fakeBLE) ScanJSON() any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return map[string]any{"scanning": false, "started_at": 0, "duration_sec": 8, "remaining_sec": 0, "results": []any{
		map[string]any{"address": "AA:BB:CC:00:00:01", "address_type": "public", "name": "Fake TH", "rssi": -55, "services": []any{}, "connectable": true, "first_seen": 1, "last_seen": 2, "seen_count": 3},
	}}
}
func (f *fakeBLE) ReadGATT(ctx context.Context, address string) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	if !f.avail {
		return nil, &ServiceError{Status: http.StatusConflict, Code: "ble_unavailable", Message: "BLE 不可用"}
	}
	return map[string]any{"address": address, "name": "Fake TH", "rssi": -55, "connected": true, "readings": map[string]any{"battery": 88.0, "temperature": 23.4}, "services": []any{}, "meta": map[string]any{}}, nil
}

type fakeSettings struct {
	mu      sync.Mutex
	cur     model.Settings
	applied int
	err     error
}

func (f *fakeSettings) Current() model.Settings {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cur
}
func (f *fakeSettings) Apply(patch map[string]any) (model.Settings, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.cur, false, f.err
	}
	if _, ok := patch["bogus_unknown_field"]; ok {
		return f.cur, false, errors.New("无效字段")
	}
	raw, _ := json.Marshal(f.cur)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	for k, v := range patch {
		if sub, ok := v.(map[string]any); ok {
			if existing, ok := m[k].(map[string]any); ok {
				for sk, sv := range sub {
					existing[sk] = sv
				}
				continue
			}
		}
		m[k] = v
	}
	merged, _ := json.Marshal(m)
	_ = json.Unmarshal(merged, &f.cur)
	f.applied++
	return f.cur, false, nil
}

// ---------- env ----------

type apiEnv struct {
	t       *testing.T
	srv     *Server
	handler http.Handler // internal subtree view (as if mounted at "/"): handler-level tests
	pub     http.Handler // public Handler(): serves ONLY under /iot/, everything else 404
	st      *store.Store
	b       *bus.Bus
	reg     *registry.Registry
	rules   *fakeRules
	mqtt    *fakeMQTT
	ble     *fakeBLE
	cfg     *fakeSettings
	cfgFile *config.Config
	mad     *fakeAdapter
	bad     *fakeAdapter
	adminPW string
	dir     string
	logger  *slog.Logger
	webFS   fstest.MapFS
}

// rebuildWithSSOKey rebuilds the server (and its two handler views) with the
// given panel-SSO key file path, keeping the same store/bus/registry.
func (e *apiEnv) rebuildWithSSOKey(keyPath string) {
	e.t.Helper()
	e.cfgFile.SSOKeyFile = keyPath
	deps := Deps{
		Config: e.cfgFile, Store: e.st, Bus: e.b, Registry: e.reg, Rules: e.rules, Notifier: nil, MQTT: e.mqtt, BLE: e.ble, Settings: e.cfg,
		StartTime: time.Now(), Version: "0.1.0-test", Commit: "test", BuildTime: "now", Logger: e.logger, SSOKeyFile: keyPath,
	}
	e.srv = New(deps, e.webFS)
	e.handler = e.srv.subHandler()
	e.pub = e.srv.Handler()
}

func newAPIEnv(t *testing.T, envPassword string) *apiEnv {
	t.Helper()
	dir := t.TempDir()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(filepath.Join(dir, "iot.db"), logger)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pw, _, err := st.EnsureAdmin(dir, envPassword)
	if err != nil {
		t.Fatal(err)
	}
	e := &apiEnv{t: t, st: st, b: bus.New(), adminPW: envPassword, dir: dir, logger: logger}
	if envPassword == "" {
		// Read the generated password from the file written by EnsureAdmin.
		e.adminPW = readInitialPassword(t, dir)
	} else {
		_ = pw
	}
	cfg := model.DefaultSettings()
	e.cfg = &fakeSettings{cur: cfg}
	e.reg = registry.New(st, e.b, e.cfg.Current, logger)
	e.mad = &fakeAdapter{name: "mqtt"}
	e.bad = &fakeAdapter{name: "ble"}
	e.reg.RegisterAdapter(e.mad)
	e.reg.RegisterAdapter(e.bad)
	e.rules = newFakeRules()
	e.mqtt = &fakeMQTT{status: map[string]any{"enabled": true, "running": true, "bind": "0.0.0.0", "port": 1883, "clients": []any{}, "stats": map[string]any{"clients": 0}}}
	e.ble = &fakeBLE{avail: false, reason: "hci_down", errText: "hci0 DOWN: BCM: Reset failed (-110)", recoverOK: false}
	e.cfgFile = &config.Config{HTTPBind: "127.0.0.1", HTTPPort: 8090, DataDir: dir, DBPath: filepath.Join(dir, "iot.db"), BLE: config.Default().BLE}
	webFS := fstest.MapFS{
		"index.html":  {Data: []byte("<!doctype html><html><body><div id=app>console</div></body></html>")},
		"styles.css":  {Data: []byte("body{color:#fff}")},
		"js/app.js":   {Data: []byte("console.log('ok')")},
		"favicon.svg": {Data: []byte("<svg/>")},
	}
	e.webFS = webFS
	// Panel SSO disabled by default in tests: the key file does not exist, so
	// only IoT token/cookie auth applies (SSO tests opt in via rebuildWithSSOKey).
	deps := Deps{
		Config: e.cfgFile, Store: st, Bus: e.b, Registry: e.reg, Rules: e.rules, Notifier: nil, MQTT: e.mqtt, BLE: e.ble, Settings: e.cfg,
		StartTime: time.Now(), Version: "0.1.0-test", Commit: "test", BuildTime: "now", Logger: logger,
		SSOKeyFile: filepath.Join(dir, "sso-disabled.key"),
	}
	e.srv = New(deps, webFS)
	// Handler-level tests exercise the route table directly (subtree view);
	// the public Handler() — what main.go actually serves — only mounts it
	// under /iot/ and answers 404 for every other path.
	e.handler = e.srv.subHandler()
	e.pub = e.srv.Handler()
	return e
}

func readInitialPassword(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "initial-admin-password.txt"))
	if err != nil {
		t.Fatalf("read initial password: %v", err)
	}
	// format: "admin / <pw>\n"
	parts := strings.Split(strings.TrimSpace(string(raw)), " / ")
	if len(parts) != 2 {
		t.Fatalf("unexpected password file format: %q", string(raw))
	}
	return parts[1]
}

// ---------- request helpers ----------

type resp struct {
	code int
	body []byte
	hdr  http.Header
	cook []*http.Cookie
}

func (r resp) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("invalid json response (%d): %s", r.code, string(r.body))
	}
	return m
}

func (e *apiEnv) do(method, path string, body any, token string, headers map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "192.0.2.10:5555"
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
	e.handler.ServeHTTP(rec, req)
	return resp{code: rec.Code, body: rec.Body.Bytes(), hdr: rec.Header(), cook: rec.Result().Cookies()}
}

// doPub sends the request through the public Handler() (mount-only: /iot/...).
func (e *apiEnv) doPub(method, path string, body any, token string, headers map[string]string) resp {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rd)
	req.RemoteAddr = "192.0.2.10:5555"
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
	e.pub.ServeHTTP(rec, req)
	return resp{code: rec.Code, body: rec.Body.Bytes(), hdr: rec.Header(), cook: rec.Result().Cookies()}
}

func (e *apiEnv) login(pw string) (token string, r resp) {
	r = e.do("POST", "/api/auth/login", map[string]any{"username": "admin", "password": pw}, "", nil)
	if r.code == 200 {
		token = r.json(e.t)["token"].(string)
	}
	return
}

func errCode(t *testing.T, r resp) string {
	t.Helper()
	m := r.json(t)
	em, _ := m["error"].(map[string]any)
	if em == nil {
		return ""
	}
	c, _ := em["code"].(string)
	return c
}

// ---------- tests ----------

func TestAuthMustChangePasswordAndCSRF(t *testing.T) {
	e := newAPIEnv(t, "") // generated password, must_change=true

	if r := e.do("GET", "/api/devices", nil, "", nil); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("unauth list: %d %s", r.code, r.body)
	}
	if r := e.do("GET", "/api/healthz", nil, "", nil); r.code != 200 {
		t.Fatalf("healthz: %d", r.code)
	}
	// wrong password
	if r := e.do("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "wrong"}, "", nil); r.code != 401 || errCode(t, r) != "invalid_credentials" {
		t.Fatalf("wrong pw: %d %s", r.code, r.body)
	}
	token, lr := e.login(e.adminPW)
	if token == "" {
		t.Fatalf("login failed: %d %s", lr.code, lr.body)
	}
	lm := lr.json(t)
	if lm["user"].(map[string]any)["must_change_password"] != true {
		t.Fatalf("expected must_change_password=true: %v", lm)
	}
	if len(lr.cook) == 0 || lr.cook[0].Name != "firerouteriot_session" || !lr.cook[0].HttpOnly {
		t.Fatalf("cookie not set properly: %+v", lr.cook)
	}
	// me allowed, devices blocked until password change
	if r := e.do("GET", "/api/auth/me", nil, token, nil); r.code != 200 {
		t.Fatalf("me: %d", r.code)
	}
	if r := e.do("GET", "/api/devices", nil, token, nil); r.code != 403 || errCode(t, r) != "password_change_required" {
		t.Fatalf("expected password_change_required: %d %s", r.code, r.body)
	}
	// weak password rejected
	if r := e.do("POST", "/api/auth/password", map[string]any{"old_password": e.adminPW, "new_password": "short"}, token, nil); r.code != 400 || errCode(t, r) != "weak_password" {
		t.Fatalf("weak pw: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/password", map[string]any{"old_password": "bad-old", "new_password": "NewPass12345"}, token, nil); r.code != 403 || errCode(t, r) != "invalid_password" {
		t.Fatalf("bad old pw: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/auth/password", map[string]any{"old_password": e.adminPW, "new_password": "NewPass12345"}, token, nil); r.code != 200 {
		t.Fatalf("change pw: %d %s", r.code, r.body)
	}
	if r := e.do("GET", "/api/devices", nil, token, nil); r.code != 200 {
		t.Fatalf("devices after change: %d %s", r.code, r.body)
	}
	// old password no longer works
	if _, r := e.login(e.adminPW); r.code != 401 {
		t.Fatalf("old password still accepted: %d", r.code)
	}
	// new password works, must_change false
	tok2, r2 := e.login("NewPass12345")
	if tok2 == "" || r2.json(t)["user"].(map[string]any)["must_change_password"] != false {
		t.Fatalf("new login: %d %s", r2.code, r2.body)
	}

	// CSRF: cookie-only mutation without X-CSRF is rejected, with header accepted.
	cookieHdr := map[string]string{"Cookie": "firerouteriot_session=" + tok2}
	if r := e.do("POST", "/api/devices", map[string]any{"name": "x", "protocol": "mqtt", "address": "x1"}, "", cookieHdr); r.code != 403 || errCode(t, r) != "csrf_failed" {
		t.Fatalf("csrf missing header: %d %s", r.code, r.body)
	}
	hdr := map[string]string{"Cookie": "firerouteriot_session=" + tok2, "X-CSRF": "1"}
	if r := e.do("POST", "/api/devices", map[string]any{"name": "x", "protocol": "mqtt", "address": "x1"}, "", hdr); r.code != 201 {
		t.Fatalf("csrf with header: %d %s", r.code, r.body)
	}
	// Bearer needs no CSRF header
	if r := e.do("POST", "/api/devices", map[string]any{"name": "y", "protocol": "mqtt", "address": "y1"}, tok2, nil); r.code != 201 {
		t.Fatalf("bearer create: %d %s", r.code, r.body)
	}
	// logout revokes token
	if r := e.do("POST", "/api/auth/logout", nil, tok2, nil); r.code != 200 {
		t.Fatalf("logout: %d", r.code)
	}
	if r := e.do("GET", "/api/auth/me", nil, tok2, nil); r.code != 401 {
		t.Fatalf("token still valid after logout: %d", r.code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	for i := 0; i < 5; i++ {
		if r := e.do("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "bad"}, "", nil); r.code != 401 {
			t.Fatalf("attempt %d: %d", i, r.code)
		}
	}
	r := e.do("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "AdminPass123"}, "", nil)
	if r.code != 429 || errCode(t, r) != "too_many_attempts" {
		t.Fatalf("expected 429 after 5 failures, got %d %s", r.code, r.body)
	}
}

func TestDeviceAPILifecycle(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")

	// create
	r := e.do("POST", "/api/devices", map[string]any{"name": "客厅温湿度", "room": "客厅", "protocol": "mqtt", "address": "esp32-1", "style": "cca80",
		"capabilities": []map[string]any{{"key": "temperature", "kind": "sensor", "unit": "°C"}}}, tok, nil)
	if r.code != 201 {
		t.Fatalf("create: %d %s", r.code, r.body)
	}
	dev := r.json(t)
	if dev["id"] != "mqtt-esp32-1" || dev["source"] != "manual" || dev["enabled"] != true || dev["style"] != "cca80" {
		t.Fatalf("created device: %v", dev)
	}
	// duplicate
	if r := e.do("POST", "/api/devices", map[string]any{"name": "dup", "protocol": "mqtt", "address": "esp32-1"}, tok, nil); r.code != 409 || errCode(t, r) != "device_exists" {
		t.Fatalf("duplicate: %d %s", r.code, r.body)
	} else if d := r.json(t)["error"].(map[string]any)["details"].(map[string]any); d["device_id"] != "mqtt-esp32-1" {
		t.Fatalf("duplicate details: %v", d)
	}
	// validation
	if r := e.do("POST", "/api/devices", map[string]any{"name": "", "protocol": "mqtt", "address": "a"}, tok, nil); r.code != 400 {
		t.Fatalf("empty name: %d", r.code)
	}
	if r := e.do("POST", "/api/devices", map[string]any{"name": "bad", "protocol": "mqtt", "address": "bad addr!"}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_device" {
		t.Fatalf("bad addr: %d %s", r.code, r.body)
	}
	// create BLE
	r = e.do("POST", "/api/devices", map[string]any{"name": "BLE 温湿度", "protocol": "ble", "address": "aa:bb:cc:dd:ee:01"}, tok, nil)
	if r.code != 201 {
		t.Fatalf("ble create: %d %s", r.code, r.body)
	}
	bleDev := r.json(t)
	if bleDev["id"] != "ble-aabbccddee01" {
		t.Fatalf("ble id: %v", bleDev["id"])
	}

	// ingest telemetry through registry -> appears in API
	e.reg.Ingest(context.Background(), adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindTelemetry, Key: "temperature", Value: 26.5, Unit: "°C"})
	e.reg.Ingest(context.Background(), adapter.Inbound{Protocol: "mqtt", Address: "esp32-1", Kind: adapter.KindTelemetry, Key: "humidity", Value: 51.0, Unit: "%"})
	e.reg.FlushTelemetry()

	// list + filter
	r = e.do("GET", "/api/devices?protocol=mqtt&room=%E5%AE%A2%E5%8E%85&online=1", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("list: %d", r.code)
	}
	lm := r.json(t)
	if lm["total"].(float64) != 1 || lm["online"].(float64) != 1 {
		t.Fatalf("list filter: %v", lm)
	}
	// get
	r = e.do("GET", "/api/devices/mqtt-esp32-1", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("get: %d", r.code)
	}
	gd := r.json(t)
	if gd["online"] != true {
		t.Fatalf("device not online: %v", gd)
	}
	if st, _ := gd["state"].(map[string]any)["temperature"].(map[string]any); st == nil || st["value"].(float64) != 26.5 {
		t.Fatalf("state missing: %v", gd["state"])
	}
	// telemetry history
	r = e.do("GET", "/api/devices/mqtt-esp32-1/telemetry?key=temperature", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("telemetry: %d %s", r.code, r.body)
	}
	tm := r.json(t)
	if tm["count"].(float64) != 1 || tm["items"].([]any)[0].(map[string]any)["value"].(float64) != 26.5 {
		t.Fatalf("telemetry data: %v", tm)
	}
	// patch
	r = e.do("PATCH", "/api/devices/mqtt-esp32-1", map[string]any{"name": "客厅传感器", "room": "客厅", "config": map[string]any{"online_timeout_sec": 60}}, tok, nil)
	if r.code != 200 {
		t.Fatalf("patch: %d %s", r.code, r.body)
	}
	pd := r.json(t)
	if pd["name"] != "客厅传感器" || pd["config"].(map[string]any)["online_timeout_sec"].(float64) != 60 || pd["online"] != true {
		t.Fatalf("patch result: %v", pd)
	}
	// command
	r = e.do("POST", "/api/devices/mqtt-esp32-1/command", map[string]any{"command": "set", "params": map[string]any{"power": "ON"}}, tok, nil)
	if r.code != 200 {
		t.Fatalf("command: %d %s", r.code, r.body)
	}
	cm := r.json(t)
	res := cm["result"].(map[string]any)
	if cm["ok"] != true || res["ok"] != true || res["message"] != "published" {
		t.Fatalf("command result: %v", cm)
	}
	e.mad.mu.Lock()
	if len(e.mad.cmds) != 1 || e.mad.cmds[0].Params["power"] != "ON" {
		t.Fatalf("adapter cmd: %+v", e.mad.cmds)
	}
	e.mad.mu.Unlock()
	// events include command
	r = e.do("GET", "/api/devices/mqtt-esp32-1/events", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), `"type":"command"`) {
		t.Fatalf("events: %d %s", r.code, r.body)
	}
	// unknown device
	if r := e.do("POST", "/api/devices/nope/command", map[string]any{"command": "set"}, tok, nil); r.code != 404 || errCode(t, r) != "device_not_found" {
		t.Fatalf("unknown command: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/devices/mqtt-esp32-1/command", map[string]any{"command": ""}, tok, nil); r.code != 400 {
		t.Fatalf("empty command: %d", r.code)
	}
	// adapter error -> 502
	e.mad.err = errors.New("broker down")
	if r := e.do("POST", "/api/devices/mqtt-esp32-1/command", map[string]any{"command": "set"}, tok, nil); r.code != 502 || errCode(t, r) != "adapter_error" {
		t.Fatalf("adapter error mapping: %d %s", r.code, r.body)
	}
	e.mad.err = nil

	// BLE read: unavailable first -> 409
	if r := e.do("POST", "/api/devices/ble-aabbccddee01/command", map[string]any{"command": "read"}, tok, nil); r.code != 409 || errCode(t, r) != "ble_unavailable" {
		t.Fatalf("ble read unavailable: %d %s", r.code, r.body)
	}
	e.ble.avail = true
	r = e.do("POST", "/api/devices/ble-aabbccddee01/command", map[string]any{"command": "read"}, tok, nil)
	if r.code != 200 {
		t.Fatalf("ble read: %d %s", r.code, r.body)
	}
	rd := r.json(t)["result"].(map[string]any)["data"].(map[string]any)["readings"].(map[string]any)
	if rd["battery"].(float64) != 88 || rd["temperature"].(float64) != 23.4 {
		t.Fatalf("ble read readings: %v", rd)
	}

	// rooms
	r = e.do("GET", "/api/rooms", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), "客厅") {
		t.Fatalf("rooms: %d %s", r.code, r.body)
	}
	// delete
	if r := e.do("DELETE", "/api/devices/mqtt-esp32-1", nil, tok, nil); r.code != 200 {
		t.Fatalf("delete: %d", r.code)
	}
	if r := e.do("GET", "/api/devices/mqtt-esp32-1", nil, tok, nil); r.code != 404 {
		t.Fatalf("get after delete: %d", r.code)
	}
}

func TestMQTTUserAPI(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")
	// need a device for role=device
	if r := e.do("POST", "/api/devices", map[string]any{"name": "esp", "protocol": "mqtt", "address": "esp32-1"}, tok, nil); r.code != 201 {
		t.Fatalf("create device: %d", r.code)
	}
	// invalid
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "x", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1"}, tok, nil); r.code != 400 {
		t.Fatalf("short username: %d", r.code)
	}
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-1", "password": "123", "role": "device", "device_id": "mqtt-esp32-1"}, tok, nil); r.code != 400 {
		t.Fatalf("short password: %d", r.code)
	}
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-1", "password": "secret1", "role": "superuser"}, tok, nil); r.code != 400 {
		t.Fatalf("bad role: %d", r.code)
	}
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-1", "password": "secret1", "role": "device"}, tok, nil); r.code != 400 {
		t.Fatalf("missing device_id: %d", r.code)
	}
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-1", "password": "secret1", "role": "device", "device_id": "nope"}, tok, nil); r.code != 400 {
		t.Fatalf("unknown device_id: %d", r.code)
	}
	// create ok
	r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-esp32-1", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1"}, tok, nil)
	if r.code != 201 {
		t.Fatalf("create user: %d %s", r.code, r.body)
	}
	if strings.Contains(string(r.body), "secret1") || strings.Contains(string(r.body), "pbkdf2") {
		t.Fatalf("password leaked: %s", r.body)
	}
	// duplicate
	if r := e.do("POST", "/api/mqtt/users", map[string]any{"username": "dev-esp32-1", "password": "secret1", "role": "device", "device_id": "mqtt-esp32-1"}, tok, nil); r.code != 409 || errCode(t, r) != "user_exists" {
		t.Fatalf("dup user: %d %s", r.code, r.body)
	}
	// verify credentials against store (broker auth path)
	if _, ok := e.st.VerifyMQTTUser("dev-esp32-1", "secret1"); !ok {
		t.Fatal("created user cannot authenticate")
	}
	// list
	r = e.do("GET", "/api/mqtt/users", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), "dev-esp32-1") || strings.Contains(string(r.body), "pbkdf2") {
		t.Fatalf("list users: %d %s", r.code, r.body)
	}
	// update (role readonly + disable)
	r = e.do("PUT", "/api/mqtt/users/dev-esp32-1", map[string]any{"role": "readonly", "enabled": false}, tok, nil)
	if r.code != 200 {
		t.Fatalf("update user: %d %s", r.code, r.body)
	}
	um := r.json(t)
	if um["role"] != "readonly" || um["enabled"] != false || um["device_id"] != nil {
		t.Fatalf("updated user: %v", um)
	}
	if _, ok := e.st.VerifyMQTTUser("dev-esp32-1", "secret1"); ok {
		t.Fatal("disabled user still authenticates")
	}
	// update password back to device
	r = e.do("PUT", "/api/mqtt/users/dev-esp32-1", map[string]any{"role": "device", "device_id": "mqtt-esp32-1", "enabled": true, "password": "newsecret"}, tok, nil)
	if r.code != 200 {
		t.Fatalf("update user2: %d %s", r.code, r.body)
	}
	if _, ok := e.st.VerifyMQTTUser("dev-esp32-1", "newsecret"); !ok {
		t.Fatal("new password does not authenticate")
	}
	// delete
	if r := e.do("DELETE", "/api/mqtt/users/dev-esp32-1", nil, tok, nil); r.code != 200 {
		t.Fatalf("delete user: %d", r.code)
	}
	if r := e.do("DELETE", "/api/mqtt/users/dev-esp32-1", nil, tok, nil); r.code != 404 {
		t.Fatalf("delete missing user: %d", r.code)
	}
	// mqtt status passthrough
	r = e.do("GET", "/api/mqtt/status", nil, tok, nil)
	if r.code != 200 || r.json(t)["port"].(float64) != 1883 {
		t.Fatalf("mqtt status: %d %s", r.code, r.body)
	}
}

func TestRulesAPI(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")
	// invalid rule
	if r := e.do("POST", "/api/rules", map[string]any{"name": "", "trigger": map[string]any{"type": "schedule", "every_sec": 10}}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_rule" {
		t.Fatalf("invalid rule: %d %s", r.code, r.body)
	}
	// create
	ruleBody := map[string]any{
		"name": "高温联动", "description": "温度 > 30 打开风扇并通知", "enabled": true,
		"trigger":      map[string]any{"type": "threshold", "device_id": "mqtt-esp32-1", "key": "temperature", "op": ">", "value": 30, "for_sec": 0},
		"actions":      []map[string]any{{"type": "device_command", "device_id": "mqtt-esp32-1", "command": "set", "params": map[string]any{"power": "ON"}}, {"type": "notify", "message": "温度 {{value}}"}},
		"cooldown_sec": 30,
	}
	r := e.do("POST", "/api/rules", ruleBody, tok, nil)
	if r.code != 201 {
		t.Fatalf("create rule: %d %s", r.code, r.body)
	}
	rule := r.json(t)
	id := rule["id"].(string)
	if !strings.HasPrefix(id, "rule-") {
		t.Fatalf("rule id: %v", id)
	}
	// get
	if r := e.do("GET", "/api/rules/"+id, nil, tok, nil); r.code != 200 {
		t.Fatalf("get rule: %d", r.code)
	}
	if r := e.do("GET", "/api/rules/missing", nil, tok, nil); r.code != 404 || errCode(t, r) != "rule_not_found" {
		t.Fatalf("missing rule: %d %s", r.code, r.body)
	}
	// list
	r = e.do("GET", "/api/rules", nil, tok, nil)
	if r.code != 200 || len(r.json(t)["items"].([]any)) != 1 {
		t.Fatalf("list rules: %d %s", r.code, r.body)
	}
	// update
	ruleBody["name"] = "高温联动 v2"
	ruleBody["enabled"] = false
	r = e.do("PUT", "/api/rules/"+id, ruleBody, tok, nil)
	if r.code != 200 || r.json(t)["name"] != "高温联动 v2" || r.json(t)["enabled"] != false {
		t.Fatalf("update rule: %d %s", r.code, r.body)
	}
	if r := e.do("PUT", "/api/rules/missing", ruleBody, tok, nil); r.code != 404 {
		t.Fatalf("update missing: %d", r.code)
	}
	// run now
	r = e.do("POST", "/api/rules/"+id+"/run", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("run: %d %s", r.code, r.body)
	}
	if lg := r.json(t)["log"].(map[string]any); lg["status"] != "success" || lg["rule_id"] != id {
		t.Fatalf("run log: %v", lg)
	}
	// logs
	r = e.do("GET", "/api/rules/"+id+"/logs?limit=10", nil, tok, nil)
	if r.code != 200 || len(r.json(t)["items"].([]any)) != 1 {
		t.Fatalf("rule logs: %d %s", r.code, r.body)
	}
	e.rules.mu.Lock()
	e.rules.logs = append(e.rules.logs, &model.RuleLog{RuleID: id, RuleName: "x", TS: 2, Status: "failed"})
	e.rules.mu.Unlock()
	r = e.do("GET", "/api/rule-logs?status=failed", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("rule-logs: %d", r.code)
	}
	items := r.json(t)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["status"] != "failed" {
		t.Fatalf("status filter: %v", items)
	}
	// delete
	if r := e.do("DELETE", "/api/rules/"+id, nil, tok, nil); r.code != 200 {
		t.Fatalf("delete rule: %d", r.code)
	}
	if r := e.do("DELETE", "/api/rules/"+id, nil, tok, nil); r.code != 404 {
		t.Fatalf("delete missing: %d", r.code)
	}
}

func TestBLEAndSystemAPI(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	tok, _ := e.login("AdminPass123")

	// BLE status when hci down
	r := e.do("GET", "/api/ble/status", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("ble status: %d", r.code)
	}
	bs := r.json(t)
	if bs["available"] != false || bs["reason_code"] != "hci_down" || !strings.Contains(bs["error"].(string), "Reset failed") {
		t.Fatalf("ble status body: %v", bs)
	}
	// scan when unavailable -> 409 with real reason
	r = e.do("POST", "/api/ble/scan", map[string]any{"duration_sec": 5}, tok, nil)
	if r.code != 409 || errCode(t, r) != "ble_unavailable" || !strings.Contains(string(r.body), "Reset failed") {
		t.Fatalf("ble scan unavailable: %d %s", r.code, r.body)
	}
	// invalid duration
	if r := e.do("POST", "/api/ble/scan", map[string]any{"duration_sec": 999}, tok, nil); r.code != 400 {
		t.Fatalf("invalid duration: %d", r.code)
	}
	// recover (fails but returns structured result)
	r = e.do("POST", "/api/ble/recover", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("ble recover: %d %s", r.code, r.body)
	}
	rm := r.json(t)
	if rm["ok"] != false || rm["result"].(map[string]any)["success"] != false {
		t.Fatalf("recover result: %v", rm)
	}
	// recover success + scan ok
	e.ble.mu.Lock()
	e.ble.avail = true
	e.ble.recoverOK = true
	e.ble.mu.Unlock()
	r = e.do("POST", "/api/ble/scan", map[string]any{"duration_sec": 5}, tok, nil)
	if r.code != 200 || r.json(t)["scanning"] != true {
		t.Fatalf("ble scan: %d %s", r.code, r.body)
	}
	r = e.do("GET", "/api/ble/scan", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), "AA:BB:CC:00:00:01") {
		t.Fatalf("ble scan results: %d %s", r.code, r.body)
	}
	r = e.do("GET", "/api/ble/devices", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), "Fake TH") {
		t.Fatalf("ble devices: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/ble/scan/stop", nil, tok, nil); r.code != 200 {
		t.Fatalf("ble stop scan: %d", r.code)
	}
	// read GATT
	r = e.do("POST", "/api/ble/devices/AA:BB:CC:00:00:01/read", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), `"battery":88`) {
		t.Fatalf("ble read: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/ble/devices/not-a-mac/read", nil, tok, nil); r.code != 400 {
		t.Fatalf("ble read bad mac: %d", r.code)
	}
	// import
	r = e.do("POST", "/api/ble/import", map[string]any{"address": "AA:BB:CC:00:00:01", "name": "Fake 温湿度", "room": "卧室", "address_type": "public"}, tok, nil)
	if r.code != 201 {
		t.Fatalf("ble import: %d %s", r.code, r.body)
	}
	imp := r.json(t)
	if imp["id"] != "ble-aabbcc000001" || imp["protocol"] != "ble" || imp["room"] != "卧室" {
		t.Fatalf("imported device: %v", imp)
	}
	if r := e.do("POST", "/api/ble/import", map[string]any{"address": "AA:BB:CC:00:00:01"}, tok, nil); r.code != 409 || errCode(t, r) != "device_exists" {
		t.Fatalf("ble import dup: %d %s", r.code, r.body)
	}
	if r := e.do("POST", "/api/ble/import", map[string]any{"address": "zz"}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_address" {
		t.Fatalf("ble import bad: %d %s", r.code, r.body)
	}

	// settings
	r = e.do("GET", "/api/settings", nil, tok, nil)
	if r.code != 200 || r.json(t)["mqtt"].(map[string]any)["port"].(float64) != 1883 {
		t.Fatalf("get settings: %d %s", r.code, r.body)
	}
	r = e.do("PUT", "/api/settings", map[string]any{"site_name": "我家网关", "mqtt": map[string]any{"port": 1884}}, tok, nil)
	if r.code != 200 {
		t.Fatalf("put settings: %d %s", r.code, r.body)
	}
	pm := r.json(t)
	if pm["ok"] != true || pm["settings"].(map[string]any)["site_name"] != "我家网关" || pm["settings"].(map[string]any)["mqtt"].(map[string]any)["port"].(float64) != 1884 {
		t.Fatalf("put settings body: %v", pm)
	}
	if r := e.do("PUT", "/api/settings", map[string]any{"bogus_unknown_field": 1}, tok, nil); r.code != 400 || errCode(t, r) != "invalid_settings" {
		t.Fatalf("invalid settings: %d %s", r.code, r.body)
	}

	// notify test without notifier
	r = e.do("POST", "/api/notify/test", map[string]any{"message": "hi"}, tok, nil)
	if r.code != 200 || r.json(t)["ok"] != false {
		t.Fatalf("notify test: %d %s", r.code, r.body)
	}

	// system status
	r = e.do("GET", "/api/system/status", nil, tok, nil)
	if r.code != 200 {
		t.Fatalf("system status: %d %s", r.code, r.body)
	}
	sm := r.json(t)
	for _, k := range []string{"version", "uptime_sec", "rss_mb", "mem", "disk", "counts", "mqtt", "ble", "services", "bus"} {
		if _, ok := sm[k]; !ok {
			t.Fatalf("system status missing %q: %v", k, sm)
		}
	}
	if sm["counts"].(map[string]any)["ble_devices"].(float64) != 2 {
		t.Fatalf("ble_devices count: %v", sm["counts"])
	}
	if sm["mqtt"].(map[string]any)["port"].(float64) != 1883 {
		t.Fatalf("mqtt summary: %v", sm["mqtt"])
	}

	// audit captured
	r = e.do("GET", "/api/audit?limit=100", nil, tok, nil)
	if r.code != 200 || !strings.Contains(string(r.body), "settings_update") || !strings.Contains(string(r.body), "ble_import") {
		t.Fatalf("audit: %d %s", r.code, r.body)
	}

	// static console + security headers + SPA fallback
	e2 := newAPIEnv(t, "AdminPass123")
	r = e2.do("GET", "/", nil, "", nil)
	if r.code != 200 || !strings.Contains(string(r.body), "<div id=app>") {
		t.Fatalf("index: %d %s", r.code, r.body)
	}
	if csp := r.hdr.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("CSP header missing: %q", csp)
	}
	if r := e2.do("GET", "/js/app.js", nil, "", nil); r.code != 200 || r.hdr.Get("Content-Type") == "" {
		t.Fatalf("asset: %d", r.code)
	}
	if r := e2.do("GET", "/devices/abc", nil, "", nil); r.code != 200 || !strings.Contains(string(r.body), "<div id=app>") {
		t.Fatalf("spa fallback: %d %s", r.code, r.body)
	}
	if r := e2.do("GET", "/missing.js", nil, "", nil); r.code != 404 {
		t.Fatalf("missing asset should 404: %d", r.code)
	}
	if r := e2.do("GET", "/api/definitely-not-here", nil, "", nil); r.code != 404 || errCode(t, r) != "not_found" {
		t.Fatalf("unknown api: %d %s", r.code, r.body)
	}
}

func TestSSEStream(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	ts := httptest.NewServer(e.handler)
	defer ts.Close()

	// login over real HTTP to get token
	body := strings.NewReader(`{"username":"admin","password":"AdminPass123"}`)
	req, _ := http.NewRequest("POST", ts.URL+"/api/auth/login", body)
	req.Header.Set("Content-Type", "application/json")
	lr, err := http.DefaultClient.Do(req)
	if err != nil || lr.StatusCode != 200 {
		t.Fatalf("login: %v %v", err, lr)
	}
	var lm map[string]any
	_ = json.NewDecoder(lr.Body).Decode(&lm)
	lr.Body.Close()
	token := lm["token"].(string)

	// unauthenticated SSE -> 401
	if r, err := http.Get(ts.URL + "/api/events/stream"); err != nil || r.StatusCode != 401 {
		t.Fatalf("unauth sse: %v %v", err, r)
	} else {
		r.Body.Close()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sreq, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/api/events/stream?token="+token, nil)
	sr, err := http.DefaultClient.Do(sreq)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	defer sr.Body.Close()
	if ct := sr.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("sse content-type: %q", ct)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(sr.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	waitLine := func(substr string) (string, bool) {
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ln, ok := <-lines:
				if !ok {
					return "", false
				}
				if strings.Contains(ln, substr) {
					return ln, true
				}
			case <-deadline:
				return "", false
			}
		}
	}
	if _, ok := waitLine("event: hello"); !ok {
		t.Fatal("hello event not received")
	}
	// publish telemetry + availability events
	e.b.Publish(bus.Event{Type: bus.EvTelemetry, DeviceID: "mqtt-dev-1", Key: "temperature", Value: 27.5, Data: map[string]any{"unit": "°C"}})
	e.b.Publish(bus.Event{Type: bus.EvDeviceAvailability, DeviceID: "mqtt-dev-1", Value: true, Data: map[string]any{"online": true}})
	if _, ok := waitLine("event: telemetry"); !ok {
		t.Fatal("telemetry event not received")
	}
	if ln, ok := waitLine(`"value":27.5`); !ok {
		t.Fatal("telemetry payload missing value")
	} else if !strings.Contains(ln, `"unit":"°C"`) || !strings.Contains(ln, `"device_id":"mqtt-dev-1"`) || !strings.Contains(ln, `"key":"temperature"`) {
		t.Fatalf("telemetry payload incomplete: %s", ln)
	}
	if _, ok := waitLine("event: device_availability"); !ok {
		t.Fatal("availability event not received")
	}
	if ln, ok := waitLine(`"online":true`); !ok {
		t.Fatal("availability payload missing online")
	} else if !strings.Contains(ln, `"device_id":"mqtt-dev-1"`) {
		t.Fatalf("availability payload incomplete: %s", ln)
	}
	cancel()
}

func TestServiceErrorMapping(t *testing.T) {
	se := Errf(409, "ble_unavailable", "x").WithDetails(map[string]any{"reason_code": "hci_down"})
	if se.Error() != "x" || se.Details["reason_code"] != "hci_down" {
		t.Fatal("ServiceError basics")
	}
}

// ---------- /iot/ prefix mount (reverse proxy at port 80) ----------

func TestStripMountPrefix(t *testing.T) {
	cases := []struct {
		in      string
		matched bool
		exact   bool
		want    string
	}{
		{"/iot", true, true, ""},
		{"/iot/", true, false, "/"},
		{"/iot/api/healthz", true, false, "/api/healthz"},
		{"/iot/js/app.js", true, false, "/js/app.js"},
		{"/iotx", false, false, ""},
		{"/iot-gateway/api/healthz", false, false, ""},
		{"/", false, false, ""},
		{"/api/healthz", false, false, ""},
		{"/iot2/", false, false, ""},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.in, nil)
		rp, matched := stripMountPrefix(req, MountPrefix)
		if matched != c.matched {
			t.Fatalf("%q: matched=%v want %v", c.in, matched, c.matched)
		}
		if !matched {
			continue
		}
		if c.exact {
			if rp != nil {
				t.Fatalf("%q: expected exact-match nil request", c.in)
			}
			continue
		}
		if rp == nil || rp.URL.Path != c.want {
			t.Fatalf("%q: stripped path = %v want %q", c.in, rp, c.want)
		}
		if rp.URL.RawQuery != req.URL.RawQuery {
			t.Fatalf("%q: query lost", c.in)
		}
		// The original request must not be mutated (net/http may reuse it).
		if req.URL.Path != c.in {
			t.Fatalf("%q: original request path mutated to %q", c.in, req.URL.Path)
		}
	}

	// Escaped path parameter: raw form must be rewritten consistently so the
	// mux still decodes it (e.g. %3A in BLE MACs).
	req := httptest.NewRequest("GET", "/iot/api/ble/devices/20%3A23%3A07%3A38%3AEB%3A5B/read", nil)
	rp, matched := stripMountPrefix(req, MountPrefix)
	if !matched || rp == nil {
		t.Fatalf("escaped path not matched: %v %v", matched, rp)
	}
	if rp.URL.Path != "/api/ble/devices/20:23:07:38:EB:5B/read" {
		t.Fatalf("escaped path decoded wrong: %q", rp.URL.Path)
	}
	if got := rp.URL.EscapedPath(); got != "/api/ble/devices/20%3A23%3A07%3A38%3AEB%3A5B/read" {
		t.Fatalf("escaped path raw form wrong: %q", got)
	}
}

func TestIotPrefixMount(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")

	// Everything below goes through the PUBLIC Handler() (what main.go serves):
	// the console + API exist only under /iot/.
	// --- /iot (no trailing slash) redirects to /iot/, keeping the query ---
	if r := e.doPub("GET", "/iot", nil, "", nil); r.code != 301 || r.hdr.Get("Location") != "/iot/" {
		t.Fatalf("GET /iot: %d location=%q body=%s", r.code, r.hdr.Get("Location"), r.body)
	}
	if r := e.doPub("GET", "/iot?x=1", nil, "", nil); r.code != 301 || r.hdr.Get("Location") != "/iot/?x=1" {
		t.Fatalf("GET /iot?x=1: %d location=%q", r.code, r.hdr.Get("Location"))
	}

	// --- static console only under the prefix ---
	idx := e.doPub("GET", "/iot/", nil, "", nil)
	if idx.code != 200 || !strings.Contains(string(idx.body), "<div id=app>") {
		t.Fatalf("GET /iot/: %d %s", idx.code, idx.body)
	}
	for _, p := range []string{"/iot/", "/iot/some/deep/route"} {
		r := e.doPub("GET", p, nil, "", nil)
		if r.code != 200 || !bytes.Equal(r.body, idx.body) {
			t.Fatalf("GET %s: %d body=%q", p, r.code, r.body)
		}
		if csp := r.hdr.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Fatalf("GET %s: missing CSP: %q", p, csp)
		}
	}
	for p, wantCT := range map[string]string{
		"/iot/styles.css":  "text/css",
		"/iot/js/app.js":   "javascript",
		"/iot/favicon.svg": "image/svg+xml",
	} {
		r := e.doPub("GET", p, nil, "", nil)
		if r.code != 200 || !strings.Contains(r.hdr.Get("Content-Type"), wantCT) {
			t.Fatalf("GET %s: %d ct=%q", p, r.code, r.hdr.Get("Content-Type"))
		}
	}
	if r := e.doPub("GET", "/iot/missing.js", nil, "", nil); r.code != 404 || errCode(t, r) != "not_found" {
		t.Fatalf("GET /iot/missing.js: %d %s", r.code, r.body)
	}

	// --- API under the prefix ---
	if r := e.doPub("GET", "/iot/api/healthz", nil, "", nil); r.code != 200 || r.json(t)["status"] != "ok" {
		t.Fatalf("GET /iot/api/healthz: %d %s", r.code, r.body)
	}
	if r := e.doPub("GET", "/iot/api/devices", nil, "", nil); r.code != 401 || errCode(t, r) != "unauthorized" {
		t.Fatalf("unauth /iot/api/devices: %d %s", r.code, r.body)
	}
	if r := e.doPub("GET", "/iot/api/nope", nil, "", nil); r.code != 404 || errCode(t, r) != "not_found" {
		t.Fatalf("unknown /iot/api: %d %s", r.code, r.body)
	}

	// --- login + core API through the prefix ---
	lr := e.doPub("POST", "/iot/api/auth/login", map[string]any{"username": "admin", "password": "AdminPass123"}, "", nil)
	if lr.code != 200 {
		t.Fatalf("login via /iot/: %d %s", lr.code, lr.body)
	}
	tok := lr.json(t)["token"].(string)
	if len(lr.cook) == 0 || lr.cook[0].Name != "firerouteriot_session" || lr.cook[0].Path != "/" {
		t.Fatalf("cookie via /iot/: %+v", lr.cook)
	}
	if r := e.doPub("GET", "/iot/api/auth/me", nil, tok, nil); r.code != 200 {
		t.Fatalf("/iot/api/auth/me with /iot token: %d %s", r.code, r.body)
	}
	// Cookie auth works under the prefix too (same-site cookie, Path=/).
	if r := e.doPub("POST", "/iot/api/devices", map[string]any{"name": "前缀设备", "protocol": "mqtt", "address": "iot-pre-1"}, "",
		map[string]string{"Cookie": "firerouteriot_session=" + tok, "X-CSRF": "1"}); r.code != 201 {
		t.Fatalf("create via /iot/ with cookie: %d %s", r.code, r.body)
	}
	if r := e.doPub("GET", "/iot/api/devices", nil, tok, nil); r.code != 200 {
		t.Fatalf("list via /iot/: %d %s", r.code, r.body)
	} else if m := r.json(t); m["total"].(float64) != 1 {
		t.Fatalf("list via /iot/ total=%v", m["total"])
	}
	// Escaped path parameter through the prefix.
	e.doPub("POST", "/iot/api/devices", map[string]any{"name": "转义", "protocol": "mqtt", "address": "esc-a1"}, tok, nil)
	if r := e.doPub("GET", "/iot/api/devices/mqtt-esc%2Da1", nil, tok, nil); r.code != 200 {
		t.Fatalf("escaped id via /iot/: %d %s", r.code, r.body)
	} else if r.json(t)["id"] != "mqtt-esc-a1" {
		t.Fatalf("escaped id wrong: %v", r.json(t)["id"])
	}
	if r := e.doPub("DELETE", "/iot/api/devices/mqtt-esc-a1", nil, tok, nil); r.code != 200 {
		t.Fatalf("delete via /iot/: %d %s", r.code, r.body)
	}

	// --- root paths (console, root assets, root /api/..., near-miss prefixes)
	// are NOT served: 404 JSON, never HTML. A valid token does not help. ---
	for _, p := range []string{
		"/", "/index.html", "/styles.css", "/js/app.js", "/favicon.svg", "/manifest.webmanifest",
		"/devices", "/devices/abc",
		"/api/healthz", "/api/devices", "/api/auth/me", "/api/events/stream",
		"/iotx", "/iot-gateway/api/healthz", "/iot2/",
	} {
		r := e.doPub("GET", p, nil, tok, nil)
		if r.code != 404 || errCode(t, r) != "not_found" {
			t.Fatalf("GET %s via public handler: %d %s (want 404 not_found)", p, r.code, r.body)
		}
		if ct := r.hdr.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Fatalf("GET %s: content-type=%q (want json, no HTML)", p, ct)
		}
		if body := strings.ToLower(string(r.body)); strings.Contains(body, "<html") || strings.Contains(body, "<div") || strings.Contains(body, "<script") {
			t.Fatalf("GET %s: HTML leaked: %s", p, r.body)
		}
	}
}

// TestRootConsoleRemoved pins the removal of the standalone console at the
// gateway port root: the public Handler() answers 404 JSON (never HTML, never
// the login page) for "/", root-level static assets, root-level /api/... and
// near-miss prefixes; only /iot/... is routed to the console + API.
func TestRootConsoleRemoved(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	ts := httptest.NewServer(e.srv.Handler())
	defer ts.Close()

	// Real HTTP (not just ServeHTTP) through the public handler.
	res, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	rootBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 404 {
		t.Fatalf("GET /: status=%d want 404", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("GET /: content-type=%q want application/json", ct)
	}
	if res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET /: missing nosniff")
	}
	if res.Header.Get("Content-Security-Policy") != "" {
		t.Fatalf("GET /: unexpected CSP on 404: %q", res.Header.Get("Content-Security-Policy"))
	}
	var m map[string]any
	if err := json.Unmarshal(rootBody, &m); err != nil {
		t.Fatalf("GET /: body is not JSON: %q", rootBody)
	}
	em, _ := m["error"].(map[string]any)
	if em == nil || em["code"] != "not_found" {
		t.Fatalf("GET /: unexpected error body: %s", rootBody)
	}
	low := strings.ToLower(string(rootBody))
	for _, bad := range []string{"<html", "<body", "<script", "<div", "id=app", "login"} {
		if strings.Contains(low, bad) {
			t.Fatalf("GET /: body looks like console/login page (%q): %s", bad, rootBody)
		}
	}

	// /iot/ works over the same real HTTP server.
	res2, err := http.Get(ts.URL + "/iot/")
	if err != nil {
		t.Fatalf("GET /iot/: %v", err)
	}
	idxBody, _ := io.ReadAll(res2.Body)
	res2.Body.Close()
	if res2.StatusCode != 200 || !strings.Contains(string(idxBody), "<div id=app>") {
		t.Fatalf("GET /iot/: status=%d body=%q", res2.StatusCode, idxBody)
	}
	res3, err := http.Get(ts.URL + "/iot/api/healthz")
	if err != nil {
		t.Fatalf("GET /iot/api/healthz: %v", err)
	}
	res3.Body.Close()
	if res3.StatusCode != 200 {
		t.Fatalf("GET /iot/api/healthz: status=%d", res3.StatusCode)
	}

	// Methods on "/" all 404; login cannot be performed outside the prefix and
	// must not set a session cookie.
	for _, meth := range []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "DELETE"} {
		var rd io.Reader
		if meth == "POST" || meth == "PUT" {
			rd = strings.NewReader(`{"username":"admin","password":"AdminPass123"}`)
		}
		req, _ := http.NewRequest(meth, ts.URL+"/", rd)
		req.Header.Set("Content-Type", "application/json")
		rr, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s /: %v", meth, err)
		}
		rr.Body.Close()
		if rr.StatusCode != 404 {
			t.Fatalf("%s /: status=%d want 404", meth, rr.StatusCode)
		}
		if len(rr.Cookies()) != 0 {
			t.Fatalf("%s /: unexpected cookie: %v", meth, rr.Cookies())
		}
	}
	lr := e.doPub("POST", "/api/auth/login", map[string]any{"username": "admin", "password": "AdminPass123"}, "", nil)
	if lr.code != 404 || errCode(t, lr) != "not_found" || len(lr.cook) != 0 {
		t.Fatalf("POST /api/auth/login via public handler: %d cookies=%v body=%s", lr.code, lr.cook, lr.body)
	}
	// Root-level asset / API paths via the public handler.
	for _, p := range []string{"/styles.css", "/js/app.js", "/favicon.svg", "/api/healthz", "/api/devices", "/api/events/stream", "/devices", "/iotx"} {
		if r := e.doPub("GET", p, nil, "", nil); r.code != 404 || errCode(t, r) != "not_found" {
			t.Fatalf("GET %s: %d %s (want 404 not_found)", p, r.code, r.body)
		}
	}
	// SSE is not reachable at the root path either.
	if res, err := http.Get(ts.URL + "/api/events/stream"); err != nil {
		t.Fatalf("GET /api/events/stream: %v", err)
	} else {
		res.Body.Close()
		if res.StatusCode != 404 {
			t.Fatalf("GET /api/events/stream at root: status=%d want 404", res.StatusCode)
		}
	}
	// The internal subtree view still serves the console at "/" — that is what
	// /iot/ maps onto (handler-level tests rely on it), never exposed publicly.
	if r := e.do("GET", "/", nil, "", nil); r.code != 200 || !strings.Contains(string(r.body), "<div id=app>") {
		t.Fatalf("internal subtree view GET /: %d %s", r.code, r.body)
	}
}

func TestSSEStreamUnderIotPrefix(t *testing.T) {
	e := newAPIEnv(t, "AdminPass123")
	ts := httptest.NewServer(e.srv.Handler())
	defer ts.Close()

	lr := e.doPub("POST", "/iot/api/auth/login", map[string]any{"username": "admin", "password": "AdminPass123"}, "", nil)
	if lr.code != 200 {
		t.Fatalf("login via /iot/: %d %s", lr.code, lr.body)
	}
	token := lr.json(t)["token"].(string)

	// The root-level SSE endpoint is gone (404), only the prefixed one exists.
	if r, err := http.Get(ts.URL + "/api/events/stream"); err != nil || r.StatusCode != 404 {
		t.Fatalf("root sse should be 404: %v %v", err, r)
	} else {
		r.Body.Close()
	}
	if r, err := http.Get(ts.URL + "/iot/api/events/stream"); err != nil || r.StatusCode != 401 {
		t.Fatalf("unauth sse via /iot/: %v %v", err, r)
	} else {
		r.Body.Close()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sreq, _ := http.NewRequestWithContext(ctx, "GET", ts.URL+"/iot/api/events/stream?token="+token, nil)
	sr, err := http.DefaultClient.Do(sreq)
	if err != nil {
		t.Fatalf("sse connect via /iot/: %v", err)
	}
	defer sr.Body.Close()
	if sr.StatusCode != 200 || !strings.HasPrefix(sr.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("sse via /iot/: status=%d ct=%q", sr.StatusCode, sr.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(sr.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitLine := func(substr string) (string, bool) {
		deadline := time.After(3 * time.Second)
		for {
			select {
			case ln, ok := <-lines:
				if !ok {
					return "", false
				}
				if strings.Contains(ln, substr) {
					return ln, true
				}
			case <-deadline:
				return "", false
			}
		}
	}
	if _, ok := waitLine("event: hello"); !ok {
		t.Fatal("hello event not received via /iot/")
	}
	e.b.Publish(bus.Event{Type: bus.EvTelemetry, DeviceID: "mqtt-dev-1", Key: "temperature", Value: 28.5, Data: map[string]any{"unit": "°C"}})
	if _, ok := waitLine("event: telemetry"); !ok {
		t.Fatal("telemetry event not received via /iot/")
	}
	if ln, ok := waitLine(`"value":28.5`); !ok || !strings.Contains(ln, `"device_id":"mqtt-dev-1"`) {
		t.Fatalf("telemetry payload via /iot/ wrong: %q", ln)
	}
	cancel()
}
