package main

import (
	"log"
	"net/http"
	"os"
	"strings"

	"cca80-panel/internal/app"
	"cca80-panel/internal/helperclient"
	"cca80-panel/internal/store"
)

var version = "dev"

func main() {
	addr := strings.TrimSpace(os.Getenv("CCA80_ADDR"))
	if addr == "" {
		addr = "0.0.0.0:80"
	}
	dataDir := os.Getenv("CCA80_DATA_DIR")
	if dataDir == "" {
		dataDir = "/var/lib/cca80-panel"
	}
	ver := os.Getenv("CCA80_VERSION")
	if ver == "" {
		ver = version
	}
	usbDirs := []string{}
	if v := os.Getenv("CCA80_USB_DIRS"); v != "" {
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
		pw := os.Getenv("CCA80_ADMIN_PASSWORD")
		if pw == "" {
			pw = "cca80-admin"
		}
		salt := store.NewSalt()
		_ = st.Update(func(data *store.Data) {
			data.AdminSalt = salt
			data.AdminPasswordHash = store.HashPassword(pw, salt)
		})
	}

	hc := helperclient.New(helperclient.FromEnv())
	a := app.New(app.Config{Store: st, Helper: hc, Version: ver, USBDirs: usbDirs})

	log.Printf("cca80-panel %s listening on %s (data=%s)", ver, addr, dataDir)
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
