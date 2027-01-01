package store

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"firerouter-iot/internal/model"
)

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func openTest(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "iot.db"), testLogger())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPasswordHashAndVerify(t *testing.T) {
	h := HashPassword("S3cret-pass!")
	if !VerifyPassword("S3cret-pass!", h) {
		t.Fatal("verify failed for correct password")
	}
	if VerifyPassword("wrong", h) {
		t.Fatal("verify accepted wrong password")
	}
	if h1, h2 := HashPassword("same"), HashPassword("same"); h1 == h2 {
		t.Fatal("hashes should be salted")
	}
	if VerifyPassword("x", "garbage") {
		t.Fatal("garbage hash accepted")
	}
}

func TestEnsureAdmin(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "iot.db"), testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// generated password path
	pw, created, err := st.EnsureAdmin(dir, "")
	if err != nil || !created || len(pw) != 16 {
		t.Fatalf("EnsureAdmin generated: pw=%q created=%v err=%v", pw, created, err)
	}
	u, _, ok, err := st.GetUser("admin")
	if err != nil || !ok || !u.MustChange {
		t.Fatalf("admin must_change expected true, got %+v ok=%v err=%v", u, ok, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "initial-admin-password.txt"))
	if err != nil || len(raw) == 0 {
		t.Fatalf("initial password file missing: %v", err)
	}
	// second call is a no-op
	pw2, created2, err := st.EnsureAdmin(dir, "other")
	if err != nil || created2 || pw2 != "" {
		t.Fatalf("second EnsureAdmin should be no-op: %q %v %v", pw2, created2, err)
	}
	if _, hash, _, _ := st.GetUser("admin"); !VerifyPassword(pw, hash) {
		t.Fatal("generated password does not verify")
	}
	if err := st.SetPassword("admin", "new-pass-123", false); err != nil {
		t.Fatal(err)
	}
	if u, hash, _, _ := st.GetUser("admin"); u.MustChange || !VerifyPassword("new-pass-123", hash) {
		t.Fatal("SetPassword did not update state")
	}
	if err := st.SetPassword("missing", "x", false); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// env password path
	dir2 := t.TempDir()
	st2, _ := Open(filepath.Join(dir2, "iot.db"), testLogger())
	defer st2.Close()
	pw3, created3, err := st2.EnsureAdmin(dir2, "EnvPass123")
	if err != nil || !created3 || pw3 != "" {
		t.Fatalf("env EnsureAdmin: %q %v %v", pw3, created3, err)
	}
	if u, hash, _, _ := st2.GetUser("admin"); u.MustChange || !VerifyPassword("EnvPass123", hash) {
		t.Fatal("env password should not set must_change and should verify")
	}
	if _, err := os.Stat(filepath.Join(dir2, "initial-admin-password.txt")); !os.IsNotExist(err) {
		t.Fatal("env password path must not write the initial password file")
	}
}

