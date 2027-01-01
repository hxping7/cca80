// Command firerouter-iot is the CC-A80 self-hosted IoT gateway: an embedded MQTT
// broker, BLE adapter, device registry, rule engine and web console in one
// CGO-free static binary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"firerouter-iot/internal/envcompat"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/api"
	"firerouter-iot/internal/ble"
	"firerouter-iot/internal/boardprofile"
	"firerouter-iot/internal/buildinfo"
	"firerouter-iot/internal/bus"
	"firerouter-iot/internal/config"
	"firerouter-iot/internal/model"
	"firerouter-iot/internal/mqttbroker"
	"firerouter-iot/internal/notify"
	"firerouter-iot/internal/registry"
	"firerouter-iot/internal/rules"
	"firerouter-iot/internal/store"
	"firerouter-iot/web"
)

func main() {
	var (
		cfgPath   = flag.String("config", defaultConfigPath(), "path to bootstrap config JSON")
		showVer   = flag.Bool("version", false, "print version and exit")
		resetPass = flag.String("reset-password", "", "reset the admin password to the given value and exit")
		initAdmin = flag.Bool("init-admin", false, "create the first admin account (uses FIREROUTER_IOT_ADMIN_PASSWORD or a generated password file) and exit")
		checkOnly = flag.Bool("check-config", false, "load config, print the effective bootstrap config and exit")
	)
	flag.Parse()

	if *showVer {
		fmt.Printf("firerouter-iot %s (commit %s, built %s, board %s)\n", buildinfo.Version, buildinfo.Commit, buildinfo.BuildTime, boardprofile.Builtin().ID)
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(2)
	}
	if *checkOnly {
		raw, _ := json.MarshalIndent(cfg, "", "  ")
		fmt.Println(string(raw))
		return
	}

	logger := newLogger(cfg.LogLevel)
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		logger.Error("cannot create data dir", "dir", cfg.DataDir, "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath, logger)
	if err != nil {
		logger.Error("cannot open database", "path", cfg.DBPath, "err", err)
		os.Exit(1)
	}
	defer st.Close()

	// First-start admin bootstrap.
	initialPW, created, err := st.EnsureAdmin(cfg.DataDir, envcompat.Get("FIREROUTER_IOT_ADMIN_PASSWORD"))
	if err != nil {
		logger.Error("admin bootstrap failed", "err", err)
		os.Exit(1)
	}
	if *initAdmin {
		if created {
			if initialPW != "" {
				fmt.Printf("init-admin: created admin, generated password written to %s\n", filepath.Join(cfg.DataDir, "initial-admin-password.txt"))
			} else {
				fmt.Println("init-admin: created admin from FIREROUTER_IOT_ADMIN_PASSWORD")
			}
		} else {
			fmt.Println("init-admin: admin already exists; left unchanged")
		}
		return
	}
	if *resetPass != "" {
		if len(*resetPass) < 8 {
			fmt.Fprintln(os.Stderr, "reset-password: new password must be at least 8 characters")
			os.Exit(2)
		}
		if err := st.SetPassword("admin", *resetPass, false); err != nil {
			fmt.Fprintf(os.Stderr, "reset password failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("admin password reset OK")
		return
	}
	if created {
		if initialPW != "" {
			logger.Info("first start: generated initial admin password", "user", "admin", "file", filepath.Join(cfg.DataDir, "initial-admin-password.txt"), "must_change", true)
		} else {
			logger.Info("first start: admin account created from FIREROUTER_IOT_ADMIN_PASSWORD", "user", "admin", "must_change", false)
		}
	}

	if err := run(cfg, st, logger); err != nil {
		logger.Error("gateway exited with error", "err", err)
		os.Exit(1)
	}
	_ = st.Close()
}

func defaultConfigPath() string {
	if v := strings.TrimSpace(envcompat.Get("FIREROUTER_IOT_CONFIG")); v != "" {
		return v
	}
	return "/etc/firerouter/iot/config.json"
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	h := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lv})
	return slog.New(h)
}

func run(cfg *config.Config, st *store.Store, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	curSettings, err := st.GetSettings()
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	// First start: seed runtime settings from the bootstrap config (so the
	// configured MQTT bind/port is what the console shows and what is used).
	var savedSettings map[string]any
	if hasSaved, _ := st.GetJSON("settings", &savedSettings); !hasSaved {
		curSettings.MQTT.Bind = cfg.MQTTBind
		curSettings.MQTT.Port = cfg.MQTTPort
		curSettings.BLE.ScanDurationSec = cfg.BLE.ScanDurationSec
		curSettings.BLE.PeriodicScan = cfg.BLE.PeriodicScan
		curSettings.BLE.ScanIntervalSec = cfg.BLE.ScanIntervalSec
		curSettings.BLE.OnlineTimeoutSec = cfg.BLE.OnlineTimeoutSec
		curSettings.BLE.Enabled = cfg.BLE.Enabled
		if err := st.SaveSettings(curSettings); err != nil {
			return fmt.Errorf("seed settings: %w", err)
		}
	}

	b := bus.New()
	sm := &settingsManager{st: st, current: curSettings, logger: logger}

	reg := registry.New(st, b, sm.Current, logger)
	reg.SetAuditHook(func(username, action, target, detail string) {
		_ = st.AppendAudit(&model.AuditLog{Username: username, Action: action, Target: target, Detail: detail, IP: "internal", TS: time.Now().UnixMilli()})
	})

	// ---- MQTT broker + adapter ----
	mqttSvc := mqttbroker.New(
		mqttbroker.Config{Bind: curSettings.MQTT.Bind, Port: curSettings.MQTT.Port, Enabled: curSettings.MQTT.Enabled},
		func(username, password string) (mqttbroker.AuthInfo, bool) {
			if username == "" {
				return mqttbroker.AuthInfo{}, false
			}
			u, ok := st.VerifyMQTTUser(username, password)
			if !ok {
				return mqttbroker.AuthInfo{}, false
			}
			addr := u.DeviceID
			if u.DeviceID != "" {
				if d, ok := reg.Get(u.DeviceID); ok && d.Address != "" {
					addr = d.Address
				}
			}
			return mqttbroker.AuthInfo{Username: u.Username, Role: u.Role, DeviceID: u.DeviceID, DeviceAddress: addr, Topics: u.Topics}, true
		},
		reg.Ingest,
		func(ev bus.Event) { b.Publish(ev) },
		logger.With("component", "mqtt"),
	)

	// ---- BLE adapter ----
	bleCfg := ble.Config{
		Enabled:            curSettings.BLE.Enabled,
		Fake:               cfg.BLE.Fake,
		HCI:                cfg.BLE.HCI,
		HelperPath:         cfg.BLE.HelperPath,
		SudoPath:           cfg.BLE.SudoPath,
		ScanDurationSec:    curSettings.BLE.ScanDurationSec,
		PeriodicScan:       curSettings.BLE.PeriodicScan,
		ScanIntervalSec:    curSettings.BLE.ScanIntervalSec,
		OnlineTimeoutSec:   curSettings.BLE.OnlineTimeoutSec,
		RecoverCooldownSec: cfg.BLE.RecoverCooldownSec,
	}
	bleAdapter := ble.New(bleCfg, reg.Ingest, logger.With("component", "ble"))
	bleAdapter.SetEventPublisher(func(ev bus.Event) { b.Publish(ev) })

	sm.mqtt = mqttSvc
	sm.ble = bleAdapter

	reg.RegisterAdapter(mqttSvc)
	reg.RegisterAdapter(bleAdapter)

	if err := reg.Load(); err != nil {
		return fmt.Errorf("load devices: %w", err)
	}

	// ---- notifier + rules ----
	notifier := notify.New(func() model.NotifySettings { return sm.Current().Notify }, logger.With("component", "notify"))
	rulesEngine := rules.New(b, st, registryCtl{reg}, notifier, logger.With("component", "rules"))

	// ---- API ----
	apiDeps := api.Deps{
		Config:        cfg,
		Store:         st,
		Bus:           b,
		Registry:      reg,
		Rules:         rulesEngine,
		Notifier:      notifier,
		MQTT:          mqttBackend{svc: mqttSvc},
		BLE:           &bleBackend{a: bleAdapter},
		Settings:      sm,
		ClassifyError: classifyError,
		StartTime:     time.Now(),
		Version:       buildinfo.Version,
		Commit:        buildinfo.Commit,
		BuildTime:     buildinfo.BuildTime,
		Logger:        logger.With("component", "api"),
		SSOKeyFile:    cfg.SSOKeyFile,
	}
	apiSrv := api.New(apiDeps, web.Static())

	// ---- start background components ----
	reg.Start(ctx)
	if err := rulesEngine.Start(ctx); err != nil {
		logger.Warn("rules engine start failed", "err", err)
	}
	if err := mqttSvc.Start(ctx); err != nil {
		logger.Error("mqtt broker failed to start", "err", err)
	}
	if err := bleAdapter.Start(ctx); err != nil {
		logger.Warn("ble adapter start reported error", "err", err)
	}
	st.StartMaintenance(ctx, 5*time.Minute, sm.Current)

	// ---- HTTP server ----
	addr := net.JoinHostPort(cfg.HTTPBind, strconv.Itoa(cfg.HTTPPort))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		stop()
		return fmt.Errorf("listen http %s: %w", addr, err)
	}
	httpSrv := &http.Server{
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout must stay 0: SSE streams are long-lived.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	bleSt := bleAdapter.Status()
	logger.Info("firerouter-iot gateway started",
		"version", buildinfo.Version, "commit", buildinfo.Commit,
		"http", "http://"+ln.Addr().String(), "mount", api.MountPrefix+"/", "mqtt", fmt.Sprintf("%s:%d", curSettings.MQTT.Bind, curSettings.MQTT.Port),
		"data_dir", cfg.DataDir, "devices", len(reg.List()),
		"ble_available", bleSt.Available, "ble_state", bleSt.State)

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil {
			logger.Error("http server error", "err", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	rulesEngine.Stop()
	_ = mqttSvc.Stop(shutdownCtx)
	_ = bleAdapter.Stop(shutdownCtx)
	reg.Stop()
	b.Close()
	logger.Info("firerouter-iot gateway stopped")
	return nil
}

// registryCtl adapts registry.Registry to model.DeviceController for the rules engine.
type registryCtl struct{ r *registry.Registry }

func (c registryCtl) ExecuteCommand(ctx context.Context, deviceID, command string, params map[string]any, source string) (*model.CommandResult, error) {
	return c.r.ExecuteCommand(ctx, deviceID, command, params, source)
}
func (c registryCtl) GetDevice(deviceID string) (*model.Device, bool) { return c.r.Get(deviceID) }
func (c registryCtl) ListDevices() []*model.Device                    { return c.r.List() }

// ---------- API backend adapters ----------

type mqttBackend struct{ svc *mqttbroker.Service }

func (m mqttBackend) StatusJSON() any { return m.svc.Status() }

func (m mqttBackend) Summary() map[string]any {
	s := m.svc.Status()
	return map[string]any{
		"enabled": s.Enabled, "running": s.Running, "bind": s.Bind, "port": s.Port,
		"clients": s.Stats.Clients, "subscriptions": s.Stats.Subscriptions,
		"msgs_received": s.Stats.MsgsReceived, "msgs_sent": s.Stats.MsgsSent, "msgs_dropped": s.Stats.MsgsDropped,
		"error": s.Error,
	}
}

func (m mqttBackend) Reconfigure(ctx context.Context, enabled bool, bind string, port int) error {
	return m.svc.Reconfigure(ctx, mqttbroker.Config{Bind: bind, Port: port, Enabled: enabled})
}

// ApplyUserChange pushes account updates (role/device/topics/enabled) to
// online connections so the new ACL takes effect immediately.
func (m mqttBackend) ApplyUserChange(u model.MQTTUser, deviceAddress string) int {
	return m.svc.ApplyUserChange(u, deviceAddress)
}

type bleBackend struct{ a *ble.Adapter }

func (bb *bleBackend) StatusJSON() any { return bb.a.Status() }

func (bb *bleBackend) Summary() map[string]any {
	s := bb.a.Status()
	return map[string]any{
		"enabled": s.Enabled, "available": s.Available, "state": s.State,
		"controller": s.Controller.HCI, "error": s.Error, "reason_code": s.ReasonCode,
		"discovered_count": s.DiscoveredCount,
	}
}

func (bb *bleBackend) Available() (bool, string, string) {
	s := bb.a.Status()
	return s.Available, s.ReasonCode, s.Error
}

func (bb *bleBackend) Recover(ctx context.Context) (any, error) { return bb.a.Recover(ctx) }

func (bb *bleBackend) StartScan(ctx context.Context, duration time.Duration) error {
	return bb.a.StartScan(duration)
}

func (bb *bleBackend) StopScan() error { return bb.a.StopScan() }

func (bb *bleBackend) ScanJSON() any {
	s := bb.a.Status()
	results := bb.a.ScanResults()
	if results == nil {
		results = []ble.ScanResult{}
	}
	return map[string]any{
		"scanning": s.Scan.Scanning, "started_at": s.Scan.StartedAt, "duration_sec": s.Scan.DurationSec,
		"remaining_sec": s.Scan.RemainingSec, "auto": s.Scan.Auto, "results": results,
	}
}

func (bb *bleBackend) ReadGATT(ctx context.Context, address string) (any, error) {
	return bb.a.ReadGATT(ctx, address)
}

// classifyError maps adapter/package errors to HTTP errors.
func classifyError(err error) *api.ServiceError {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, mqttbroker.ErrUnsupportedCommand), errors.Is(err, ble.ErrUnsupportedCommand):
		return api.Errf(http.StatusBadRequest, "unsupported_command", "不支持的命令: %v", err)
	case errors.Is(err, mqttbroker.ErrInvalidParams), errors.Is(err, ble.ErrInvalidParams):
		return api.Errf(http.StatusBadRequest, "invalid_params", "命令参数不合法: %v", err)
	case errors.Is(err, ble.ErrRecoverCooldown):
		return api.Errf(http.StatusTooManyRequests, "recover_rate_limited", "恢复操作过于频繁，请稍后再试")
	}
	if ue, ok := adapter.IsUnavailable(err); ok {
		return api.Errf(http.StatusConflict, ue.Protocol+"_unavailable", "%s", ue.Error()).WithDetails(map[string]any{"reason_code": ue.Reason, "detail": ue.Detail})
	}
	return nil
}
