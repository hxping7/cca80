// Package auth 实现会话内存存储、登录限速与认证中间件。
package auth

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	CookieName    = "firerouter_session"
	SessionTTL    = 12 * time.Hour
	CookieMaxAge  = 43200
	maxFailsPerMin = 8
)

type session struct {
	username string
	expires  time.Time
}

type failEntry struct {
	count int
	reset time.Time
}

// Manager 会话与限速管理器（内存态，重启需重新登录）。
type Manager struct {
	mu        sync.Mutex
	sessions  map[string]*session
	fails     map[string]*failEntry
}

// New 构造 Manager。
func New() *Manager {
	return &Manager{sessions: map[string]*session{}, fails: map[string]*failEntry{}}
}

// NewSession 创建会话，返回 token 与 RFC3339 过期时间。
func (m *Manager) NewSession(username string) (token string, expiresAt string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token = hex.EncodeToString(b)
	exp := time.Now().UTC().Add(SessionTTL)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[token] = &session{username: username, expires: exp}
	return token, exp.Format(time.RFC3339)
}

// Validate 校验 token，返回用户名。
func (m *Manager) Validate(token string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[token]
	if !ok {
		return "", false
	}
	if time.Now().UTC().After(s.expires) {
		delete(m.sessions, token)
		return "", false
	}
	return s.username, true
}

// Revoke 注销会话。
func (m *Manager) Revoke(token string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, token)
}

// LoginAllowed 返回该 IP 是否仍可尝试登录。
func (m *Manager) LoginAllowed(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.fails[ip]
	if !ok || time.Now().UTC().After(e.reset) {
		return true
	}
	return e.count < maxFailsPerMin
}

// RecordFailure 记录一次登录失败，超限返回当前计数。
func (m *Manager) RecordFailure(ip string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now().UTC()
	e, ok := m.fails[ip]
	if !ok || now.After(e.reset) {
		e = &failEntry{reset: now.Add(time.Minute)}
		m.fails[ip] = e
	}
	e.count++
	return e.count
}

// ResetFailures 登录成功后清零。
func (m *Manager) ResetFailures(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.fails, ip)
}

// ExtractToken 从 Cookie 或 Authorization 头提取 token。
func ExtractToken(r *http.Request) string {
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		return c.Value
	}
	h := r.Header.Get("Authorization")
	if h != "" {
		if strings.HasPrefix(strings.ToLower(h), "bearer ") {
			return strings.TrimSpace(h[7:])
		}
	}
	return ""
}
