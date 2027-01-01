// Package api implements the HTTP API, SSE stream and static web console.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/config"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/registry"
	"firerouter-iot/internal/store"
)

// ServiceError is an error with an HTTP status and machine-readable code.
type ServiceError struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *ServiceError) Error() string { return e.Message }

// Errf builds a ServiceError.
func Errf(status int, code, format string, args ...any) *ServiceError {
	return &ServiceError{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// WithDetails attaches details to a ServiceError.
func (e *ServiceError) WithDetails(d map[string]any) *ServiceError {
	e.Details = d
	return e
}

// RuleEngine is implemented by rules.Engine.
type RuleEngine interface {
	List() []*model.Rule
	Get(id string) (*model.Rule, bool)
	Create(r *model.Rule) (*model.Rule, error)
	Update(id string, r *model.Rule) (*model.Rule, error)
	Delete(id string) error
	RunNow(ctx context.Context, id string) (*model.RuleLog, error)
	Logs(ruleID string, limit int) ([]*model.RuleLog, error)
}

// Notifier is implemented by notify.Notifier (test endpoint).
type Notifier interface {
	Test(ctx context.Context, channel, title, message string) ([]model.NotifyResult, error)
}

// MQTTBackend wraps the MQTT broker service for the API.
type MQTTBackend interface {
	StatusJSON() any
	Summary() map[string]any
	Reconfigure(ctx context.Context, enabled bool, bind string, port int) error
	// ApplyUserChange pushes an account change to the broker so online
	// connections pick up the new ACL immediately (or are disconnected when the
	// account is disabled/deleted). It returns the number of dropped connections.
	ApplyUserChange(u model.MQTTUser, deviceAddress string) int
}

// BLEBackend wraps the BLE adapter for the API.
type BLEBackend interface {
	StatusJSON() any
	Summary() map[string]any
	Available() (bool, string, string) // available, reasonCode, errorText
	Recover(ctx context.Context) (any, error)
	StartScan(ctx context.Context, duration time.Duration) error
	StopScan() error
	ScanJSON() any
	ReadGATT(ctx context.Context, address string) (any, error)
}

// SettingsManager merges/validates/persists runtime settings and applies side
// effects (MQTT reconfigure, BLE settings).
type SettingsManager interface {
	Current() model.Settings
	Apply(patch map[string]any) (settings model.Settings, mqttRestarted bool, err error)
}

// Deps are the server dependencies.
type Deps struct {
	Config        *config.Config
	Store         *store.Store
	Bus           *bus.Bus
	Registry      *registry.Registry
	Rules         RuleEngine
	Notifier      Notifier
	MQTT          MQTTBackend
	BLE           BLEBackend
	Settings      SettingsManager
	ClassifyError func(error) *ServiceError
	StartTime     time.Time
	Version       string
	Commit        string
	BuildTime     string
	Logger        *slog.Logger

	// SSOKeyFile overrides the panel-proxy SSO shared secret path (tests/dev).
	// Empty -> FIREROUTER_IOT_SSO_KEY_FILE env -> DefaultSSOKeyFile (/etc/firerouter/sso.key).
	SSOKeyFile string
}

// Server is the HTTP server handler.
type Server struct {
	deps      Deps
	mux       *http.ServeMux
	web       fs.FS
	logger    *slog.Logger
	startedAt time.Time
	sso       *ssoAuthenticator

	loginMu    sync.Mutex
	loginState map[string]*loginAttempt
}

type loginAttempt struct {
	fails       int
	lockedUntil time.Time
	firstAt     time.Time
}

const (
	sessionCookie = "firerouteriot_session"
	sessionTTL    = 12 * time.Hour
	maxBodyBytes  = 1 << 20
)

// New creates a Server and registers routes.
func New(deps Deps, webFS fs.FS) *Server {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.StartTime.IsZero() {
		deps.StartTime = time.Now()
	}
	sso := newSSOAuthenticator(deps.SSOKeyFile)
	s := &Server{
		deps:       deps,
		mux:        http.NewServeMux(),
		web:        webFS,
		logger:     deps.Logger,
		startedAt:  deps.StartTime,
		sso:        sso,
		loginState: make(map[string]*loginAttempt),
	}
	s.routes()
	deps.Logger.Info("panel sso authenticator", "key_file", sso.keyFile, "available", sso.available())
	return s
}

// MountPrefix is the ONLY mount point of the whole console and API. Behind the
// management panel's port-80 reverse proxy the gateway is exposed as
// http://<board>/iot/ (the proxy forwards /iot/* verbatim to this server).
// Requests under MountPrefix are served by the internal route table with the
// prefix stripped ("/iot/api/healthz" -> "/api/healthz", "/iot/" -> "/").
//
// There is no standalone console at the gateway port root any more: anything
// outside MountPrefix ("/", "/index.html", "/styles.css", "/js/app.js",
// "/devices", "/api/...", "/iotx", ...) answers 404 JSON — never HTML, never
// the login page. The gateway port (127.0.0.1:8090, loopback only) is just the
// reverse-proxy upstream; the console's only entry is http://<board>/iot/.
const MountPrefix = "/iot"

// Handler returns the public http.Handler: the console + API are mounted only
// under MountPrefix; every other path is 404 JSON.
func (s *Server) Handler() http.Handler {
	root := s.mux
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("http handler panic", "path", r.URL.Path, "panic", rec)
				writeErr(w, http.StatusInternalServerError, "internal_error", "服务器内部错误", nil)
			}
		}()
		mounted, matched := stripMountPrefix(r, MountPrefix)
		if !matched {
			// Standalone console removed: root paths (console, static assets,
			// root-level /api/...) are not served. Plain 404 JSON, no HTML.
			w.Header().Set("X-Content-Type-Options", "nosniff")
			writeErr(w, http.StatusNotFound, "not_found", "资源不存在：控制台与接口仅挂载在 /iot/ 下（唯一入口 http://<board>/iot/）", nil)
			return
		}
		if mounted == nil {
			// Exactly "/iot": redirect to the canonical "/iot/" so relative
			// asset URLs (./styles.css, ./js/app.js) resolve under the prefix.
			target := MountPrefix + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		root.ServeHTTP(w, mounted)
	})
}

