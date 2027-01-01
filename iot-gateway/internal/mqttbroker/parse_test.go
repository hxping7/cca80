package mqttbroker

import (
	"testing"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
)

func cmd(name string, params map[string]any) adapter.Command {
	return adapter.Command{Name: name, Params: params}
}

func modelDevice(addr, style string) *model.Device {
	return &model.Device{ID: "mqtt-" + addr, Address: addr, Style: style}
}

func findInbound(list []adapter.Inbound, kind, key string) *adapter.Inbound {
	for i := range list {
		in := &list[i]
		if in.Kind == kind && (key == "" || in.Key == key) {
			return in
		}
	}
	return nil
}

func TestInferStyle(t *testing.T) {
	cases := map[string]string{
		"cca80/esp32-1/telemetry":          StyleCCA80,
		"tele/esp32-1/STATE":               StyleTasmota,
		"stat/esp32-1/RESULT":              StyleTasmota,
		"cmnd/esp32-1/POWER":               StyleTasmota,
		"esp32-1/sensor/temperature/state": StyleESPHome,
	}
	for topic, want := range cases {
		if got := inferStyle(topic); got != want {
			t.Errorf("inferStyle(%q) = %q, want %q", topic, got, want)
		}
	}
}

func TestParseCCA80TelemetryObject(t *testing.T) {
	payload := []byte(`{"temperature":{"value":23.4,"unit":"°C"},"humidity":51,"power":true}`)
	in := ParseInbound("cca80/esp32-1/telemetry", payload)
	if len(in) != 3 {
		t.Fatalf("expected 3 telemetry inbounds, got %d", len(in))
	}
	temp := findInbound(in, adapter.KindTelemetry, "temperature")
	if temp == nil || temp.Value.(float64) != 23.4 || temp.Unit != "°C" {
		t.Errorf("temperature = %+v", temp)
	}
	hum := findInbound(in, adapter.KindTelemetry, "humidity")
	if hum == nil || hum.Value.(float64) != 51 {
		t.Errorf("humidity = %+v", hum)
	}
	power := findInbound(in, adapter.KindTelemetry, "power")
	if power == nil || power.Value != true {
		t.Errorf("power = %+v", power)
	}
	for _, x := range in {
		if x.Style != StyleCCA80 || x.Address != "esp32-1" || !x.AutoRegister {
			t.Errorf("base fields wrong: %+v", x)
		}
	}
}

func TestParseCCA80TelemetryScalar(t *testing.T) {
	in := ParseInbound("cca80/esp32-1/telemetry/rssi", []byte("-58"))
	if len(in) != 1 {
		t.Fatalf("expected 1 inbound, got %d", len(in))
	}
	if in[0].Key != "rssi" || in[0].Value.(float64) != -58 {
		t.Errorf("scalar = %+v", in[0])
	}
}

func TestParseCCA80Availability(t *testing.T) {
	for _, p := range []string{"online", "offline", "1", "0"} {
		in := ParseInbound("cca80/esp32-1/availability", []byte(p))
		if len(in) != 1 || in[0].Kind != adapter.KindAvailability {
			t.Fatalf("availability %q: %+v", p, in)
		}
		want := p == "online" || p == "1"
		if *in[0].Online != want {
			t.Errorf("availability %q online=%v, want %v", p, *in[0].Online, want)
		}
	}
	if in := ParseInbound("cca80/esp32-1/status", []byte("online")); len(in) != 1 || *in[0].Online != true {
		t.Errorf("status topic = %+v", in)
	}
}

func TestParseCCA80Meta(t *testing.T) {
	payload := []byte(`{"name":"客厅温湿度","model":"ESP32-DevKit","vendor":"自研","firmware":"1.2.0","room":"客厅","capabilities":[{"key":"temperature","kind":"sensor","unit":"°C"}]}`)
	in := ParseInbound("cca80/esp32-1/meta", payload)
	if len(in) != 1 || in[0].Kind != adapter.KindMeta {
		t.Fatalf("meta = %+v", in)
	}
	if in[0].Name != "客厅温湿度" || in[0].Data["model"] != "ESP32-DevKit" {
		t.Errorf("meta fields = %+v", in[0])
	}
	if len(in[0].DefaultCaps) != 1 || in[0].DefaultCaps[0].Key != "temperature" {
		t.Errorf("caps = %+v", in[0].DefaultCaps)
	}
}

func TestParseCCA80Event(t *testing.T) {
	in := ParseInbound("cca80/esp32-1/event", []byte(`{"name":"button","data":{"button":1}}`))
	if len(in) != 1 || in[0].Kind != adapter.KindEvent || in[0].Name != "button" {
		t.Fatalf("event = %+v", in)
	}
	if in[0].Data["button"].(float64) != 1 {
		t.Errorf("event data = %+v", in[0].Data)
	}

	in = ParseInbound("cca80/esp32-1/event/door", []byte(`{"data":{"open":true}}`))
	if len(in) != 1 || in[0].Name != "door" {
		t.Errorf("event/<name> = %+v", in)
	}
}

