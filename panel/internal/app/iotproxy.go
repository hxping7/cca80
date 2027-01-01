package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"firerouter-panel/internal/envcompat"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"firerouter-panel/internal/auth"
)

const (
	defaultIoTUpstream   = "http://127.0.0.1:8090"
	defaultIoTSSOKeyFile = "/etc/firerouter/sso.key"
	iotSSOKeyFileEnv     = "FIREROUTER_IOT_SSO_KEY_FILE"

	iotSSOUserHeader = "X-FireRouter-User"
	iotSSOAuthHeader = "X-FireRouter-Auth"

	// IoT 旧版会话 Cookie：单登录后不再需要，也不能透传给 IoT。
	iotLegacySessionCookie = "firerouteriot_session"
)

type iotCtxKey string

const (
	iotCtxUser iotCtxKey = "firerouter_sso_user"
	iotCtxAuth iotCtxKey = "firerouter_sso_auth"
)

// iotProxy 是面板 80 端口上的 /iot 反向代理：
//   - 先校验面板会话（firerouter_session Cookie 或面板 Authorization: Bearer）；
//   - 未登录 API 返回 401 sso_required，未登录页面 GET 302 到面板登录页；
//   - 已登录后剥离客户端伪造的 SSO 头、Authorization 与旧 firerouteriot_session Cookie，
//     注入 X-FireRouter-User / X-FireRouter-Auth（HMAC-SHA256）后原样转发到 IoT 回环上游。
type iotProxy struct {
	reverse  *httputil.ReverseProxy
	sessions *auth.Manager
	keyFile  string
}

// resolveIoTSSOKeyFile 选择 SSO 共享密钥路径：显式配置 > FIREROUTER_IOT_SSO_KEY_FILE > 默认路径。
func resolveIoTSSOKeyFile(explicit string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return p
	}
	if p := strings.TrimSpace(envcompat.Get(iotSSOKeyFileEnv)); p != "" {
		return p
	}
	return defaultIoTSSOKeyFile
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		case c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// loadIoTSSOKey 每次请求读取共享密钥（与 IoT 侧一致：去除首尾空白后的字节作为 HMAC key）。
// 缺失、不可读、空文件或不是 64 位 hex 时返回错误，由调用方 fail-closed 返回 503。
func loadIoTSSOKey(path string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("sso key path empty")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	k := strings.TrimSpace(string(raw))
	if !isHex64(k) {
		return nil, errors.New("sso key is not 64 hex chars")
	}
	return []byte(k), nil
}

// iotSSOMAC 计算 lowercase_hex(HMAC-SHA256(key, username))。
func iotSSOMAC(key []byte, username string) string {
	m := hmac.New(sha256.New, key)
	_, _ = m.Write([]byte(username))
	return hex.EncodeToString(m.Sum(nil))
}

func isIoTAPIPath(p string) bool {
	return p == "/iot/api" || strings.HasPrefix(p, "/iot/api/")
}

// stripHeaderFold 删除所有大小写变体匹配的请求头。
func stripHeaderFold(h http.Header, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}

// stripHeaderPrefixFold 删除所有以 prefix 开头（忽略大小写）的请求头。
func stripHeaderPrefixFold(h http.Header, prefix string) {
	lp := strings.ToLower(prefix)
	for k := range h {
		if strings.HasPrefix(strings.ToLower(k), lp) {
			delete(h, k)
		}
	}
}

// stripCookieFromHeader 从 Cookie 请求头中删除指定名称的 cookie，保留其余 Cookie 原顺序。
func stripCookieFromHeader(h http.Header, drop string) {
	lines := h.Values("Cookie")
	if len(lines) == 0 {
		return
	}
	h.Del("Cookie")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		for _, part := range strings.Split(line, ";") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			name := part
			if i := strings.IndexByte(part, '='); i >= 0 {
				name = strings.TrimSpace(part[:i])
			}
			if name == drop {
				continue
			}
			kept = append(kept, part)
		}
	}
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}

