// firerouter-webdav 是 firerouter 统一文件共享的 WebDAV 服务。
//
// 它读取 root helper 写入的 /etc/firerouter/shares/config.json（与 Samba 共用同一批用户和
// 共享目录），监听 config.json 中 settings.webdav_port（默认 8081）。
// 环境变量 FIREROUTER_SHARES_CONFIG / FIREROUTER_WEBDAV_ADDR 仅用于本地测试排障。
package main

import (
	"context"
	"errors"
	"firerouter-panel/internal/envcompat"
	"log"
	"net"
	"net/http"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"firerouter-panel/internal/sharecfg"
	"firerouter-panel/internal/sharedav"
)

func configPath() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_SHARES_CONFIG")); v != "" {
		return v
	}
	return sharecfg.ConfigPath
}

func listenAddr(cfgPath string) string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_WEBDAV_ADDR")); v != "" {
		return v
	}
	port := sharecfg.DefaultWebDAVPort
	if cfg, exists, err := sharecfg.LoadConfigFile(cfgPath); err == nil && exists && cfg.Settings.WebDAVPort >= 1 && cfg.Settings.WebDAVPort <= 65535 {
		port = cfg.Settings.WebDAVPort
	} else if err != nil {
		log.Printf("WARN: 读取共享配置失败，使用默认端口 %d: %v", port, err)
	}
	return ":" + strconv.Itoa(port)
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("firerouter-webdav: ")
	cfgPath := configPath()
	addr := listenAddr(cfgPath)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	srv := &http.Server{
		Handler:           sharedav.New(cfgPath),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	log.Printf("listening on %s (config=%s)", addr, cfgPath)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("serve: %v", err)
	}
}
