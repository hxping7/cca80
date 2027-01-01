package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"firerouter-iot/internal/model"
	"firerouter-iot/internal/store"
)

type sessionInfo struct {
	Username   string
	TokenHash  string
	ExpiresAt  int64
	MustChange bool
	ViaBearer  bool
	// SSO is true when the session was established by the FireRouter panel
	// reverse-proxy headers (X-FireRouter-User + X-FireRouter-Auth) instead of
	// an IoT session token. SSO sessions map to the IoT admin account, never
	// trigger must_change_password and never carry a TokenHash. SSOUser is the
	// panel-side username from X-FireRouter-User (empty for token sessions).
	SSO     bool
	SSOUser string
}

type sessCtxKey struct{}

func sessionFrom(r *http.Request) *sessionInfo {
	s, _ := r.Context().Value(sessCtxKey{}).(*sessionInfo)
	return s
}

// resolveSession resolves the caller identity. Order:
//  1. Panel-proxy SSO headers (X-FireRouter-User / X-FireRouter-Auth) — only
//     honoured from a loopback peer with a valid HMAC; takes priority over any
//     stale IoT bearer token / cookie (an invalid old token never blocks SSO).
//  2. Bearer token, firerouteriot_session cookie, or (SSE only) ?token= query.
func (s *Server) resolveSession(r *http.Request) *sessionInfo {
	if ssoUser, ok := s.sso.verify(r); ok {
		// ViaBearer stays false so SSO-authenticated mutations still require
		// the X-CSRF: 1 header; MustChange is false (never gated by password change).
		return &sessionInfo{Username: ssoAdminUsername, SSO: true, SSOUser: ssoUser}
	}
	var token string
	viaBearer := false
	if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		token = strings.TrimSpace(h[7:])
		viaBearer = token != ""
	}
	if token == "" {
		if c, err := r.Cookie(sessionCookie); err == nil && c.Value != "" {
			token = c.Value
		}
	}
	if token == "" && r.URL.Path == "/api/events/stream" {
		if q := r.URL.Query().Get("token"); q != "" {
			token = q
		}
	}
	if token == "" {
		return nil
	}
	th := store.HashToken(token)
	username, exp, ok, err := s.deps.Store.GetSession(th)
	if err != nil || !ok {
		return nil
	}
	u, _, okU, err := s.deps.Store.GetUser(username)
	if err != nil || !okU {
		return nil
	}
	return &sessionInfo{Username: username, TokenHash: th, ExpiresAt: exp, MustChange: u.MustChange, ViaBearer: viaBearer}
}

// withAuth wraps a handler with session auth, must-change-password gating and
// CSRF protection for cookie-authenticated mutations.
func (s *Server) withAuth(requireChanged bool, h func(w http.ResponseWriter, r *http.Request, sess *sessionInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := s.resolveSession(r)
		if sess == nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "请先登录", nil)
			return
		}
		if requireChanged && sess.MustChange {
			writeErr(w, http.StatusForbidden, "password_change_required", "首次登录请先修改密码", nil)
			return
		}
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if !sess.ViaBearer && r.Header.Get("X-CSRF") != "1" {
				writeErr(w, http.StatusForbidden, "csrf_failed", "缺少 X-CSRF 请求头", nil)
				return
			}
		}
		ctx := context.WithValue(r.Context(), sessCtxKey{}, sess)
		h(w, r.WithContext(ctx), sess)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	s.loginMu.Lock()
	att := s.loginState[ip]
	if att == nil {
		att = &loginAttempt{firstAt: time.Now()}
		s.loginState[ip] = att
	}
	if time.Now().Before(att.lockedUntil) {
		retry := int(time.Until(att.lockedUntil).Seconds()) + 1
		s.loginMu.Unlock()
		writeErr(w, http.StatusTooManyRequests, "too_many_attempts", "登录失败次数过多，请稍后再试", map[string]any{"retry_after_sec": retry})
		return
	}
	s.loginMu.Unlock()

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	u, hash, ok, err := s.deps.Store.GetUser(req.Username)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "读取账号失败", nil)
		return
	}
	pass := ok && store.VerifyPassword(req.Password, hash)
	if !pass {
		s.loginMu.Lock()
		att.fails++
		if att.fails >= 5 {
			att.lockedUntil = time.Now().Add(60 * time.Second)
			att.fails = 0
		}
		s.loginMu.Unlock()
		s.audit(r, req.Username, "login_failed", "", "")
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误", nil)
		return
	}
	s.loginMu.Lock()
	delete(s.loginState, ip)
	s.loginMu.Unlock()

	token := store.RandomToken(32)
	expires := time.Now().Add(sessionTTL).UnixMilli()
	if err := s.deps.Store.CreateSession(store.HashToken(token), u.Username, expires); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "创建会话失败", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL / time.Second),
	})
	s.audit(r, u.Username, "login", "", "")
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"token": token,
		"user": map[string]any{
			"username":             u.Username,
			"must_change_password": u.MustChange,
		},
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if sess.SSO {
		// SSO sessions live in the panel's session store, not in the IoT
		// session table: there is nothing to revoke here (TokenHash is empty).
		// The browser ends the panel session via same-origin POST /api/auth/logout.
		s.audit(r, sess.Username, "logout", "", "sso")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sso": true})
		return
	}
	_ = s.deps.Store.DeleteSession(sess.TokenHash)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1, SameSite: http.SameSiteLaxMode})
	s.audit(r, sess.Username, "logout", "", "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	out := map[string]any{
		"username":             sess.Username,
		"must_change_password": sess.MustChange,
		"expires_at":           sess.ExpiresAt,
		"sso":                  sess.SSO,
	}
	if sess.SSO && sess.SSOUser != "" {
		out["sso_user"] = sess.SSOUser
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if sess.SSO {
		// The IoT password page/entry is disabled in SSO mode: the account is
		// managed by the panel. Refuse rather than mutate the shared admin password.
		writeErr(w, http.StatusForbidden, "sso_managed", "SSO 模式下账号由管理面板管理，IoT 密码修改已停用", nil)
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	u, hash, ok, err := s.deps.Store.GetUser(sess.Username)
	if err != nil || !ok {
		writeErr(w, http.StatusInternalServerError, "internal_error", "读取账号失败", nil)
		return
	}
	if !store.VerifyPassword(req.OldPassword, hash) {
		writeErr(w, http.StatusForbidden, "invalid_password", "原密码不正确", nil)
		return
	}
	if len([]rune(req.NewPassword)) < 8 {
		writeErr(w, http.StatusBadRequest, "weak_password", "新密码至少 8 位", nil)
		return
	}
	if req.NewPassword == req.OldPassword {
		writeErr(w, http.StatusBadRequest, "weak_password", "新密码不能与原密码相同", nil)
		return
	}
	if err := s.deps.Store.SetPassword(u.Username, req.NewPassword, false); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user_not_found", "账号不存在", nil)
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", "修改密码失败", nil)
		return
	}
	_ = s.deps.Store.DeleteOtherSessions(u.Username, sess.TokenHash)
	s.audit(r, u.Username, "password_changed", u.Username, "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"version":    s.deps.Version,
		"commit":     s.deps.Commit,
		"build_time": s.deps.BuildTime,
		"uptime_sec": int64(time.Since(s.startedAt).Seconds()),
		"time":       time.Now().UnixMilli(),
	})
}

// sessionUser returns the username for audit calls.
func sessionUser(sess *sessionInfo) string {
	if sess == nil {
		return ""
	}
	return sess.Username
}

var _ = model.AuditLog{}