// subHandler exposes the internal route table as if it were mounted at "/"
// (API at "/api/...", console at "/"). It is not reachable over the network:
// Handler() only serves it behind MountPrefix. Used by in-package tests that
// exercise individual handlers.
func (s *Server) subHandler() http.Handler { return s.mux }

// stripMountPrefix rewrites a request whose path is prefix or prefix + "/..."
// into the equivalent subtree request (prefix removed, query and headers kept).
// matched=false: the path is not under the mount; the public Handler answers
// 404 JSON for it (only /iot/ is served).
// matched=true, rp==nil: the path equals prefix exactly (caller redirects).
func stripMountPrefix(r *http.Request, prefix string) (rp *http.Request, matched bool) {
	p := r.URL.Path
	if p == prefix {
		return nil, true
	}
	if !strings.HasPrefix(p, prefix+"/") {
		return nil, false
	}
	rest := strings.TrimPrefix(p, prefix)
	if rest == "" {
		rest = "/"
	}
	cp := r.Clone(r.Context())
	cp.URL.Path = rest
	if cp.URL.RawPath != "" {
		// Keep the escaped form in sync so escaped path parameters (e.g.
		// %3A in BLE MAC addresses) survive the rewrite byte-for-byte.
		raw := strings.TrimPrefix(cp.URL.RawPath, prefix)
		if raw == rest || raw == "" {
			cp.URL.RawPath = ""
		} else {
			cp.URL.RawPath = raw
		}
	}
	return cp, true
}

