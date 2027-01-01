// Package store implements the SQLite persistence layer (pure Go, CGO-free).
package store

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"firerouter-iot/internal/model"
)

// Store wraps the SQLite database.
type Store struct {
	db   *sql.DB
	path string

	logger *slog.Logger
}

var (
	ErrNotFound = errors.New("not found")
	ErrExists   = errors.New("already exists")
)

const schema = `
CREATE TABLE IF NOT EXISTS kv (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  username TEXT PRIMARY KEY,
  password_hash TEXT NOT NULL,
  must_change INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  username TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
CREATE TABLE IF NOT EXISTS devices (
  id TEXT PRIMARY KEY,
  data TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS telemetry (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id TEXT NOT NULL,
  key TEXT NOT NULL,
  value_type TEXT NOT NULL,
  value_num REAL,
  value_str TEXT,
  unit TEXT,
  ts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_telemetry_dk_ts ON telemetry(device_id, key, ts);
CREATE INDEX IF NOT EXISTS idx_telemetry_ts ON telemetry(ts);
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  device_id TEXT NOT NULL DEFAULT '',
  type TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  data TEXT NOT NULL DEFAULT '{}',
  ts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_events_dev_ts ON events(device_id, ts);
CREATE INDEX IF NOT EXISTS idx_events_ts ON events(ts);
CREATE TABLE IF NOT EXISTS rules (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  data TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS rule_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  rule_id TEXT NOT NULL,
  rule_name TEXT NOT NULL DEFAULT '',
  ts INTEGER NOT NULL,
  status TEXT NOT NULL,
  trigger TEXT NOT NULL DEFAULT '',
  message TEXT NOT NULL DEFAULT '',
  steps TEXT NOT NULL DEFAULT '[]',
  duration_ms INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_rule_logs_ts ON rule_logs(ts);
CREATE INDEX IF NOT EXISTS idx_rule_logs_rule ON rule_logs(rule_id, ts);
CREATE TABLE IF NOT EXISTS mqtt_users (
  username TEXT PRIMARY KEY,
  role TEXT NOT NULL,
  device_id TEXT NOT NULL DEFAULT '',
  password_hash TEXT NOT NULL,
  topics TEXT NOT NULL DEFAULT '[]',
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS audit_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '',
  ip TEXT NOT NULL DEFAULT '',
  ts INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_ts ON audit_logs(ts);
`

// Open opens (and migrates) the SQLite database at path.
func Open(path string, logger *slog.Logger) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir data dir: %w", err)
	}
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "temp_store(MEMORY)")
	q.Add("_pragma", "cache_size(-2000)")
	q.Add("_pragma", "mmap_size(0)")
	q.Add("_pragma", "wal_autocheckpoint(500)")
	q.Add("_pragma", "foreign_keys(1)")
	dsn := "file:" + path + "?" + q.Encode()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A single connection keeps memory low on the 2GB board and serialises
	// writes (SQLITE_BUSY impossible); all queries here are short.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	s := &Store{db: db, path: path, logger: logger}
	// Incremental auto-vacuum must be enabled before the first table is created
	// for the database to actually be auto-vacuumed.
	var autoVac int
	_ = db.QueryRow("PRAGMA auto_vacuum").Scan(&autoVac)
	if autoVac == 0 {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&n); err == nil && n == 0 {
			_, _ = db.Exec("PRAGMA auto_vacuum=INCREMENTAL")
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	// The database holds password hashes, session token hashes and MQTT
	// credentials: keep the files owner-only (best effort; WAL/SHM included).
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		_ = os.Chmod(f, 0o600)
	}
	return s, nil
}

// Close closes the database and checkpoints the WAL.
func (s *Store) Close() error {
	_, _ = s.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return s.db.Close()
}

// DB returns the underlying database handle (for tests).
func (s *Store) DB() *sql.DB { return s.db }

// Path returns the DB file path.
func (s *Store) Path() string { return s.path }

// ---------- Password hashing (PBKDF2-HMAC-SHA256, stdlib only) ----------

const pbkdf2Iterations = 120000

func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var buf [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	u := make([]byte, hashLen)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:4])
		dk = prf.Sum(dk)
		t := dk[len(dk)-hashLen:]
		copy(u, t)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for x := range u {
				t[x] ^= u[x]
			}
		}
	}
	return dk[:keyLen]
}

