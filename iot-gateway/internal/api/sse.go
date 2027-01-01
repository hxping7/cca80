package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"firerouter-iot/internal/bus"
)

// handleSSE streams bus events as Server-Sent Events.
//
// Event name = bus.EventType; data = event fields with bus.Event.Data flattened
// to the top level (plus a nested "data" copy).
func (s *Server) handleSSE(w http.ResponseWriter, r *http.Request, sess *sessionInfo) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "sse_unsupported", "当前服务器不支持流式响应", nil)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	sub := s.deps.Bus.Subscribe(128)
	defer sub.Close()

	hello, _ := json.Marshal(map[string]any{"ts": time.Now().UnixMilli(), "version": s.deps.Version})
	fmt.Fprintf(w, "event: hello\ndata: %s\n\n", hello)
	fl.Flush()

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		case ev, open := <-sub.C:
			if !open {
				return
			}
			payload := ssePayload(ev)
			raw, err := json.Marshal(payload)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, raw); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

// ssePayload builds the JSON data object for an event. bus.Event.Data keys are
// flattened to the top level so the shapes documented in CONTRACT §3.7 hold
// (e.g. telemetry.unit, availability.online, rule_triggered.rule_id ...).
func ssePayload(ev bus.Event) map[string]any {
	m := map[string]any{
		"type": string(ev.Type),
		"ts":   ev.TS,
	}
	for k, v := range ev.Data {
		switch k {
		case "type", "ts":
			continue
		default:
			m[k] = v
		}
	}
	if ev.DeviceID != "" {
		m["device_id"] = ev.DeviceID
	}
	if ev.Key != "" {
		m["key"] = ev.Key
	}
	if ev.Value != nil {
		m["value"] = ev.Value
	}
	if ev.Source != "" {
		m["source"] = ev.Source
	}
	if len(ev.Data) > 0 {
		m["data"] = ev.Data
	}
	return m
}
