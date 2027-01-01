// Package mqttbroker embeds the mochi-mqtt broker and normalises MQTT device
// traffic into adapter.Inbound messages (docs/CONTRACT.md §4).
package mqttbroker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
)

// maxInboundPayloadBytes bounds JSON payloads accepted from MQTT devices.
const maxInboundPayloadBytes = 64 * 1024

// Style constants inferred from topic layout (adapter.Inbound.Style).
const (
	StyleCCA80   = "cca80"
	StyleTasmota = "tasmota"
	StyleESPHome = "esphome"
)

// inferStyle determines the device style from the topic name. The gateway
// parses purely from the topic; it does not ask the registry which style a
// registered device uses.
func inferStyle(topic string) string {
	switch {
	case strings.HasPrefix(topic, "tele/") || strings.HasPrefix(topic, "stat/") || strings.HasPrefix(topic, "cmnd/"):
		return StyleTasmota
	case strings.HasPrefix(topic, "cca80/"):
		return StyleCCA80
	default:
		return StyleESPHome
	}
}

// ParseInbound converts one raw MQTT publish into zero or more normalised
// Inbound messages. Malformed JSON or unrecognised topics are logged by the
// caller and dropped; this function never panics on bad input.
func ParseInbound(topic string, payload []byte) []adapter.Inbound {
	// Malformed topics (empty, leading/trailing slash, empty segments, overly
	// long) are dropped instead of being silently collapsed by splitTopic.
	if topic == "" || len(topic) > maxTopicLen || strings.HasPrefix(topic, "/") ||
		strings.HasSuffix(topic, "/") || strings.Contains(topic, "//") {
		return nil
	}
	now := time.Now().UnixMilli()
	style := inferStyle(topic)
	switch style {
	case StyleCCA80:
		return parseCCA80(topic, payload, now)
	case StyleTasmota:
		return parseTasmota(topic, payload, now)
	default:
		return parseESPHome(topic, payload, now)
	}
}

// ---------- shared helpers ----------