func (s *Server) routes() {
	m := s.mux
	// public
	m.HandleFunc("GET /api/healthz", s.handleHealthz)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)

	// auth (allowed while must_change_password)
	m.HandleFunc("POST /api/auth/logout", s.withAuth(false, s.handleLogout))
	m.HandleFunc("GET /api/auth/me", s.withAuth(false, s.handleMe))
	m.HandleFunc("POST /api/auth/password", s.withAuth(false, s.handlePassword))

	// system / settings
	m.HandleFunc("GET /api/system/status", s.withAuth(true, s.handleSystemStatus))
	m.HandleFunc("GET /api/audit", s.withAuth(true, s.handleAudit))
	m.HandleFunc("GET /api/settings", s.withAuth(true, s.handleGetSettings))
	m.HandleFunc("PUT /api/settings", s.withAuth(true, s.handlePutSettings))
	m.HandleFunc("POST /api/notify/test", s.withAuth(true, s.handleNotifyTest))

	// devices
	m.HandleFunc("GET /api/devices", s.withAuth(true, s.handleListDevices))
	m.HandleFunc("POST /api/devices", s.withAuth(true, s.handleCreateDevice))
	m.HandleFunc("GET /api/devices/{id}", s.withAuth(true, s.handleGetDevice))
	m.HandleFunc("PATCH /api/devices/{id}", s.withAuth(true, s.handleUpdateDevice))
	m.HandleFunc("PUT /api/devices/{id}", s.withAuth(true, s.handleUpdateDevice))
	m.HandleFunc("DELETE /api/devices/{id}", s.withAuth(true, s.handleDeleteDevice))
	m.HandleFunc("POST /api/devices/{id}/command", s.withAuth(true, s.handleDeviceCommand))
	m.HandleFunc("GET /api/devices/{id}/telemetry", s.withAuth(true, s.handleDeviceTelemetry))
	m.HandleFunc("GET /api/devices/{id}/events", s.withAuth(true, s.handleDeviceEvents))
	m.HandleFunc("GET /api/rooms", s.withAuth(true, s.handleRooms))

	// rules
	m.HandleFunc("GET /api/rules", s.withAuth(true, s.handleListRules))
	m.HandleFunc("POST /api/rules", s.withAuth(true, s.handleCreateRule))
	m.HandleFunc("GET /api/rules/{id}", s.withAuth(true, s.handleGetRule))
	m.HandleFunc("PUT /api/rules/{id}", s.withAuth(true, s.handleUpdateRule))
	m.HandleFunc("DELETE /api/rules/{id}", s.withAuth(true, s.handleDeleteRule))
	m.HandleFunc("POST /api/rules/{id}/run", s.withAuth(true, s.handleRunRule))
	m.HandleFunc("GET /api/rules/{id}/logs", s.withAuth(true, s.handleRuleLogs))
	m.HandleFunc("GET /api/rule-logs", s.withAuth(true, s.handleRuleLogs))

	// mqtt
	m.HandleFunc("GET /api/mqtt/status", s.withAuth(true, s.handleMQTTStatus))
	m.HandleFunc("GET /api/mqtt/users", s.withAuth(true, s.handleListMQTTUsers))
	m.HandleFunc("POST /api/mqtt/users", s.withAuth(true, s.handleCreateMQTTUser))
	m.HandleFunc("PUT /api/mqtt/users/{username}", s.withAuth(true, s.handleUpdateMQTTUser))
	m.HandleFunc("DELETE /api/mqtt/users/{username}", s.withAuth(true, s.handleDeleteMQTTUser))

	// ble
	m.HandleFunc("GET /api/ble/status", s.withAuth(true, s.handleBLEStatus))
	m.HandleFunc("POST /api/ble/recover", s.withAuth(true, s.handleBLERecover))
	m.HandleFunc("POST /api/ble/scan", s.withAuth(true, s.handleBLEScan))
	m.HandleFunc("POST /api/ble/scan/stop", s.withAuth(true, s.handleBLEStopScan))
	m.HandleFunc("GET /api/ble/scan", s.withAuth(true, s.handleBLEScanResults))
	m.HandleFunc("GET /api/ble/devices", s.withAuth(true, s.handleBLEDevices))
	m.HandleFunc("POST /api/ble/devices/{mac}/read", s.withAuth(true, s.handleBLERead))
	m.HandleFunc("POST /api/ble/import", s.withAuth(true, s.handleBLEImport))

	// realtime
	m.HandleFunc("GET /api/events/stream", s.withAuth(true, s.handleSSE))

	// static console
	m.HandleFunc("GET /", s.handleStatic)
}

// ---------- response helpers ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, message string, details map[string]any) {
	body := map[string]any{"error": map[string]any{"code": code, "message": message}}
	if len(details) > 0 {
		body["error"].(map[string]any)["details"] = details
	}
	writeJSON(w, status, body)
}

func (s *Server) writeServiceErr(w http.ResponseWriter, err error) {
	var se *ServiceError
	if errors.As(err, &se) {
		writeErr(w, se.Status, se.Code, se.Message, se.Details)
		return
	}
	if s.deps.ClassifyError != nil {
		if se := s.deps.ClassifyError(err); se != nil {
			writeErr(w, se.Status, se.Code, se.Message, se.Details)
			return
		}
	}
	s.logger.Warn("unclassified api error", "err", err)
	writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mt, _, err := mime.ParseMediaType(ct)
		if err != nil || mt != "application/json" {
			writeErr(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type 必须为 application/json", nil)
			return false
		}
	}
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(body)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid_json", "请求体为空或不是合法 JSON", nil)
		} else {
			writeErr(w, http.StatusBadRequest, "invalid_json", "JSON 解析失败: "+err.Error(), nil)
		}
		return false
	}
	// Reject trailing garbage.
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeErr(w, http.StatusBadRequest, "invalid_json", "请求体只能包含一个 JSON 对象", nil)
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) audit(r *http.Request, username, action, target, detail string) {
	a := &model.AuditLog{Username: username, Action: action, Target: target, Detail: detail, IP: clientIP(r), TS: time.Now().UnixMilli()}
	if err := s.deps.Store.AppendAudit(a); err != nil {
		s.logger.Warn("append audit failed", "err", err)
	}
}

func (s *Server) updateSettings(m map[string]any) {}

// ---------- static console ----------

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/api" {
		writeErr(w, http.StatusNotFound, "not_found", "接口不存在", nil)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, "method_not_allowed", "不支持的请求方法", nil)
		return
	}
	if s.web == nil {
		writeErr(w, http.StatusNotFound, "not_found", "静态资源未嵌入", nil)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	fi, err := fs.Stat(s.web, name)
	if err != nil || fi.IsDir() {
		// SPA fallback: unknown non-asset paths serve index.html.
		if strings.Contains(path.Base(name), ".") && !strings.HasSuffix(name, ".html") {
			writeErr(w, http.StatusNotFound, "not_found", "资源不存在", nil)
			return
		}
		name = "index.html"
	}
	data, err := fs.ReadFile(s.web, name)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "资源不存在", nil)
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if name == "index.html" {
		h.Set("Cache-Control", "no-cache")
	} else {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	ct := mime.TypeByExtension(path.Ext(name))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	h.Set("Content-Type", ct)
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