// HashPassword hashes a plaintext password with a random salt.
func HashPassword(password string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		// crypto/rand failure is unrecoverable; fall back to time-based salt.
		for i := range salt {
			salt[i] = byte(time.Now().UnixNano() >> (i * 3))
		}
	}
	dk := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, 32)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdf2Iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(dk))
}

// VerifyPassword checks password against an encoded hash in constant time.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	var iter int
	if _, err := fmt.Sscanf(parts[1], "%d", &iter); err != nil || iter < 1000 || iter > 5000000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

func randomPassword(n int) string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// RandomToken returns a random hex token (n bytes -> 2n hex chars).
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// HashToken hashes a session token for storage.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ---------- Admin user ----------

// EnsureAdmin creates the admin account on first start. If envPassword is
// non-empty it is used (must_change=false); otherwise a random password is
// generated, must_change=true and written to <dataDir>/initial-admin-password.txt.
// Returns the plaintext password only when generated.
func (s *Store) EnsureAdmin(dataDir, envPassword string) (generatedPassword string, created bool, err error) {
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM users").Scan(&n); err != nil {
		return "", false, err
	}
	if n > 0 {
		return "", false, nil
	}
	now := time.Now().UnixMilli()
	pw := envPassword
	mustChange := 0
	if pw == "" {
		pw = randomPassword(16)
		mustChange = 1
		path := filepath.Join(dataDir, "initial-admin-password.txt")
		_ = os.WriteFile(path, []byte("admin / "+pw+"\n"), 0o600)
		generatedPassword = pw
	}
	if _, err := s.db.Exec(`INSERT INTO users(username,password_hash,must_change,created_at,updated_at) VALUES(?,?,?,?,?)`,
		"admin", HashPassword(pw), mustChange, now, now); err != nil {
		return "", false, err
	}
	return generatedPassword, true, nil
}

// AdminUser describes the admin account state.
type AdminUser struct {
	Username   string
	MustChange bool
	CreatedAt  int64
	UpdatedAt  int64
}

// GetUser returns the admin user.
func (s *Store) GetUser(username string) (AdminUser, string, bool, error) {
	var u AdminUser
	var must int
	var hash string
	err := s.db.QueryRow(`SELECT username,password_hash,must_change,created_at,updated_at FROM users WHERE username=?`, username).
		Scan(&u.Username, &hash, &must, &u.CreatedAt, &u.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return u, "", false, nil
	}
	if err != nil {
		return u, "", false, err
	}
	u.MustChange = must != 0
	return u, hash, true, nil
}