func TestParseCCA80Result(t *testing.T) {
	in := ParseInbound("cca80/esp32-1/result", []byte(`{"command":"set","ok":true,"message":"done"}`))
	if len(in) != 1 || in[0].Kind != adapter.KindCommandResult {
		t.Fatalf("result = %+v", in)
	}
	if in[0].Data["ok"] != true {
		t.Errorf("result data = %+v", in[0].Data)
	}
}

func TestParseCCA80GatewayIgnored(t *testing.T) {
	if in := ParseInbound("cca80/gateway/meta", []byte(`{"name":"x"}`)); len(in) != 0 {
		t.Errorf("gateway namespace must be ignored: %+v", in)
	}
}

func TestParseMalformedJSONDropped(t *testing.T) {
	bad := []string{
		"cca80/esp32-1/telemetry",
		"cca80/esp32-1/meta",
		"tele/esp32-1/STATE",
		"stat/esp32-1/RESULT",
	}
	for _, topic := range bad {
		if in := ParseInbound(topic, []byte(`{not-json`)); len(in) != 0 {
			t.Errorf("malformed %q: %+v", topic, in)
		}
	}
	// Unknown topic → dropped, no panic.
	if in := ParseInbound("unknown/thing/whatever", []byte("hello")); len(in) != 0 {
		t.Errorf("unknown topic = %+v", in)
	}
}

func TestParseTasmotaSTATE(t *testing.T) {
	payload := []byte(`{"TEMP":24.5,"HUM":52,"RSSI":-58,"POWER":"ON","ENERGY":{"Power":12.3,"Voltage":220}}`)
	in := ParseInbound("tele/esp32-1/STATE", payload)
	if got := findInbound(in, adapter.KindTelemetry, "temperature"); got == nil || got.Value.(float64) != 24.5 {
		t.Errorf("temperature = %+v", got)
	}
	if got := findInbound(in, adapter.KindTelemetry, "humidity"); got == nil || got.Value.(float64) != 52 {
		t.Errorf("humidity = %+v", got)
	}
	if got := findInbound(in, adapter.KindTelemetry, "power_w"); got == nil || got.Value.(float64) != 12.3 {
		t.Errorf("power_w = %+v", got)
	}
	if got := findInbound(in, adapter.KindTelemetry, "voltage"); got == nil {
		t.Errorf("voltage missing: %+v", in)
	}
	if got := findInbound(in, adapter.KindTelemetry, "power"); got == nil || got.Value != "ON" {
		t.Errorf("power = %+v", got)
	}
	for _, x := range in {
		if x.Style != StyleTasmota || x.Address != "esp32-1" {
			t.Errorf("base fields wrong: %+v", x)
		}
	}
}

func TestParseTasmotaLWT(t *testing.T) {
	in := ParseInbound("tele/esp32-1/LWT", []byte("Online"))
	if len(in) != 1 || in[0].Kind != adapter.KindAvailability || *in[0].Online != true {
		t.Errorf("LWT Online = %+v", in)
	}
	in = ParseInbound("tele/esp32-1/LWT", []byte("Offline"))
	if len(in) != 1 || *in[0].Online != false {
		t.Errorf("LWT Offline = %+v", in)
	}
}

func TestParseTasmotaStatRESULT(t *testing.T) {
	in := ParseInbound("stat/esp32-1/RESULT", []byte(`{"POWER":"OFF"}`))
	if len(in) != 1 || in[0].Key != "power" || in[0].Value != "OFF" {
		t.Errorf("RESULT = %+v", in)
	}
}

func TestParseESPHomeSensor(t *testing.T) {
	in := ParseInbound("livingroom/sensor/temperature/state", []byte("22.7"))
	if len(in) != 1 || in[0].Kind != adapter.KindTelemetry || in[0].Key != "temperature" {
		t.Fatalf("sensor = %+v", in)
	}
	if in[0].Address != "livingroom" || in[0].Style != StyleESPHome {
		t.Errorf("base fields = %+v", in[0])
	}

	bin := ParseInbound("livingroom/binary_sensor/door/state", []byte("ON"))
	if len(bin) != 1 || bin[0].Value != true {
		t.Errorf("binary_sensor = %+v", bin)
	}

	light := ParseInbound("livingroom/light/led/state", []byte("55"))
	if len(light) != 1 || light[0].Key != "led" {
		t.Errorf("light = %+v", light)
	}
}

func TestParseESPHomeAvailability(t *testing.T) {
	in := ParseInbound("livingroom/status", []byte("online"))
	if len(in) != 1 || in[0].Kind != adapter.KindAvailability || *in[0].Online != true {
		t.Errorf("status = %+v", in)
	}
	in = ParseInbound("livingroom/sensor/door/availability", []byte("offline"))
	if len(in) != 1 || *in[0].Online != false {
		t.Errorf("availability = %+v", in)
	}
}