// splitTopic splits a topic into non-empty segments.
func splitTopic(topic string) []string {
	parts := strings.Split(topic, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// scalarValue parses a scalar payload into float64 / bool / string.
func scalarValue(text string) any {
	text = strings.TrimSpace(text)
	if v, err := strconv.ParseFloat(text, 64); err == nil {
		return v
	}
	switch strings.ToLower(text) {
	case "true", "on", "online", "1":
		return true
	case "false", "off", "offline", "0":
		return false
	}
	return text
}

// unwrapValue extracts {value, unit} objects; returns value, unit, whether
// the payload was a wrapped value object.
func unwrapValue(v any) (any, string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return v, "", false
	}
	if raw, ok := m["value"]; ok {
		unit, _ := m["unit"].(string)
		return raw, unit, true
	}
	return v, "", false
}

// parseJSON decodes a JSON object payload into a generic map. It rejects
// oversized payloads, non-object roots (including JSON null) and trailing data
// after the first object.
func parseJSON(payload []byte) (map[string]any, error) {
	if len(payload) > maxInboundPayloadBytes {
		return nil, errors.New("json payload too large")
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, errors.New("json payload is not an object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing data after json object")
	}
	return m, nil
}

// normalizeNumber converts json.Number into float64.
func normalizeAny(v any) any {
	switch n := v.(type) {
	case json.Number:
		if f, err := n.Float64(); err == nil {
			return f
		}
		return n.String()
	case map[string]any:
		for k, x := range n {
			n[k] = normalizeAny(x)
		}
		return n
	case []any:
		for i, x := range n {
			n[i] = normalizeAny(x)
		}
		return n
	}
	return v
}

// availabilityInbound builds an availability Inbound.
func availabilityInbound(addr, style string, online bool, ts int64) adapter.Inbound {
	on := online
	return adapter.Inbound{
		Protocol:     "mqtt",
		Address:      addr,
		Style:        style,
		Kind:         adapter.KindAvailability,
		Online:       &on,
		AutoRegister: true,
		TS:           ts,
	}
}

// availabilityFromPayload interprets online/offline / 1/0 / Online/Offline text.
func availabilityFromPayload(payload []byte) (*bool, bool) {
	text := strings.TrimSpace(strings.ToLower(string(payload)))
	switch text {
	case "online", "on", "true", "1", "online;":
		b := true
		return &b, true
	case "offline", "off", "false", "0", "offline;":
		b := false
		return &b, true
	}
	return nil, false
}

// ---------- cca80 style ----------

func parseCCA80(topic string, payload []byte, ts int64) []adapter.Inbound {
	parts := splitTopic(topic)
	// cca80/<addr>/<kind>[/<rest>]
	if len(parts) < 3 || parts[0] != "cca80" {
		return nil
	}
	addr := parts[1]
	if addr == "gateway" {
		return nil // internal gateway namespace, never ingested.
	}
	kind := parts[2]
	rest := parts[3:]

	base := adapter.Inbound{Protocol: "mqtt", Address: addr, Style: StyleCCA80, TS: ts, AutoRegister: true}

	switch kind {
	case "availability", "status":
		on, ok := availabilityFromPayload(payload)
		if !ok {
			return nil
		}
		in := base
		in.Kind = adapter.KindAvailability
		in.Online = on
		return []adapter.Inbound{in}

	case "meta":
		m, err := parseJSON(payload)
		if err != nil {
			return nil
		}
		m = normalizeAny(m).(map[string]any)
		in := base
		in.Kind = adapter.KindMeta
		in.Data = m
		if name, _ := m["name"].(string); name != "" {
			in.Name = name
			in.DefaultName = name
		}
		if caps, ok := m["capabilities"].([]any); ok {
			in.DefaultCaps = decodeCaps(caps)
		}
		return []adapter.Inbound{in}

	case "telemetry":
		if len(rest) == 0 {
			return parseTelemetryObject(base, payload)
		}
		// cca80/<addr>/telemetry/<key>
		key := strings.Join(rest, "/")
		if key == "" || len(key) > maxSegmentLen {
			return nil
		}
		in := base
		in.Kind = adapter.KindTelemetry
		in.Key = key
		in.Value = scalarValue(string(payload))
		return []adapter.Inbound{in}

	case "state":
		return parseTelemetryObject(base, payload)

	case "event":
		m, err := parseJSON(payload)
		if err != nil {
			return nil
		}
		m = normalizeAny(m).(map[string]any)
		in := base
		in.Kind = adapter.KindEvent
		if len(rest) > 0 {
			in.Name = strings.Join(rest, "/")
		} else if name, _ := m["name"].(string); name != "" {
			in.Name = name
		}
		if data, ok := m["data"].(map[string]any); ok {
			in.Data = data
		} else {
			in.Data = m
		}
		return []adapter.Inbound{in}

	case "result":
		m, err := parseJSON(payload)
		if err != nil {
			return nil
		}
		m = normalizeAny(m).(map[string]any)
		in := base
		in.Kind = adapter.KindCommandResult
		in.Data = m
		return []adapter.Inbound{in}
	}
	return nil
}

// parseTelemetryObject splits a JSON object payload into per-key telemetry Inbounds.
func parseTelemetryObject(base adapter.Inbound, payload []byte) []adapter.Inbound {
	m, err := parseJSON(payload)
	if err != nil {
		return nil
	}
	m = normalizeAny(m).(map[string]any)
	out := make([]adapter.Inbound, 0, len(m))
	for key, raw := range m {
		if key == "" || len(key) > maxSegmentLen {
			continue
		}
		value, unit, wrapped := unwrapValue(raw)
		in := base
		in.Kind = adapter.KindTelemetry
		in.Key = key
		in.Value = value
		if unit != "" {
			in.Unit = unit
		}
		_ = wrapped
		out = append(out, in)
	}
	return out
}

func decodeCaps(raw []any) []model.Capability {
	caps := make([]model.Capability, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		c := model.Capability{
			Key:     strval(m["key"]),
			Kind:    strval(m["kind"]),
			Unit:    strval(m["unit"]),
			Command: strval(m["command"]),
			Label:   strval(m["label"]),
		}
		if b, ok := m["writable"].(bool); ok {
			c.Writable = b
		}
		if opts, ok := m["options"].([]any); ok {
			for _, o := range opts {
				c.Options = append(c.Options, strval(o))
			}
		}
		caps = append(caps, c)
	}
	return caps
}

func strval(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", v)
	}
}

// ---------- tasmota style ----------

// tasmotaKeyMap normalises flat Tasmota keys.
var tasmotaKeyMap = map[string]string{
	"TEMP":    "temperature",
	"HUM":     "humidity",
	"RSSI":    "rssi",
	"POWER":   "power",
	"VOLTAGE": "voltage",
	"CURRENT": "current",
	"POWER_W": "power_w",
	"ENERGY":  "energy",
}

func tasmotaFlatKey(path string) string {
	parts := strings.Split(path, ".")
	last := parts[len(parts)-1]
	if len(parts) >= 2 && strings.ToUpper(parts[0]) == "ENERGY" {
		switch strings.ToUpper(last) {
		case "POWER":
			return "power_w"
		case "VOLTAGE":
			return "voltage"
		case "CURRENT":
			return "current"
		}
	}
	if mapped, ok := tasmotaKeyMap[strings.ToUpper(last)]; ok {
		return mapped
	}
	// POWER1, POWER2 ... → power
	if strings.HasPrefix(strings.ToUpper(last), "POWER") {
		return "power"
	}
	return strings.ToLower(last)
}

