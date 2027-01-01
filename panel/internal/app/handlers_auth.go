package app

import (
	"net/http"

	"firerouter-panel/internal/auth"
	"firerouter-panel/internal/store"
)

type loginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := ClientIP(r)
	if !a.auth.LoginAllowed(ip) {
		WriteError(w, http.StatusTooManyRequests, "too_many_attempts", "登录失败次数过多，请 1 分钟后重试")
		return
	}
	var req loginReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	var d store.Data
	a.store.View(func(data *store.Data) { d = *data })
	valid := req.Username == "admin" && store.VerifyPassword(req.Password, d.AdminSalt, d.AdminPasswordHash)
	if !valid {
		a.auth.RecordFailure(ip)
		WriteError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	a.auth.ResetFailures(ip)
	token, expires := a.auth.NewSession("admin")
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: token, Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: auth.CookieMaxAge,
	})
	WriteJSON(w, http.StatusOK, map[string]any{
		"token": token, "expires_at": expires,
		"user": map[string]any{"username": "admin"},
	})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if token := auth.ExtractToken(r); token != "" {
		a.auth.Revoke(token)
	}
	http.SetCookie(w, &http.Cookie{
		Name: auth.CookieName, Value: "", Path: "/",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1,
	})
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"username": username(r)})
}

type passwordReq struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

func (a *App) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req passwordReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if len(req.NewPassword) < 6 {
		WriteError(w, http.StatusBadRequest, "invalid_password", "新密码长度不能少于 6 位")
		return
	}
	var d store.Data
	a.store.View(func(data *store.Data) { d = *data })
	if !store.VerifyPassword(req.OldPassword, d.AdminSalt, d.AdminPasswordHash) {
		WriteError(w, http.StatusForbidden, "invalid_password", "旧密码错误")
		return
	}
	salt := store.NewSalt()
	hash := store.HashPassword(req.NewPassword, salt)
	_ = a.store.Update(func(data *store.Data) {
		data.AdminSalt = salt
		data.AdminPasswordHash = hash
	})
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}