func TestACLAdmin(t *testing.T) {
	admin := AuthInfo{Username: "admin", Role: "admin"}
	if !checkACL(admin, "cca80/esp32-1/telemetry", true) {
		t.Error("admin must publish cca80 topics")
	}
	if !checkACL(admin, "cca80/#", false) {
		t.Error("admin must subscribe cca80/#")
	}
	if !checkACL(admin, "$SYS/broker/clients", false) {
		t.Error("admin may read $SYS")
	}
	if checkACL(admin, "$SYS/broker/clients", true) {
		t.Error("admin must not write $SYS")
	}
}

func TestACLDeviceOwnNamespace(t *testing.T) {
	dev := AuthInfo{Username: "dev-1", Role: "device", DeviceID: "esp32-1", DeviceAddress: "esp32-1"}
	// own namespace read/write.
	if !checkACL(dev, "cca80/esp32-1/telemetry", true) {
		t.Error("device must publish own namespace")
	}
	if !checkACL(dev, "cca80/esp32-1/#", false) {
		t.Error("device must subscribe own namespace")
	}
	if !checkACL(dev, "cca80/esp32-1/set", false) {
		t.Error("device may subscribe own set topic")
	}
	// Other namespace rejected (concrete + wildcard bypass).
	if checkACL(dev, "cca80/esp32-2/telemetry", true) {
		t.Error("device must not publish other namespace")
	}
	if checkACL(dev, "cca80/esp32-2/#", false) {
		t.Error("device must not subscribe other namespace filter")
	}
	if checkACL(dev, "cca80/+/telemetry", false) {
		t.Error("device wildcard + must not bypass ACL")
	}
	if checkACL(dev, "cca80/#", false) {
		t.Error("device # wildcard must not bypass ACL")
	}
	if checkACL(dev, "$SYS/broker/clients", false) {
		t.Error("device must not read $SYS")
	}
}

func TestACLDeviceExtraTopics(t *testing.T) {
	dev := AuthInfo{
		Username: "dev-1", Role: "device", DeviceID: "esp32-1",
		Topics: []string{"cca80/esp32-1/telemetry/#"},
	}
	if !checkACL(dev, "cca80/esp32-1/telemetry/temperature", false) {
		t.Error("extra topic filter must be allowed")
	}
	if checkACL(dev, "cca80/esp32-2/telemetry", false) {
		t.Error("extra filter must not leak other namespace")
	}
}

func TestACLReadOnly(t *testing.T) {
	ro := AuthInfo{Username: "ro", Role: "readonly"}
	if !checkACL(ro, "cca80/#", false) {
		t.Error("readonly may subscribe cca80/#")
	}
	if checkACL(ro, "cca80/esp32-1/telemetry", true) {
		t.Error("readonly must not publish telemetry")
	}
	if !checkACL(ro, "cca80/ping", true) {
		t.Error("readonly may publish ping")
	}
}

func TestCommandMappingCCA80(t *testing.T) {
	dev := modelDevice("esp32-1", StyleCCA80)
	plan, err := buildCommand(dev, cmd("set", map[string]any{"power": "ON"}))
	if err != nil {
		t.Fatal(err)
	}
	if plan.topics[0] != "cca80/esp32-1/set" {
		t.Errorf("topic = %q", plan.topics[0])
	}

	plan, err = buildCommand(dev, cmd("set:brightness", map[string]any{"value": "55"}))
	if err != nil {
		t.Fatal(err)
	}
	if plan.topics[0] != "cca80/esp32-1/set/brightness" || string(plan.payloads[0]) != "55" {
		t.Errorf("set:key = %+v", plan)
	}
}

func TestCommandMappingTasmota(t *testing.T) {
	dev := modelDevice("esp32-1", StyleTasmota)
	plan, err := buildCommand(dev, cmd("set", map[string]any{"power": true}))
	if err != nil {
		t.Fatal(err)
	}
	if plan.topics[0] != "cmnd/esp32-1/POWER" || string(plan.payloads[0]) != "ON" {
		t.Errorf("power = %+v", plan)
	}
	plan, _ = buildCommand(dev, cmd("read", nil))
	if plan.topics[0] != "cmnd/esp32-1/STATUS" {
		t.Errorf("read = %+v", plan)
	}
	if _, err := buildCommand(dev, cmd("set", map[string]any{"a": 1, "b": 2})); err != ErrInvalidParams {
		t.Errorf("multi-param set = %v", err)
	}
}

func TestCommandMappingESPHome(t *testing.T) {
	dev := modelDevice("livingroom", StyleESPHome)
	plan, err := buildCommand(dev, cmd("set", map[string]any{"light_led": "ON", "switch_fan": "OFF"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.topics) != 2 {
		t.Fatalf("topics = %+v", plan.topics)
	}
	// light* key → light component; other → switch.
	seen := map[string]string{}
	for i, tp := range plan.topics {
		seen[tp] = string(plan.payloads[i])
	}
	if seen["livingroom/light/light_led/command"] != "ON" {
		t.Errorf("light topic = %v", seen)
	}
	if seen["livingroom/switch/switch_fan/command"] != "OFF" {
		t.Errorf("switch topic = %v", seen)
	}
	if _, err := buildCommand(dev, cmd("read", nil)); err != ErrUnsupportedCommand {
		t.Errorf("esphome read = %v", err)
	}
}
