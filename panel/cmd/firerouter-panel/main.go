package main

import (
	"firerouter-panel/internal/envcompat"
	"log"
	"net/http"
	"strings"

	"firerouter-panel/internal/app"
	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

var version = "dev"

func main() {
	addr := strings.TrimSpace(envcompat.Get("FIREROUTER_ADDR"))
	if addr == "" {
		addr = "0.0.0.0:80"
	}
	dataDir := envcompat.Get("FIREROUTER_DATA_DIR")
	if dataDir == "" {
		dataDir = "/var/lib/firerouter/panel"
	}
	ver := envcompat.Get("FIREROUTER_VERSION")
	if ver == "" {
		ver = version
	}
	usbDirs := []string{}
	if v := envcompat.Get("FIREROUTER_USB_DIRS"); v != "" {
		for _, d := range strings.Split(v, ",") {
			if d = strings.TrimSpace(d); d != "" {
				usbDirs = append(usbDirs, d)
			}
		}
	}

	st, err := store.New(dataDir)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}

	// 首次初始化管理员密码
	needsInit := false
	st.View(func(d *store.Data) {
		needsInit = d.AdminPasswordHash == ""
	})
	if needsInit {
		pw := envcompat.Get("FIREROUTER_ADMIN_PASSWORD")
		if pw == "" {
			pw = "firerouter-admin"
		}
		salt := store.NewSalt()
		_ = st.Update(func(data *store.Data) {
			data.AdminSalt = salt
			data.AdminPasswordHash = store.HashPassword(pw, salt)
		})
	}

	hc := helperclient.New(helperclient.FromEnv())
	a := app.New(app.Config{Store: st, Helper: hc, Version: ver, USBDirs: usbDirs})

	log.Printf("firerouter-panel %s listening on %s (data=%s)", ver, addr, dataDir)
	srv := &http.Server{
		Addr:    addr,
		Handler: a.Handler(),
		// WriteTimeout 保持 0（不限制）：/iot/api/events/stream 等 SSE 长连接
		// 由反向代理逐事件 flush，不能被面板写超时截断。
		WriteTimeout: 0,
	}
	if err := srv.ListenAndServe(); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
