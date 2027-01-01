package app

import "net/http"

func (a *App) registerRoutes() {
	m := a.mux

	// 健康检查（公开）
	m.HandleFunc("GET /healthz", a.handleHealthz)

	// 鉴权
	m.HandleFunc("POST /api/auth/login", a.handleLogin)
	m.HandleFunc("POST /api/auth/logout", a.handleLogout)
	m.HandleFunc("GET /api/auth/me", a.handleMe)
	m.HandleFunc("POST /api/auth/password", a.handlePassword)

	// 系统
	m.HandleFunc("GET /api/system/status", a.handleSystemStatus)

	// 首启初始化向导
	m.HandleFunc("GET /api/setup/status", a.handleSetupStatus)
	m.HandleFunc("POST /api/setup/complete", a.handleSetupComplete)

	// 网络 / WiFi
	m.HandleFunc("GET /api/network/overview", a.handleNetOverview)
	m.HandleFunc("GET /api/network/wifi/status", a.handleWifiStatus)
	m.HandleFunc("GET /api/network/wifi/scan", a.handleWifiScan)
	m.HandleFunc("POST /api/network/wifi/connect", a.handleWifiConnect)
	m.HandleFunc("POST /api/network/mode", a.handleNetModeSet)
	m.HandleFunc("POST /api/network/confirm", a.handleNetConfirm)
	m.HandleFunc("POST /api/network/rollback", a.handleNetRollback)
	m.HandleFunc("PUT /api/network/extra", a.handleNetExtra)
	m.HandleFunc("PUT /api/network/mgmt-ip", a.handleNetMgmtIP)
	m.HandleFunc("PUT /api/network/dhcp", a.handleNetDHCP)

	// 蓝牙
	m.HandleFunc("GET /api/bluetooth/status", a.handleBTStatus)
	m.HandleFunc("POST /api/bluetooth/power", a.handleBTPower)
	m.HandleFunc("POST /api/bluetooth/scan", a.handleBTScan)
	m.HandleFunc("POST /api/bluetooth/pair", a.handleBTPair)
	m.HandleFunc("POST /api/bluetooth/connect", a.handleBTConnect)
	m.HandleFunc("POST /api/bluetooth/disconnect", a.handleBTDisconnect)
	m.HandleFunc("POST /api/bluetooth/remove", a.handleBTRemove)
	m.HandleFunc("GET /api/bluetooth/devices", a.handleBTDevices)

	// 固件升级（OTA）
	m.HandleFunc("GET /api/ota/status", a.handleOtaStatus)
	m.HandleFunc("GET /api/ota/upload-progress", a.handleOtaUploadProgress)
	m.HandleFunc("POST /api/ota/upload", a.handleOtaUpload)
	m.HandleFunc("POST /api/ota/flash", a.handleOtaFlash)
	m.HandleFunc("POST /api/ota/disarm", a.handleOtaDisarm)
	m.HandleFunc("DELETE /api/ota/firmware", a.handleOtaDeleteFirmware)

	// 共享管理（统一 Samba / WebDAV 用户、目录与权限）
	m.HandleFunc("GET /api/shares/status", a.handleSharesStatus)
	m.HandleFunc("PUT /api/shares/settings", a.handleSharesSettingsPut)
	m.HandleFunc("POST /api/shares/users", a.handleShareUserCreate)
	m.HandleFunc("PUT /api/shares/users/{username}", a.handleShareUserUpdate)
	m.HandleFunc("DELETE /api/shares/users/{username}", a.handleShareUserDelete)
	m.HandleFunc("POST /api/shares", a.handleShareCreate)
	m.HandleFunc("PUT /api/shares/{id}", a.handleShareUpdate)
	m.HandleFunc("DELETE /api/shares/{id}", a.handleShareDelete)

	// SSH 配置
	m.HandleFunc("GET /api/ssh/status", a.handleSSHStatus)
	m.HandleFunc("PUT /api/ssh/config", a.handleSSHConfigPut)
	m.HandleFunc("POST /api/ssh/authorized-keys", a.handleSSHKeyAdd)
	m.HandleFunc("DELETE /api/ssh/authorized-keys", a.handleSSHKeyRemove)
	m.HandleFunc("POST /api/ssh/service", a.handleSSHService)
	m.HandleFunc("POST /api/ssh/root-password", a.handleSSHRootPassword)

	// NatHub
	m.HandleFunc("GET /api/nathub", a.handleNathubGet)
	m.HandleFunc("PUT /api/nathub", a.handleNathubPut)
	m.HandleFunc("GET /api/nathub/status", a.handleNathubStatus)

	// 代理
	m.HandleFunc("GET /api/proxy/overview", a.handleProxyOverview)
	m.HandleFunc("POST /api/proxy/subscriptions", a.handleProxySubAdd)
	m.HandleFunc("POST /api/proxy/subscriptions/import", a.handleProxySubImport)
	m.HandleFunc("POST /api/proxy/subscriptions/{id}/refresh", a.handleProxySubRefresh)
	m.HandleFunc("DELETE /api/proxy/subscriptions/{id}", a.handleProxySubDelete)
	m.HandleFunc("GET /api/proxy/nodes", a.handleProxyNodes)
	m.HandleFunc("POST /api/proxy/nodes", a.handleProxyNodeAdd)
	m.HandleFunc("PUT /api/proxy/nodes/{id}", a.handleProxyNodeUpdate)
	m.HandleFunc("DELETE /api/proxy/nodes/{id}", a.handleProxyNodeDelete)
	m.HandleFunc("POST /api/proxy/nodes/{id}/activate", a.handleProxyActivate)
	m.HandleFunc("POST /api/proxy/speedtest", a.handleProxySpeedtest)
	m.HandleFunc("PUT /api/proxy/settings", a.handleProxySettings)
	m.HandleFunc("GET /api/proxy/rules", a.handleProxyRules)
	m.HandleFunc("POST /api/proxy/rules", a.handleProxyRuleAdd)
	m.HandleFunc("PUT /api/proxy/rules/{id}", a.handleProxyRuleUpdate)
	m.HandleFunc("DELETE /api/proxy/rules/{id}", a.handleProxyRuleDelete)
	m.HandleFunc("POST /api/proxy/generate", a.handleProxyGenerate)
	m.HandleFunc("POST /api/proxy/start", a.handleProxyStart)
	m.HandleFunc("POST /api/proxy/stop", a.handleProxyStop)
	m.HandleFunc("POST /api/proxy/restart", a.handleProxyRestart)

	// 站点
	m.HandleFunc("GET /api/site/pages", a.handleSitePages)
	m.HandleFunc("POST /api/site/pages", a.handleSitePageAdd)
	m.HandleFunc("PUT /api/site/pages/{id}", a.handleSitePageUpdate)
	m.HandleFunc("DELETE /api/site/pages/{id}", a.handleSitePageDelete)
	m.HandleFunc("GET /api/site/files", a.handleSiteFiles)
	m.HandleFunc("POST /api/site/files", a.handleSiteFileUpload)
	m.HandleFunc("DELETE /api/site/files/{name}", a.handleSiteFileDelete)
	m.HandleFunc("GET /api/site/overview", a.handleSiteOverview)

	// 音乐
	m.HandleFunc("GET /api/music/library", a.handleMusicLibrary)
	m.HandleFunc("POST /api/music/upload", a.handleMusicUpload)
	m.HandleFunc("GET /api/music/tracks/{id}/stream", a.handleMusicStream)
	m.HandleFunc("GET /api/music/playlists", a.handleMusicPlaylists)
	m.HandleFunc("POST /api/music/playlists", a.handleMusicPlaylistAdd)
	m.HandleFunc("PUT /api/music/playlists/{id}", a.handleMusicPlaylistUpdate)
	m.HandleFunc("DELETE /api/music/playlists/{id}", a.handleMusicPlaylistDelete)
	m.HandleFunc("GET /api/music/radios", a.handleMusicRadios)
	m.HandleFunc("POST /api/music/radios", a.handleMusicRadioAdd)
	m.HandleFunc("PUT /api/music/radios/{id}", a.handleMusicRadioUpdate)
	m.HandleFunc("DELETE /api/music/radios/{id}", a.handleMusicRadioDelete)
	m.HandleFunc("GET /api/music/radios/{id}/stream", a.handleMusicRadioStream)
	// 自建电台（管理 API，需登录）
	m.HandleFunc("GET /api/music/stations", a.handleStationsList)
	m.HandleFunc("POST /api/music/stations", a.handleStationCreate)
	m.HandleFunc("PUT /api/music/stations/{id}", a.handleStationUpdate)
	m.HandleFunc("DELETE /api/music/stations/{id}", a.handleStationDelete)
	m.HandleFunc("POST /api/music/stations/{id}/start", a.handleStationStart)
	m.HandleFunc("POST /api/music/stations/{id}/stop", a.handleStationStop)
	m.HandleFunc("GET /api/music/stations/{id}/status", a.handleStationStatus)
	m.HandleFunc("GET /api/music/stations/{id}/stream", a.handleStationStream)
	m.HandleFunc("GET /api/music/outputs", a.handleMusicOutputs)
	m.HandleFunc("PUT /api/music/outputs", a.handleMusicOutputsPut)
	m.HandleFunc("POST /api/music/local-play", a.handleMusicLocalPlay)
	m.HandleFunc("POST /api/music/local-stop", a.handleMusicLocalStop)
	m.HandleFunc("GET /api/music/local-status", a.handleMusicLocalStatus)

	// 未匹配的 API 路径兜底（JSON 404）；按方法注册避免与 GET / SPA 冲突
	for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH"} {
		m.HandleFunc(method+" /api/", a.handleAPINotFound)
	}

	// 公开站点页面与静态资源（无鉴权）
	// 注意：GET /site（无斜杠）是前端管理台路由，必须精确注册以免被 /site/ 子树
	// 的自动重定向劫持到公开站点首页。
	m.HandleFunc("GET /site", a.handleSPA)
	m.HandleFunc("GET /site/", a.handleSiteIndex)
	m.HandleFunc("GET /site/{slug}", a.handleSitePagePublic)
	m.HandleFunc("GET /site-files/{name}", a.handleSiteFilePublic)

	// firerouterIoT 整合后的 /iot 路由（在 SPA 兜底 GET / 之前注册）：
	//  - /iot/api 与 /iot/api/*：所有方法继续走受保护反向代理（面板会话校验 + SSO HMAC 注入；契约不变）；
	//  - /iot 与 /iot/（GET）：已登录 302 到面板 SPA /iot/devices，未登录 302 到 /login?redirect=%2Fiot%2Fdevices；
	//  - /iot/* 非 API GET（如 /iot/devices...）：已登录直接服务面板 SPA（firerouter 壳），未登录 302 到面板登录；
	//  - 非 GET 且非 API：JSON 405，不再透传 IoT 独立前端页面。
	for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		m.HandleFunc(method+" /iot/api", a.iotProxy.ServeHTTP)
		m.HandleFunc(method+" /iot/api/", a.iotProxy.ServeHTTP)
	}
	m.HandleFunc("GET /iot", a.handleIoTEntry)
	m.HandleFunc("GET /iot/{$}", a.handleIoTEntry)
	// 旧独立 IoT 前端静态资源已随 firerouterIoT 内嵌下线：这些精确路径（任意方法）
	// 一律返回 404 JSON，不落入泛匹配 SPA/登录重定向；/iot/api/* 与真实 SPA 路由不受影响。
	for _, method := range []string{"GET", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		for _, p := range []string{
			"/iot/manifest.webmanifest",
			"/iot/sw.js",
			"/iot/styles.css",
			"/iot/favicon.svg",
			"/iot/index.html",
			"/iot/js",
			"/iot/js/{$}",
			"/iot/js/{rest...}",
		} {
			m.HandleFunc(method+" "+p, a.handleIoTLegacyStaticGone)
		}
	}
	m.HandleFunc("GET /iot/{rest...}", a.handleIoTShell)
	for _, method := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS"} {
		m.HandleFunc(method+" /iot", a.handleIoTMethodNotAllowed)
		m.HandleFunc(method+" /iot/{rest...}", a.handleIoTMethodNotAllowed)
	}

	// 自建电台公开入口（无鉴权，供浏览器 <audio> / 外部播放器 / 公开播放页长期收听）
	m.HandleFunc("GET /radio/{id}/stream", a.handleStationStream)
	m.HandleFunc("GET /radio/{id}/stream.m3u", a.handleStationM3U)
	m.HandleFunc("GET /radio/{id}/status", a.handleStationStatusPublic)
	m.HandleFunc("GET /radio/{id}", a.handleStationPage)
	m.HandleFunc("GET /radio/{id}/{$}", a.handleStationPage)

	m.HandleFunc("GET /", a.handleSPA)
	m.HandleFunc("GET /assets/", a.handleStatic)
	m.HandleFunc("GET /manifest.webmanifest", a.handleStatic)
	m.HandleFunc("GET /sw.js", a.handleStatic)
	m.HandleFunc("GET /icons/", a.handleStatic)
}

var _ = http.MethodPost