// SetPassword updates the password hash and must_change flag.
func (s *Store) SetPassword(username, newPassword string, mustChange bool) error {
	now := time.Now().UnixMilli()
	mc := 0
	if mustChange {
		mc = 1
	}
	res, err := s.db.Exec(`UPDATE users SET password_hash=?, must_change=?, updated_at=? WHERE username=?`,
		HashPassword(newPassword), mc, now, username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Sessions ----------

// CreateSession persists a session token hash.
func (s *Store) CreateSession(tokenHash, username string, expiresAt int64) error {
	now := time.Now().UnixMilli()
	_, err := s.db.Exec(`INSERT INTO sessions(token_hash,username,created_at,expires_at,last_seen) VALUES(?,?,?,?,?)`,
		tokenHash, username, now, expiresAt, now)
	return err
}

// GetSession looks up a session. expired sessions are treated as not found.
func (s *Store) GetSession(tokenHash string) (username string, expiresAt int64, ok bool, err error) {
	err = s.db.QueryRow(`SELECT username,expires_at FROM sessions WHERE token_hash=?`, tokenHash).Scan(&username, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, err
	}
	if expiresAt <= time.Now().UnixMilli() {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
		return "", 0, false, nil
	}
	return username, expiresAt, true, nil
}

// DeleteSession removes one session.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token_hash=?`, tokenHash)
	return err
}

// DeleteOtherSessions removes all sessions of username except keepTokenHash.
func (s *Store) DeleteOtherSessions(username, keepTokenHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE username=? AND token_hash<>?`, username, keepTokenHash)
	return err
}

// CleanupSessions deletes expired sessions.
func (s *Store) CleanupSessions() (int64, error) {
	res, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at<=?`, time.Now().UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---------- KV / settings ----------

func (s *Store) getKV(key string) (string, bool, error) {
	var v string
	err := s.db.QueryRow(`SELECT value FROM kv WHERE key=?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *Store) setKV(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO kv(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

// DeleteKV removes a kv entry.
func (s *Store) DeleteKV(key string) error {
	_, err := s.db.Exec(`DELETE FROM kv WHERE key=?`, key)
	return err
}

// GetSettings returns runtime settings (defaults overlaid with stored JSON).
func (s *Store) GetSettings() (model.Settings, error) {
	st := model.DefaultSettings()
	raw, ok, err := s.getKV("settings")
	if err != nil {
		return st, err
	}
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			return st, fmt.Errorf("decode settings: %w", err)
		}
	}
	return st, nil
}

// SaveSettings persists runtime settings.
func (s *Store) SaveSettings(st model.Settings) error {
	raw, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return s.setKV("settings", string(raw))
}

// GetJSON loads a JSON value from kv into v; returns false when missing.
func (s *Store) GetJSON(key string, v any) (bool, error) {
	raw, ok, err := s.getKV(key)
	if err != nil || !ok {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return false, err
	}
	return true, nil
}

// SetJSON stores a JSON value in kv.
func (s *Store) SetJSON(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.setKV(key, string(raw))
}

// ---------- Devices ----------

// ListDevices loads all devices.
func (s *Store) ListDevices() ([]*model.Device, error) {
	rows, err := s.db.Query(`SELECT data FROM devices ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Device
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var d model.Device
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			s.logger.Warn("skipping corrupt device row", "err", err)
			continue
		}
		out = append(out, &d)
	}
	return out, rows.Err()
}

// SaveDevice upserts a device.
func (s *Store) SaveDevice(d *model.Device) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO devices(id,data,updated_at) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`,
		d.ID, string(raw), d.UpdatedAt)
	return err
}

// DeleteDevice removes a device and its telemetry/events.
func (s *Store) DeleteDevice(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM devices WHERE id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM telemetry WHERE device_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM events WHERE device_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ---------- Telemetry ----------

// InsertTelemetryBatch writes telemetry points in one transaction.
func (s *Store) InsertTelemetryBatch(points []model.TelemetryPoint) error {
	if len(points) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO telemetry(device_id,key,value_type,value_num,value_str,unit,ts) VALUES(?,?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, p := range points {
		vtype, fnum, sstr := encodeValue(p.Value)
		if _, err := stmt.Exec(p.DeviceID, p.Key, vtype, fnum, sstr, p.Unit, p.TS); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func encodeValue(v any) (vtype string, num sql.NullFloat64, str sql.NullString) {
	switch x := v.(type) {
	case nil:
		return "null", num, sql.NullString{String: "", Valid: false}
	case bool:
		return "bool", sql.NullFloat64{}, sql.NullString{String: fmt.Sprintf("%t", x), Valid: true}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "null", num, str
		}
		return "num", sql.NullFloat64{Float64: x, Valid: true}, str
	case float32:
		return "num", sql.NullFloat64{Float64: float64(x), Valid: true}, str
	case int:
		return "num", sql.NullFloat64{Float64: float64(x), Valid: true}, str
	case int64:
		return "num", sql.NullFloat64{Float64: float64(x), Valid: true}, str
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return "num", sql.NullFloat64{Float64: f, Valid: true}, str
		}
		return "str", num, sql.NullString{String: x.String(), Valid: true}
	case string:
		return "str", num, sql.NullString{String: x, Valid: true}
	default:
		return "str", num, sql.NullString{String: fmt.Sprint(x), Valid: true}
	}
}

func decodeValue(vtype string, num sql.NullFloat64, str sql.NullString) any {
	switch vtype {
	case "num":
		if num.Valid {
			return num.Float64
		}
		return nil
	case "bool":
		return str.String == "true" || str.String == "1" || strings.EqualFold(str.String, "on")
	case "str":
		return str.String
	default:
		return nil
	}
}

// QueryTelemetry returns telemetry points (newest first).
func (s *Store) QueryTelemetry(deviceID, key string, from, to int64, limit int) ([]model.TelemetryPoint, error) {
	if limit <= 0 {
		limit = 200
	}
	if limit > 5000 {
		limit = 5000
	}
	q := `SELECT device_id,key,value_type,value_num,value_str,unit,ts FROM telemetry WHERE device_id=?`
	args := []any{deviceID}
	if key != "" {
		q += ` AND key=?`
		args = append(args, key)
	}
	if from > 0 {
		q += ` AND ts>=?`
		args = append(args, from)
	}
	if to > 0 {
		q += ` AND ts<=?`
		args = append(args, to)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.TelemetryPoint, 0, 32)
	for rows.Next() {
		var p model.TelemetryPoint
		var vtype string
		var num sql.NullFloat64
		var str sql.NullString
		var unit sql.NullString
		if err := rows.Scan(&p.DeviceID, &p.Key, &vtype, &num, &str, &unit, &p.TS); err != nil {
			return nil, err
		}
		p.Value = decodeValue(vtype, num, str)
		p.Unit = unit.String
		out = append(out, p)
	}
	return out, rows.Err()
}

// ---------- Events ----------

// AppendEvent inserts a device event and sets its ID.
func (s *Store) AppendEvent(e *model.DeviceEvent) error {
	raw, _ := json.Marshal(e.Data)
	if e.Data == nil {
		raw = []byte("{}")
	}
	if e.TS == 0 {
		e.TS = time.Now().UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO events(device_id,type,name,data,ts) VALUES(?,?,?,?,?)`, e.DeviceID, e.Type, e.Name, string(raw), e.TS)
	if err != nil {
		return err
	}
	e.ID, _ = res.LastInsertId()
	return nil
}

