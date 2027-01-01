package app

import (
	"net/http"

	"firerouter-panel/internal/auth"
	"firerouter-panel/internal/bluetooth"
	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/music"
	"firerouter-panel/internal/nathub"
	"firerouter-panel/internal/netcfg"
	"firerouter-panel/internal/ota"
	"firerouter-panel/internal/proxy"
	"firerouter-panel/internal/shares"
	"firerouter-panel/internal/site"
	"firerouter-panel/internal/sshcfg"
	"firerouter-panel/internal/store"
	"firerouter-panel/internal/sysinfo"
	"firerouter-panel/web"
)

// Config App 组装配置。
type Config struct {
	Store   *store.Store
	Helper  *helperclient.Client
	Version string
	USBDirs []string
	// IoTUpstream 是 /iot 反向代理目标；为空时默认 http://127.0.0.1:8090。
	IoTUpstream string
	// IoTSSOKeyFile 是面板与 IoT 的 SSO 共享密钥路径；为空时读取 FIREROUTER_IOT_SSO_KEY_FILE，
	// 再回退 /etc/firerouter/sso.key。
	IoTSSOKeyFile string
}

// App 顶层应用。
type App struct {
	store    *store.Store
	auth     *auth.Manager
	sys      *sysinfo.Service
	net      *netcfg.Service
	bt       *bluetooth.Service
	nathub   *nathub.Service
	proxy    *proxy.Service
	site     *site.Service
	music    *music.Service
	ota      *ota.Service
	ssh      *sshcfg.Service
	shares   *shares.Service
	version  string
	mux      *http.ServeMux
	iotProxy http.Handler
}

// New 构造 App 并注册路由。
func New(cfg Config) *App {
	a := &App{
		store:   cfg.Store,
		auth:    auth.New(),
		sys:     sysinfo.New(cfg.Version),
		net:     netcfg.New(cfg.Helper),
		bt:      bluetooth.New(cfg.Helper),
		nathub:  nathub.New(cfg.Store),
		proxy:   proxy.New(cfg.Store, cfg.Helper, cfg.Store.Dir()),
		site:    site.New(cfg.Store, cfg.Store.Dir()),
		music:   music.New(cfg.Store, cfg.Store.Dir(), cfg.USBDirs, cfg.Helper),
		ota:     ota.New(cfg.Helper),
		ssh:     sshcfg.New(cfg.Helper),
		shares:  shares.New(cfg.Helper),
		version: cfg.Version,
		mux:     http.NewServeMux(),
	}
	a.iotProxy = newIoTProxy(cfg.IoTUpstream, cfg.IoTSSOKeyFile, a.auth)
	a.registerRoutes()
	return a
}

// Handler 返回带中间件的根 http.Handler。
func (a *App) Handler() http.Handler {
	root := a.securityHeaders(a.recoverer(a.authMiddleware(a.mux)))
	return root
}

// Store 暴露 store 给 main（改密码等）。
func (a *App) Store() *store.Store { return a.store }

// Auth 暴露 auth manager。
func (a *App) Auth() *auth.Manager { return a.auth }

// Dist 嵌入前端资产（只读）。
var _ = web.Dist