// flattenTasmota flattens a nested JSON object into dotted path -> scalar.
func flattenTasmota(m map[string]any, prefix string, out map[string]any) {
	for k, v := range m {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		switch t := v.(type) {
		case map[string]any:
			flattenTasmota(t, path, out)
		default:
			out[path] = normalizeAny(v)
		}
	}
}

func parseTasmota(topic string, payload []byte, ts int64) []adapter.Inbound {
	parts := splitTopic(topic)
	// tele/<addr>/STATE|SENSOR|LWT ; stat/<addr>/RESULT
	if len(parts) < 3 {
		return nil
	}
	prefix, addr, kind := parts[0], parts[1], strings.ToUpper(parts[2])
	base := adapter.Inbound{Protocol: "mqtt", Address: addr, Style: StyleTasmota, TS: ts, AutoRegister: true}

	switch prefix {
	case "tele":
		if kind == "LWT" {
			on, ok := availabilityFromPayload(payload)
			if !ok {
				// Tasmota publishes "Online" / "Offline".
				t := strings.ToLower(strings.TrimSpace(string(payload)))
				switch t {
				case "online":
					b := true
					on, ok = &b, true
				case "offline":
					b := false
					on, ok = &b, true
				}
			}
			if !ok {
				return nil
			}
			in := base
			in.Kind = adapter.KindAvailability
			in.Online = on
			return []adapter.Inbound{in}
		}
		// STATE / SENSOR
		m, err := parseJSON(payload)
		if err != nil {
			return nil
		}
		flat := map[string]any{}
		flattenTasmota(m, "", flat)
		out := make([]adapter.Inbound, 0, len(flat))
		for path, val := range flat {
			in := base
			in.Kind = adapter.KindTelemetry
			in.Key = tasmotaFlatKey(path)
			in.Value = val
			out = append(out, in)
		}
		return out

	case "stat":
		if kind != "RESULT" {
			return nil
		}
		m, err := parseJSON(payload)
		if err != nil {
			return nil
		}
		m = normalizeAny(m).(map[string]any)
		out := make([]adapter.Inbound, 0, len(m))
		for key, val := range m {
			in := base
			in.Kind = adapter.KindTelemetry
			in.Key = tasmotaFlatKey(key)
			in.Value = val
			out = append(out, in)
		}
		return out
	}
	return nil
}

// ---------- esphome style ----------

var esphomeComponents = map[string]bool{
	"sensor":        true,
	"binary_sensor": true,
	"switch":        true,
	"light":         true,
	"fan":           true,
	"cover":         true,
}

func parseESPHome(topic string, payload []byte, ts int64) []adapter.Inbound {
	parts := splitTopic(topic)
	if len(parts) == 0 {
		return nil
	}

	// <prefix>/status → availability.
	if len(parts) == 2 && parts[len(parts)-1] == "status" {
		on, ok := availabilityFromPayload(payload)
		if !ok {
			return nil
		}
		return []adapter.Inbound{availabilityInbound(strings.Join(parts[:len(parts)-1], "/"), StyleESPHome, *on, ts)}
	}

	// Find the component segment.
	compIdx := -1
	for i, p := range parts {
		if esphomeComponents[p] {
			compIdx = i
			break
		}
	}
	if compIdx < 0 {
		// <prefix>/<component>/<key>/availability (component name not in the
		// known set): treat the trailing segment as availability.
		if len(parts) >= 2 && parts[len(parts)-1] == "availability" {
			on, ok := availabilityFromPayload(payload)
			if !ok {
				return nil
			}
			return []adapter.Inbound{availabilityInbound(strings.Join(parts[:len(parts)-1], "/"), StyleESPHome, *on, ts)}
		}
		return nil
	}

	prefix := strings.Join(parts[:compIdx], "/")
	if prefix == "" {
		return nil
	}
	comp := parts[compIdx]
	rest := parts[compIdx+1:]

	// <prefix>/<component>/<key>/availability
	if len(rest) >= 2 && rest[len(rest)-1] == "availability" {
		on, ok := availabilityFromPayload(payload)
		if !ok {
			return nil
		}
		return []adapter.Inbound{availabilityInbound(prefix, StyleESPHome, *on, ts)}
	}
	if len(rest) < 2 {
		return nil
	}
	key := rest[len(rest)-2]
	stateTail := rest[len(rest)-1]
	if stateTail != "state" {
		return nil
	}

	base := adapter.Inbound{Protocol: "mqtt", Address: prefix, Style: StyleESPHome, TS: ts, AutoRegister: true}
	in := base
	in.Kind = adapter.KindTelemetry
	in.Key = key
	if comp == "binary_sensor" {
		b, _ := availabilityFromPayload(payload)
		if b != nil {
			in.Value = *b
		} else {
			in.Value = scalarValue(string(payload))
		}
	} else {
		in.Value = scalarValue(string(payload))
	}
	return []adapter.Inbound{in}
}