// validatePanelSession 校验面板会话：先 Cookie，再 Authorization: Bearer（任一有效即可）。
func validatePanelSession(r *http.Request, sessions *auth.Manager) (string, bool) {
	if sessions == nil || r == nil {
		return "", false
	}
	if c, err := r.Cookie(auth.CookieName); err == nil && c.Value != "" {
		if u, ok := sessions.Validate(c.Value); ok && u != "" {
			return u, true
		}
	}
	h := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		if tok := strings.TrimSpace(h[7:]); tok != "" {
			if u, ok := sessions.Validate(tok); ok && u != "" {
				return u, true
			}
		}
	}
	return "", false
}

// newIoTProxy 创建受面板会话保护的 /iot 反向代理。
// 已登录请求原样保留路径/查询串/请求体（不 StripPrefix），支持 SSE（立即 flush）、
// 大请求体；仅剥除面板 Authorization、旧 firerouteriot_session Cookie 与客户端伪造 SSO 头，
// 注入由共享密钥签名的单登录头后转发到 IoT 回环上游。
func newIoTProxy(rawUpstream, ssoKeyFile string, sessions *auth.Manager) http.Handler {
	rawUpstream = strings.TrimSpace(rawUpstream)
	if rawUpstream == "" {
		rawUpstream = defaultIoTUpstream
	}
	target, err := url.Parse(rawUpstream)
	if err != nil || target.Scheme == "" || target.Host == "" {
		log.Printf("iot proxy: invalid upstream %q, fallback to %s", rawUpstream, defaultIoTUpstream)
		target, _ = url.Parse(defaultIoTUpstream)
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	// 不透明转发：关闭自动压缩，避免改写 SSE 与大文件响应；SSE 长连接不应有响应头超时。
	transport.DisableCompression = true
	transport.ResponseHeaderTimeout = 0

	reverse := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = target.Scheme
			pr.Out.URL.Host = target.Host
			// 不修改 Path/RawPath/RawQuery：/iot 前缀原样交给 IoT 网关处理。
			pr.Out.Host = target.Host

			// Rewrite 模式会先剔除客户端 X-Forwarded-*；这里显式透传客户端已有的值，
			// 缺失时由 SetXForwarded 依据原始请求补充。
			inHost := pr.In.Header.Get("X-Forwarded-Host")
			inProto := pr.In.Header.Get("X-Forwarded-Proto")
			inPort := pr.In.Header.Get("X-Forwarded-Port")
			inForwarded := pr.In.Header.Values("Forwarded")
			inFor := pr.In.Header.Values("X-Forwarded-For")

			pr.SetXForwarded()
			if inHost != "" {
				pr.Out.Header.Set("X-Forwarded-Host", inHost)
			}
			if inProto != "" {
				pr.Out.Header.Set("X-Forwarded-Proto", inProto)
			}
			if inPort != "" {
				pr.Out.Header.Set("X-Forwarded-Port", inPort)
			}
			if len(inFor) > 0 {
				chain := strings.Join(inFor, ", ")
				if peer := pr.Out.Header.Get("X-Forwarded-For"); peer != "" {
					chain += ", " + peer
				}
				pr.Out.Header.Set("X-Forwarded-For", chain)
			}
			for _, v := range inForwarded {
				pr.Out.Header.Add("Forwarded", v)
			}

			// 单登录：客户端不得伪造 SSO 头；面板 Bearer 与旧 IoT Cookie 不透传。
			stripHeaderPrefixFold(pr.Out.Header, "X-FireRouter-")
			stripHeaderFold(pr.Out.Header, iotSSOUserHeader)
			stripHeaderFold(pr.Out.Header, iotSSOAuthHeader)
			stripHeaderFold(pr.Out.Header, "Authorization")
			stripCookieFromHeader(pr.Out.Header, iotLegacySessionCookie)

			if u, ok := pr.In.Context().Value(iotCtxUser).(string); ok && u != "" {
				pr.Out.Header.Set(iotSSOUserHeader, u)
			}
			if sig, ok := pr.In.Context().Value(iotCtxAuth).(string); ok && sig != "" {
				pr.Out.Header.Set(iotSSOAuthHeader, sig)
			}
		},
		Transport: transport,
		// FlushInterval=-1：每次写入立即 flush，保证 SSE 事件不被缓冲。
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("iot proxy: %s %s: %v", r.Method, r.URL.RequestURI(), err)
			WriteError(w, http.StatusBadGateway, "iot_unavailable", "IoT 服务暂不可用")
		},
	}

	return &iotProxy{
		reverse:  reverse,
		sessions: sessions,
		keyFile:  resolveIoTSSOKeyFile(ssoKeyFile),
	}
}