// ListEvents returns device events (newest first).
func (s *Store) ListEvents(deviceID string, limit int) ([]model.DeviceEvent, error) {
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	q := `SELECT id,device_id,type,name,data,ts FROM events`
	var args []any
	if deviceID != "" {
		q += ` WHERE device_id=?`
		args = append(args, deviceID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.DeviceEvent, 0, 16)
	for rows.Next() {
		var e model.DeviceEvent
		var data string
		if err := rows.Scan(&e.ID, &e.DeviceID, &e.Type, &e.Name, &data, &e.TS); err != nil {
			return nil, err
		}
		if data != "" {
			_ = json.Unmarshal([]byte(data), &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---------- Rules (implements rules.Storage) ----------

// ListRules returns all rules.
func (s *Store) ListRules() ([]*model.Rule, error) {
	rows, err := s.db.Query(`SELECT data FROM rules ORDER BY updated_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*model.Rule, 0, 8)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var r model.Rule
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			s.logger.Warn("skipping corrupt rule row", "err", err)
			continue
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// GetRule returns one rule.
func (s *Store) GetRule(id string) (*model.Rule, error) {
	var raw string
	err := s.db.QueryRow(`SELECT data FROM rules WHERE id=?`, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var r model.Rule
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// SaveRule upserts a rule.
func (s *Store) SaveRule(r *model.Rule) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	en := 0
	if r.Enabled {
		en = 1
	}
	_, err = s.db.Exec(`INSERT INTO rules(id,name,enabled,data,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name, enabled=excluded.enabled, data=excluded.data, updated_at=excluded.updated_at`,
		r.ID, r.Name, en, string(raw), r.UpdatedAt)
	return err
}

// DeleteRule removes a rule (logs are kept).
func (s *Store) DeleteRule(id string) error {
	_, err := s.db.Exec(`DELETE FROM rules WHERE id=?`, id)
	return err
}

// AppendRuleLog inserts a rule log and sets its ID.
func (s *Store) AppendRuleLog(l *model.RuleLog) (int64, error) {
	steps, _ := json.Marshal(l.Steps)
	if l.Steps == nil {
		steps = []byte("[]")
	}
	if l.TS == 0 {
		l.TS = time.Now().UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO rule_logs(rule_id,rule_name,ts,status,trigger,message,steps,duration_ms) VALUES(?,?,?,?,?,?,?,?)`,
		l.RuleID, l.RuleName, l.TS, l.Status, l.Trigger, l.Message, string(steps), l.DurationMS)
	if err != nil {
		return 0, err
	}
	l.ID, _ = res.LastInsertId()
	return l.ID, nil
}

// ListRuleLogs returns rule logs (newest first). ruleID=="" -> all rules.
func (s *Store) ListRuleLogs(ruleID string, limit int) ([]*model.RuleLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	q := `SELECT id,rule_id,rule_name,ts,status,trigger,message,steps,duration_ms FROM rule_logs`
	var args []any
	if ruleID != "" {
		q += ` WHERE rule_id=?`
		args = append(args, ruleID)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]*model.RuleLog, 0, 32)
	for rows.Next() {
		var l model.RuleLog
		var steps string
		if err := rows.Scan(&l.ID, &l.RuleID, &l.RuleName, &l.TS, &l.Status, &l.Trigger, &l.Message, &steps, &l.DurationMS); err != nil {
			return nil, err
		}
		if steps != "" {
			_ = json.Unmarshal([]byte(steps), &l.Steps)
		}
		out = append(out, &l)
	}
	return out, rows.Err()
}

// PruneRuleLogs deletes rule logs older than beforeMS.
func (s *Store) PruneRuleLogs(beforeMS int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM rule_logs WHERE ts<?`, beforeMS)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---------- MQTT users ----------

// ListMQTTUsers returns all MQTT accounts without hashes.
func (s *Store) ListMQTTUsers() ([]model.MQTTUser, error) {
	rows, err := s.db.Query(`SELECT username,role,device_id,topics,enabled,created_at,updated_at FROM mqtt_users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.MQTTUser, 0, 8)
	for rows.Next() {
		var u model.MQTTUser
		var topics string
		var en int
		if err := rows.Scan(&u.Username, &u.Role, &u.DeviceID, &topics, &en, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(topics), &u.Topics)
		u.Enabled = en == 1
		out = append(out, u)
	}
	return out, rows.Err()
}

// GetMQTTUser returns one account including its password hash.
func (s *Store) GetMQTTUser(username string) (model.MQTTUser, string, bool, error) {
	var u model.MQTTUser
	var topics, hash string
	var en int
	err := s.db.QueryRow(`SELECT username,role,device_id,topics,enabled,created_at,updated_at,password_hash FROM mqtt_users WHERE username=?`, username).
		Scan(&u.Username, &u.Role, &u.DeviceID, &topics, &en, &u.CreatedAt, &u.UpdatedAt, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return u, "", false, nil
	}
	if err != nil {
		return u, "", false, err
	}
	_ = json.Unmarshal([]byte(topics), &u.Topics)
	u.Enabled = en == 1
	return u, hash, true, nil
}

// SaveMQTTUser creates or updates an MQTT account. For updates, an empty
// passwordHash keeps the existing hash. Returns ErrExists if creating a
// duplicate and ErrNotFound if updating a missing account.
func (s *Store) SaveMQTTUser(u *model.MQTTUser, passwordHash string, create bool) error {
	topics, _ := json.Marshal(u.Topics)
	if topics == nil || string(topics) == "null" {
		topics = []byte("[]")
	}
	en := 0
	if u.Enabled {
		en = 1
	}
	now := time.Now().UnixMilli()
	if create {
		if _, _, ok, _ := s.GetMQTTUser(u.Username); ok {
			return ErrExists
		}
		if u.CreatedAt == 0 {
			u.CreatedAt = now
		}
		u.UpdatedAt = now
		_, err := s.db.Exec(`INSERT INTO mqtt_users(username,role,device_id,password_hash,topics,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			u.Username, u.Role, u.DeviceID, passwordHash, string(topics), en, u.CreatedAt, u.UpdatedAt)
		return err
	}
	u.UpdatedAt = now
	if passwordHash != "" {
		res, err := s.db.Exec(`UPDATE mqtt_users SET role=?,device_id=?,password_hash=?,topics=?,enabled=?,updated_at=? WHERE username=?`,
			u.Role, u.DeviceID, passwordHash, string(topics), en, u.UpdatedAt, u.Username)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	}
	res, err := s.db.Exec(`UPDATE mqtt_users SET role=?,device_id=?,topics=?,enabled=?,updated_at=? WHERE username=?`,
		u.Role, u.DeviceID, string(topics), en, u.UpdatedAt, u.Username)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteMQTTUser removes an account.
func (s *Store) DeleteMQTTUser(username string) error {
	_, err := s.db.Exec(`DELETE FROM mqtt_users WHERE username=?`, username)
	return err
}

// VerifyMQTTUser checks credentials for the broker; returns false for
// unknown/disabled accounts or bad passwords.
func (s *Store) VerifyMQTTUser(username, password string) (model.MQTTUser, bool) {
	if username == "" || password == "" {
		return model.MQTTUser{}, false
	}
	u, hash, ok, err := s.GetMQTTUser(username)
	if err != nil || !ok || !u.Enabled {
		return model.MQTTUser{}, false
	}
	if !VerifyPassword(password, hash) {
		return model.MQTTUser{}, false
	}
	return u, true
}

// ---------- Audit ----------

// AppendAudit writes an audit log entry.
func (s *Store) AppendAudit(a *model.AuditLog) error {
	if a.TS == 0 {
		a.TS = time.Now().UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO audit_logs(username,action,target,detail,ip,ts) VALUES(?,?,?,?,?,?)`,
		a.Username, a.Action, a.Target, a.Detail, a.IP, a.TS)
	if err != nil {
		return err
	}
	a.ID, _ = res.LastInsertId()
	return nil
}

// ListAudit returns audit entries (newest first).
func (s *Store) ListAudit(limit int) ([]model.AuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.Query(`SELECT id,username,action,target,detail,ip,ts FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.AuditLog, 0, 32)
	for rows.Next() {
		var a model.AuditLog
		if err := rows.Scan(&a.ID, &a.Username, &a.Action, &a.Target, &a.Detail, &a.IP, &a.TS); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------- Counts / stats ----------

// TableCounts are lightweight counts for /api/system/status.
type TableCounts struct {
	Devices       int   `json:"devices"`
	Rules         int   `json:"rules"`
	EnabledRules  int   `json:"enabled_rules"`
	MQTTUsers     int   `json:"mqtt_users"`
	TelemetryRows int64 `json:"telemetry_rows"`
	Events        int64 `json:"events"`
	RuleLogs      int64 `json:"rule_logs"`
	AuditLogs     int64 `json:"audit_logs"`
}

// Counts queries table counts.
func (s *Store) Counts() TableCounts {
	var c TableCounts
	_ = s.db.QueryRow(`SELECT count(*) FROM devices`).Scan(&c.Devices)
	_ = s.db.QueryRow(`SELECT count(*) FROM rules`).Scan(&c.Rules)
	_ = s.db.QueryRow(`SELECT count(*) FROM rules WHERE enabled=1`).Scan(&c.EnabledRules)
	_ = s.db.QueryRow(`SELECT count(*) FROM mqtt_users`).Scan(&c.MQTTUsers)
	_ = s.db.QueryRow(`SELECT count(*) FROM telemetry`).Scan(&c.TelemetryRows)
	_ = s.db.QueryRow(`SELECT count(*) FROM events`).Scan(&c.Events)
	_ = s.db.QueryRow(`SELECT count(*) FROM rule_logs`).Scan(&c.RuleLogs)
	_ = s.db.QueryRow(`SELECT count(*) FROM audit_logs`).Scan(&c.AuditLogs)
	return c
}

// FileSizes returns the sizes of the main DB and WAL files in bytes.
func (s *Store) FileSizes() (dbBytes int64, walBytes int64) {
	if fi, err := os.Stat(s.path); err == nil {
		dbBytes = fi.Size()
	}
	if fi, err := os.Stat(s.path + "-wal"); err == nil {
		walBytes = fi.Size()
	}
	return
}

// ---------- Maintenance / retention ----------

// MaintenanceResult summarizes one retention pass.
type MaintenanceResult struct {
	At            int64 `json:"at"`
	TelemetryOld  int64 `json:"telemetry_old_deleted"`
	TelemetryCap  int64 `json:"telemetry_cap_deleted"`
	TelemetrySize int64 `json:"telemetry_size_deleted"`
	EventsDeleted int64 `json:"events_deleted"`
	RuleLogsDel   int64 `json:"rule_logs_deleted"`
	SessionsDel   int64 `json:"sessions_deleted"`
	DBBytes       int64 `json:"db_bytes"`
	WALBytes      int64 `json:"wal_bytes"`
	TelemetryRows int64 `json:"telemetry_rows"`
}

// RunMaintenance enforces retention settings once.
func (s *Store) RunMaintenance(st model.Settings) (MaintenanceResult, error) {
	now := time.Now()
	res := MaintenanceResult{At: now.UnixMilli()}

	// 1. age based deletes
	if st.Retention.TelemetryDays > 0 {
		r, err := s.db.Exec(`DELETE FROM telemetry WHERE ts<?`, now.AddDate(0, 0, -st.Retention.TelemetryDays).UnixMilli())
		if err == nil {
			res.TelemetryOld, _ = r.RowsAffected()
		}
	}
	if st.Retention.EventDays > 0 {
		r, err := s.db.Exec(`DELETE FROM events WHERE ts<?`, now.AddDate(0, 0, -st.Retention.EventDays).UnixMilli())
		if err == nil {
			res.EventsDeleted, _ = r.RowsAffected()
		}
	}
	if st.Retention.RuleLogDays > 0 {
		r, err := s.db.Exec(`DELETE FROM rule_logs WHERE ts<?`, now.AddDate(0, 0, -st.Retention.RuleLogDays).UnixMilli())
		if err == nil {
			res.RuleLogsDel, _ = r.RowsAffected()
		}
	}

	// 2. row cap for telemetry
	if st.Retention.MaxTelemetryRows > 0 {
		var n int64
		if err := s.db.QueryRow(`SELECT count(*) FROM telemetry`).Scan(&n); err == nil && n > int64(st.Retention.MaxTelemetryRows) {
			excess := n - int64(st.Retention.MaxTelemetryRows)
			r, err := s.db.Exec(`DELETE FROM telemetry WHERE id IN (SELECT id FROM telemetry ORDER BY id ASC LIMIT ?)`, excess)
			if err == nil {
				res.TelemetryCap, _ = r.RowsAffected()
			}
		}
	}

	// 3. DB size cap: delete oldest telemetry in chunks until under the cap.
	if st.Retention.MaxDBSizeMB > 0 {
		limit := int64(st.Retention.MaxDBSizeMB) * 1024 * 1024
		for i := 0; i < 8; i++ {
			dbB, walB := s.FileSizes()
			if dbB+walB <= limit {
				break
			}
			// Delete the oldest 10% of telemetry (at least 500 rows) per chunk.
			var n int64
			_ = s.db.QueryRow(`SELECT count(*) FROM telemetry`).Scan(&n)
			if n == 0 {
				break
			}
			chunk := n / 10
			if chunk < 500 {
				chunk = 500
			}
			if chunk > n {
				chunk = n
			}
			r, err := s.db.Exec(`DELETE FROM telemetry WHERE id IN (SELECT id FROM telemetry ORDER BY id ASC LIMIT ?)`, chunk)
			if err != nil {
				break
			}
			aff, _ := r.RowsAffected()
			res.TelemetrySize += aff
			_, _ = s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		}
	}

	// 4. sessions cleanup
	if r, err := s.CleanupSessions(); err == nil {
		res.SessionsDel = r
	}

	// 5. reclaim free pages incrementally (bounded, eMMC friendly)
	_, _ = s.db.Exec(`PRAGMA incremental_vacuum(64)`)
	_, _ = s.db.Exec(`PRAGMA wal_checkpoint(PASSIVE)`)

	res.DBBytes, res.WALBytes = s.FileSizes()
	_ = s.db.QueryRow(`SELECT count(*) FROM telemetry`).Scan(&res.TelemetryRows)
	return res, nil
}

// StartMaintenance runs RunMaintenance every interval until ctx is done.
func (s *Store) StartMaintenance(ctx context.Context, interval time.Duration, getSettings func() model.Settings) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				st := getSettings()
				r, err := s.RunMaintenance(st)
				if err != nil {
					s.logger.Warn("maintenance failed", "err", err)
					continue
				}
				if r.TelemetryOld+r.TelemetryCap+r.TelemetrySize+r.EventsDeleted+r.RuleLogsDel > 0 {
					s.logger.Info("maintenance pruned data",
						"telemetry_old", r.TelemetryOld, "telemetry_cap", r.TelemetryCap,
						"telemetry_size", r.TelemetrySize, "events", r.EventsDeleted,
						"rule_logs", r.RuleLogsDel, "db_bytes", r.DBBytes, "wal_bytes", r.WALBytes)
				}
			}
		}
	}()
}
