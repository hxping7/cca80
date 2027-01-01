package app

import (
	"context"
	"net/http"
	"runtime/debug"

	"firerouter-panel/internal/auth"
)

type ctxKey string

const ctxUsername ctxKey = "username"

func (a *App) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Referrer-Policy", "same-origin")
		if len(r.URL.Path) >= 5 && r.URL.Path[:5] == "/api/" {
			w.Header().Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				// ReverseProxy 在客户端中断（导航/关闭页面）导致 body 复制失败时会按约定 panic(http.ErrAbortHandler)：
				// 交还 net/http 直接中止连接，避免 recoverer 在已发送响应头后再写 500 造成 superfluous WriteHeader。
				if rec == http.ErrAbortHandler {
					panic(http.ErrAbortHandler)
				}
				debug.PrintStack()
				WriteError(w, http.StatusInternalServerError, "internal", "内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *App) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/login" {
			next.ServeHTTP(w, r)
			return
		}
		if len(r.URL.Path) < 5 || r.URL.Path[:5] != "/api/" {
			next.ServeHTTP(w, r)
			return
		}
		token := auth.ExtractToken(r)
		username, ok := a.auth.Validate(token)
		if !ok {
			WriteError(w, http.StatusUnauthorized, "unauthorized", "未登录或会话已过期")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUsername, username)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func username(r *http.Request) string {
	if v, ok := r.Context().Value(ctxUsername).(string); ok {
		return v
	}
	return ""
}