func TestSessions(t *testing.T) {
	st := openTest(t)
	tok := RandomToken(16)
	th := HashToken(tok)
	if err := st.CreateSession(th, "admin", time.Now().Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	u, _, ok, err := st.GetSession(th)
	if err != nil || !ok || u != "admin" {
		t.Fatalf("get session: %q %v %v", u, ok, err)
	}
	// expired
	th2 := HashToken("expired")
	_ = st.CreateSession(th2, "admin", time.Now().Add(-time.Second).UnixMilli())
	if _, _, ok, _ := st.GetSession(th2); ok {
		t.Fatal("expired session accepted")
	}
	// delete others keeps one
	th3 := HashToken("third")
	_ = st.CreateSession(th3, "admin", time.Now().Add(time.Hour).UnixMilli())
	if err := st.DeleteOtherSessions("admin", th); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := st.GetSession(th3); ok {
		t.Fatal("other session not deleted")
	}
	if _, _, ok, _ := st.GetSession(th); !ok {
		t.Fatal("kept session deleted")
	}
	if err := st.DeleteSession(th); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := st.GetSession(th); ok {
		t.Fatal("deleted session still valid")
	}
}

func TestSettingsKV(t *testing.T) {
	st := openTest(t)
	s, err := st.GetSettings()
	if err != nil || s.MQTT.Port != 1883 || s.Retention.TelemetryDays != 7 || !s.AutoRegister {
		t.Fatalf("defaults wrong: %+v err=%v", s, err)
	}
	s.SiteName = "home"
	s.MQTT.Port = 1884
	s.Notify.Enabled = true
	s.Notify.WebhookURL = "http://example.invalid/hook"
	if err := st.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	s2, _ := st.GetSettings()
	if s2.SiteName != "home" || s2.MQTT.Port != 1884 || !s2.Notify.Enabled || s2.Retention.MaxDBSizeMB != 96 {
		t.Fatalf("settings roundtrip wrong: %+v", s2)
	}
	type kvv struct {
		A int `json:"a"`
	}
	if err := st.SetJSON("k", kvv{A: 3}); err != nil {
		t.Fatal(err)
	}
	var out kvv
	if ok, err := st.GetJSON("k", &out); !ok || err != nil || out.A != 3 {
		t.Fatalf("kv json: %+v %v %v", out, ok, err)
	}
	if ok, _ := st.GetJSON("nope", &out); ok {
		t.Fatal("missing key reported ok")
	}
}

func TestDevicesAndTelemetry(t *testing.T) {
	st := openTest(t)
	now := time.Now().UnixMilli()
	d := &model.Device{ID: "esp32-1", Name: "温湿度", Protocol: "mqtt", Address: "esp32-1", Style: "cca80", Enabled: true, CreatedAt: now, UpdatedAt: now,
		State: map[string]model.PropState{"temperature": {Key: "temperature", Value: 23.5, Unit: "°C", TS: now}}}
	if err := st.SaveDevice(d); err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDevices()
	if err != nil || len(list) != 1 || list[0].State["temperature"].Value != 23.5 {
		t.Fatalf("list devices: %+v err=%v", list, err)
	}
	d.Name = "改名"
	_ = st.SaveDevice(d)
	list, _ = st.ListDevices()
	if list[0].Name != "改名" {
		t.Fatal("upsert failed")
	}

	pts := []model.TelemetryPoint{
		{DeviceID: "esp32-1", Key: "temperature", Value: 21.5, Unit: "°C", TS: now - 3000},
		{DeviceID: "esp32-1", Key: "temperature", Value: 22.0, Unit: "°C", TS: now - 2000},
		{DeviceID: "esp32-1", Key: "switch", Value: true, TS: now - 1000},
		{DeviceID: "esp32-1", Key: "mode", Value: "auto", TS: now},
		{DeviceID: "other", Key: "temperature", Value: 99.0, TS: now},
	}
	if err := st.InsertTelemetryBatch(pts); err != nil {
		t.Fatal(err)
	}
	got, err := st.QueryTelemetry("esp32-1", "", 0, 0, 10)
	if err != nil || len(got) != 4 {
		t.Fatalf("query: len=%d err=%v", len(got), err)
	}
	if got[0].Key != "mode" || got[0].Value != "auto" {
		t.Fatalf("newest first expected mode=auto, got %+v", got[0])
	}
	if got[1].Value != true {
		t.Fatalf("bool decode failed: %#v", got[1].Value)
	}
	if got[2].Value != 22.0 || got[2].Unit != "°C" {
		t.Fatalf("num decode failed: %+v", got[2])
	}
	got, _ = st.QueryTelemetry("esp32-1", "temperature", now-2500, 0, 10)
	if len(got) != 1 || got[0].Value != 22.0 {
		t.Fatalf("filtered query: %+v", got)
	}

	// events
	for i := 0; i < 3; i++ {
		e := &model.DeviceEvent{DeviceID: "esp32-1", Type: "event", Name: "button", Data: map[string]any{"n": i}, TS: now + int64(i)}
		if err := st.AppendEvent(e); err != nil || e.ID == 0 {
			t.Fatalf("append event: %v", err)
		}
	}
	evs, _ := st.ListEvents("esp32-1", 2)
	if len(evs) != 2 || evs[0].Data["n"].(float64) != 2 {
		t.Fatalf("list events: %+v", evs)
	}

	// delete device cascades telemetry/events
	if err := st.DeleteDevice("esp32-1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.QueryTelemetry("esp32-1", "", 0, 0, 10); len(got) != 0 {
		t.Fatal("telemetry not deleted with device")
	}
	if evs, _ := st.ListEvents("esp32-1", 10); len(evs) != 0 {
		t.Fatal("events not deleted with device")
	}
	if list, _ := st.ListDevices(); len(list) != 0 {
		t.Fatal("device not deleted")
	}
}

func TestRulesAndLogs(t *testing.T) {
	st := openTest(t)
	r := &model.Rule{ID: "rule-1", Name: "高温告警", Enabled: true, Trigger: model.Trigger{Type: "threshold", DeviceID: "d1", Key: "temperature", Op: ">", Value: 30.0},
		Actions: []model.Action{{Type: "notify", Message: "hot {{value}}"}}, CreatedAt: 1, UpdatedAt: 1}
	if err := st.SaveRule(r); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetRule("rule-1")
	if err != nil || got.Name != "高温告警" || len(got.Actions) != 1 {
		t.Fatalf("get rule: %+v %v", got, err)
	}
	list, _ := st.ListRules()
	if len(list) != 1 {
		t.Fatal("list rules")
	}
	if _, err := st.GetRule("missing"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	l := &model.RuleLog{RuleID: "rule-1", RuleName: r.Name, TS: time.Now().UnixMilli(), Status: "success", Trigger: "temperature>30", Steps: []model.ActionStep{{Type: "notify", OK: true, Detail: "sent", TS: 1}}, DurationMS: 12}
	id, err := st.AppendRuleLog(l)
	if err != nil || id == 0 {
		t.Fatalf("append log: %v", err)
	}
	logs, _ := st.ListRuleLogs("rule-1", 10)
	if len(logs) != 1 || logs[0].ID != id || len(logs[0].Steps) != 1 || logs[0].Steps[0].Type != "notify" {
		t.Fatalf("list logs: %+v", logs)
	}
	if n, err := st.PruneRuleLogs(time.Now().UnixMilli() + 1000); err != nil || n != 1 {
		t.Fatalf("prune logs: n=%d err=%v", n, err)
	}
	if logs, _ := st.ListRuleLogs("", 10); len(logs) != 0 {
		t.Fatal("logs not pruned")
	}
	_ = st.DeleteRule("rule-1")
	if _, err := st.GetRule("rule-1"); err != ErrNotFound {
		t.Fatal("rule not deleted")
	}
}

func TestMQTTUsers(t *testing.T) {
	st := openTest(t)
	u := &model.MQTTUser{Username: "dev-esp32-1", Role: "device", DeviceID: "esp32-1", Topics: []string{"cca80/esp32-1/telemetry"}, Enabled: true}
	if err := st.SaveMQTTUser(u, HashPassword("secret1"), true); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveMQTTUser(u, HashPassword("secret2"), true); err != ErrExists {
		t.Fatalf("expected ErrExists, got %v", err)
	}
	if _, ok := st.VerifyMQTTUser("dev-esp32-1", "secret1"); !ok {
		t.Fatal("verify correct password failed")
	}
	if _, ok := st.VerifyMQTTUser("dev-esp32-1", "wrong"); ok {
		t.Fatal("verify wrong password succeeded")
	}
	if _, ok := st.VerifyMQTTUser("", ""); ok {
		t.Fatal("anonymous accepted")
	}
	// update without password keeps old hash
	u.Role = "readonly"
	u.Enabled = false
	if err := st.SaveMQTTUser(u, "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.VerifyMQTTUser("dev-esp32-1", "secret1"); ok {
		t.Fatal("disabled user accepted")
	}
	u.Enabled = true
	u.Role = "device"
	u.DeviceID = "esp32-1"
	if err := st.SaveMQTTUser(u, "", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.VerifyMQTTUser("dev-esp32-1", "secret1"); !ok {
		t.Fatal("update without password should keep old hash")
	}
	// update password
	if err := st.SaveMQTTUser(u, HashPassword("secret3"), false); err != nil {
		t.Fatal(err)
	}
	if _, ok := st.VerifyMQTTUser("dev-esp32-1", "secret3"); !ok {
		t.Fatal("new password rejected")
	}
	if err := st.SaveMQTTUser(&model.MQTTUser{Username: "ghost", Role: "admin", Enabled: true}, "h", false); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	users, _ := st.ListMQTTUsers()
	if len(users) != 1 || users[0].Username != "dev-esp32-1" {
		t.Fatalf("list users: %+v", users)
	}
	_ = st.DeleteMQTTUser("dev-esp32-1")
	if _, _, ok, _ := st.GetMQTTUser("dev-esp32-1"); ok {
		t.Fatal("user not deleted")
	}
}

func TestAuditAndCounts(t *testing.T) {
	st := openTest(t)
	for i := 0; i < 3; i++ {
		if err := st.AppendAudit(&model.AuditLog{Username: "admin", Action: "test", Target: "t", TS: int64(i + 1)}); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := st.ListAudit(2)
	if len(list) != 2 || list[0].TS != 3 {
		t.Fatalf("audit order: %+v", list)
	}
	c := st.Counts()
	if c.AuditLogs != 3 {
		t.Fatalf("counts: %+v", c)
	}
}

func TestRunMaintenance(t *testing.T) {
	st := openTest(t)
	now := time.Now().UnixMilli()
	old := now - 30*24*3600*1000
	pts := []model.TelemetryPoint{
		{DeviceID: "d1", Key: "k", Value: 1.0, TS: old},
		{DeviceID: "d1", Key: "k", Value: 2.0, TS: old + 1000},
		{DeviceID: "d1", Key: "k", Value: 3.0, TS: now},
	}
	_ = st.InsertTelemetryBatch(pts)
	_ = st.AppendEvent(&model.DeviceEvent{DeviceID: "d1", Type: "event", Name: "old", TS: old})
	_ = st.AppendEvent(&model.DeviceEvent{DeviceID: "d1", Type: "event", Name: "new", TS: now})
	_, _ = st.AppendRuleLog(&model.RuleLog{RuleID: "r", TS: old, Status: "success"})
	_, _ = st.AppendRuleLog(&model.RuleLog{RuleID: "r", TS: now, Status: "success"})
	_ = st.CreateSession(HashToken("x"), "admin", now-1000)

	cfg := model.DefaultSettings()
	cfg.Retention.TelemetryDays = 7
	cfg.Retention.EventDays = 7
	cfg.Retention.RuleLogDays = 7
	res, err := st.RunMaintenance(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if res.TelemetryOld != 2 || res.EventsDeleted != 1 || res.RuleLogsDel != 1 || res.SessionsDel < 1 {
		t.Fatalf("maintenance result: %+v", res)
	}
	if res.TelemetryRows != 1 {
		t.Fatalf("telemetry rows after prune: %d", res.TelemetryRows)
	}
	// row cap
	for i := 0; i < 10; i++ {
		_ = st.InsertTelemetryBatch([]model.TelemetryPoint{{DeviceID: "d1", Key: "k", Value: float64(i), TS: now + int64(i)}})
	}
	cfg.Retention.MaxTelemetryRows = 5
	res2, _ := st.RunMaintenance(cfg)
	if res2.TelemetryCap != 6 || res2.TelemetryRows != 5 {
		t.Fatalf("row cap: %+v", res2)
	}
	// size cap: tiny cap forces deletion of oldest telemetry
	cfg.Retention.MaxDBSizeMB = 1
	cfg.Retention.MaxTelemetryRows = 1000
	res3, _ := st.RunMaintenance(cfg)
	if res3.TelemetrySize == 0 && res3.DBBytes > 2*1024*1024 {
		t.Fatalf("size cap did not prune: %+v", res3)
	}
}
