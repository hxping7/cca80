package api

import (
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"firerouter-iot/internal/model"
	"firerouter-iot/internal/sysinfo"
)

func (s *Server) handleSystemStatus(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	cfg := s.deps.Config
	snap := sysinfo.Collect(cfg.DataDir)
	dbBytes, walBytes := s.deps.Store.FileSizes()
	dataDirBytes := dirSize(cfg.DataDir)
	counts := s.deps.Store.Counts()
	devices := s.deps.Registry.List()
	online := 0
	for _, d := range devices {
		if d.Online {
			online++
		}
	}
	counts.Devices = len(devices)

	ingested, dropped, buffered := s.deps.Registry.Stats()
	subs, published, busDropped, lastEvent := s.deps.Bus.Stats()

	bleDiscovered := 0
	if s.deps.BLE != nil {
		if m := jsonToMap(s.deps.BLE.StatusJSON()); m != nil {
			bleDiscovered = anyToInt(m["discovered_count"])
		}
	}

	var mqtt any = map[string]any{"enabled": false, "running": false}
	if s.deps.MQTT != nil {
		mqtt = s.deps.MQTT.Summary()
	}
	var ble any = map[string]any{"available": false, "state": "disabled", "controller": "", "error": ""}
	if s.deps.BLE != nil {
		ble = s.deps.BLE.Summary()
	}

	services := map[string]string{}
	services = sysinfo.Services("relayd", "firerouter-panel", "bluetooth", "systemd-networkd")

	writeJSON(w, http.StatusOK, map[string]any{
		"version":     s.deps.Version,
		"commit":      s.deps.Commit,
		"build_time":  s.deps.BuildTime,
		"started_at":  s.startedAt.UnixMilli(),
		"uptime_sec":  int64(time.Since(s.startedAt).Seconds()),
		"go_version":  runtime.Version(),
		"os":          runtime.GOOS,
		"arch":        runtime.GOARCH,
		"cpus":        snap.CPUs,
		"hostname":    snap.Hostname,
		"kernel":      snap.Kernel,
		"mem":         snap.Mem,
		"load":        snap.Load,
		"cpu_temp_c":  snap.CPUTempC,
		"rss_mb":      snap.RSSMB,
		"rss_peak_mb": snap.RSSPeakMB,
		"heap_mb":     snap.HeapMB,
		"sys_mb":      snap.SysMB,
		"goroutines":  snap.Goroutines,
		"num_gc":      snap.NumGC,
		"disk":        snap.Disk,
		"data_dir":    cfg.DataDir,
		"data_dir_mb": round2(float64(dataDirBytes) / (1024 * 1024)),
		"db_mb":       round2(float64(dbBytes) / (1024 * 1024)),
		"wal_mb":      round2(float64(walBytes) / (1024 * 1024)),
		"counts": map[string]any{
			"devices": counts.Devices, "online": online,
			"rules": counts.Rules, "enabled_rules": counts.EnabledRules,
			"mqtt_users": counts.MQTTUsers, "ble_devices": bleDiscovered,
			"telemetry_rows": counts.TelemetryRows, "events": counts.Events,
			"rule_logs": counts.RuleLogs, "audit_logs": counts.AuditLogs,
		},
		"ingest":   map[string]any{"ingested": ingested, "unknown_dropped": dropped, "telemetry_buffered": buffered},
		"bus":      map[string]any{"subscribers": subs, "published": published, "dropped": busDropped, "last_event": lastEvent},
		"mqtt":     mqtt,
		"ble":      ble,
		"services": services,
	})
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	items, err := s.deps.Store.ListAudit(limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", err.Error(), nil)
		return
	}
	if items == nil {
		items = []model.AuditLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.Settings == nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "settings manager unavailable", nil)
		return
	}
	writeJSON(w, http.StatusOK, s.deps.Settings.Current())
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	if s.deps.Settings == nil {
		writeErr(w, http.StatusInternalServerError, "internal_error", "settings manager unavailable", nil)
		return
	}
	var patch map[string]any
	if !decodeJSON(w, r, &patch) {
		return
	}
	if patch == nil {
		writeErr(w, http.StatusBadRequest, "invalid_settings", "请求体必须是 JSON 对象", nil)
		return
	}
	st, mqttRestarted, err := s.deps.Settings.Apply(patch)
	if err != nil {
		var se *ServiceError
		if errors.As(err, &se) {
			writeErr(w, se.Status, se.Code, se.Message, se.Details)
			return
		}
		writeErr(w, http.StatusBadRequest, "invalid_settings", err.Error(), nil)
		return
	}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	s.audit(r, sess.Username, "settings_update", strings.Join(keys, ","), "mqtt_restarted="+boolStr(mqttRestarted))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": st, "mqtt_restarted": mqttRestarted})
}

func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	var req struct {
		Channel string `json:"channel"`
		Title   string `json:"title"`
		Message string `json:"message"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Title) == "" {
		req.Title = "firerouterIoT 测试通知"
	}
	if strings.TrimSpace(req.Message) == "" {
		req.Message = "这是一条来自 firerouterIoT 的测试通知"
	}
	if s.deps.Notifier == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "results": []any{}, "message": "通知模块未初始化"})
		return
	}
	results, err := s.deps.Notifier.Test(r.Context(), req.Channel, req.Title, req.Message)
	if results == nil {
		results = []model.NotifyResult{}
	}
	ok := err == nil && len(results) > 0
	for _, res := range results {
		if !res.OK {
			ok = false
		}
	}
	out := map[string]any{"ok": ok, "results": results}
	if err != nil {
		out["message"] = err.Error()
	}
	writeJSON(w, http.StatusOK, out)
}