func (p *iotProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	username, ok := validatePanelSession(r, p.sessions)
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		if isIoTAPIPath(r.URL.Path) || r.Method != http.MethodGet {
			WriteError(w, http.StatusUnauthorized, "sso_required", "请先登录 firerouter")
			return
		}
		// 未登录页面导航：302 到面板登录页，redirect 仅为本请求的站内 RequestURI。
		w.Header().Set("Location", "/login?redirect="+url.QueryEscape(r.URL.RequestURI()))
		w.WriteHeader(http.StatusFound)
		return
	}

	key, err := loadIoTSSOKey(p.keyFile)
	if err != nil {
		// fail-closed：密钥缺失/不可读/格式非法时绝不降级为未鉴权透传或旧 IoT 登录。
		w.Header().Set("Cache-Control", "no-store")
		WriteError(w, http.StatusServiceUnavailable, "sso_unavailable", "SSO 密钥不可用")
		return
	}

	ctx := context.WithValue(r.Context(), iotCtxUser, username)
	ctx = context.WithValue(ctx, iotCtxAuth, iotSSOMAC(key, username))
	p.reverse.ServeHTTP(w, r.WithContext(ctx))
}

// ---------- /iot 面板内嵌 SPA 路由（不再反代 IoT 独立前端页面） ----------
//
// 仅 /iot/api 与 /iot/api/* 走上面的受保护反向代理（SSO 契约不变）。
// /iot、/iot/ 与其余非 API 的 /iot/* GET 属于面板 Vue SPA（firerouterIoT 模块）：
//   - 已登录：/iot、/iot/ 302 到 /iot/devices；其余 SPA 路径直接交给面板 handleSPA；
//   - 未登录：302 到 /login?redirect=<站内目标>（/iot、/iot/ 固定为 /iot/devices）；
//   - 旧独立 IoT 静态路径（/iot/manifest.webmanifest、/iot/sw.js、/iot/styles.css、/iot/favicon.svg、/iot/js/*、/iot/index.html）：无论登录与否均 404 JSON；
//   - 非 GET 且非 API：JSON 405（Allow: GET）。

// handleIoTEntry 处理 GET /iot 与 GET /iot/：已登录进面板 SPA 的 /iot/devices，未登录先去面板登录。
func (a *App) handleIoTEntry(w http.ResponseWriter, r *http.Request) {
	if _, ok := validatePanelSession(r, a.auth); !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", "/login?redirect="+url.QueryEscape("/iot/devices"))
		w.WriteHeader(http.StatusFound)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", "/iot/devices")
	w.WriteHeader(http.StatusFound)
}

// handleIoTLegacyStaticGone 处理旧独立 IoT 前端的静态资源路径（manifest/sw.js/styles.css/favicon.svg/js/*/index.html）。
// 无论是否登录都直接返回 404 JSON：不 302 到登录页、不返回面板 SPA HTML、不访问 IoT 上游。
func (a *App) handleIoTLegacyStaticGone(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	WriteError(w, http.StatusNotFound, "not_found", "旧独立 IoT 静态资源已下线，请使用面板入口")
}

// handleIoTShell 处理 GET /iot/* 中非 /iot/api 的 SPA 路径。
func (a *App) handleIoTShell(w http.ResponseWriter, r *http.Request) {
	if _, ok := validatePanelSession(r, a.auth); !ok {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", "/login?redirect="+url.QueryEscape(r.URL.RequestURI()))
		w.WriteHeader(http.StatusFound)
		return
	}
	// 已登录：直接服务面板 SPA（firerouter 壳 + 内嵌 firerouterIoT 视图），不再代理 IoT 独立页面。
	a.handleSPA(w, r)
}

// handleIoTMethodNotAllowed 处理 /iot 非 API 路径的非 GET 方法。
func (a *App) handleIoTMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", http.MethodGet)
	WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "IoT 页面仅支持 GET")
}
