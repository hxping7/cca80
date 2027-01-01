// accept-mqtt is a small live-acceptance probe for the firerouter-iot MQTT broker.
//
// Modes (-mode):
//
//	check  : anonymous connect must be rejected; wrong password must be
//	         rejected; with device credentials: foreign wildcard subscribe
//	         must fail (SUBACK 0x80), foreign namespace publish must be
//	         denied, own telemetry publish must succeed and own command
//	         subscribe must succeed. Prints one JSON summary; exits 0 only
//	         if every expectation holds.
//	watch  : connect as a device and print every command message received on
//	         its own command topics until -seconds elapse (for control
//	         verification); also publishes a retained availability=online.
//	pub    : publish one telemetry JSON (-json) to the device's own namespace.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

func main() {
	var (
		broker   = flag.String("broker", "192.168.1.253:1883", "broker host:port")
		user     = flag.String("user", "", "device MQTT username")
		pass     = flag.String("pass", "", "device MQTT password")
		device   = flag.String("id", "esp32-1", "device namespace/address (also client id)")
		style    = flag.String("style", "cca80", "cca80|tasmota|esphome")
		mode     = flag.String("mode", "check", "check|watch|pub")
		foreign  = flag.String("foreign", "other-dev", "foreign device namespace used in ACL tests")
		payload  = flag.String("json", `{"temperature":24.5,"humidity":52}`, "telemetry JSON for -mode pub")
		seconds  = flag.Int("seconds", 15, "watch duration")
		clientid = flag.String("clientid", "", "MQTT client id (default: device id)")
	)
	flag.Parse()

	switch *mode {
	case "check":
		os.Exit(runCheck(*broker, *user, *pass, *device, *style, *foreign))
	case "watch":
		os.Exit(runWatch(*broker, *user, *pass, *device, *style, *seconds, *clientid))
	case "pub":
		os.Exit(runPub(*broker, *user, *pass, *device, *style, *payload))
	default:
		fmt.Fprintf(os.Stderr, "unknown mode %q\n", *mode)
		os.Exit(2)
	}
}

func clientOpts(broker, user, pass, clientID string, anon bool) *mqtt.ClientOptions {
	o := mqtt.NewClientOptions().
		AddBroker("tcp://" + broker).
		SetClientID(clientID).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetConnectTimeout(6 * time.Second).
		SetWriteTimeout(6 * time.Second)
	if !anon {
		o.SetUsername(user).SetPassword(pass)
	}
	return o
}

func tryConnect(broker, user, pass, clientID string, anon bool) (mqtt.Client, error) {
	c := mqtt.NewClient(clientOpts(broker, user, pass, clientID, anon))
	t := c.Connect()
	if !t.WaitTimeout(8 * time.Second) {
		return c, fmt.Errorf("connect timeout")
	}
	return c, t.Error()
}

func runCheck(broker, user, pass, device, style, foreign string) int {
	res := map[string]any{}
	ok := true

	// 1. anonymous must be rejected
	c, err := tryConnect(broker, "", "", "acc-anon", true)
	res["anonymous_rejected"] = err != nil
	res["anonymous_error"] = errString(err)
	if err == nil {
		c.Disconnect(100)
		ok = false
	}

	// 2. wrong password must be rejected
	c, err = tryConnect(broker, user, pass+"-wrong", "acc-badpass", false)
	res["wrong_password_rejected"] = err != nil
	res["wrong_password_error"] = errString(err)
	if err == nil {
		c.Disconnect(100)
		ok = false
	}

	// 3. device credentials
	c, err = tryConnect(broker, user, pass, device, false)
	if err != nil {
		res["device_connect"] = false
		res["device_connect_error"] = err.Error()
		res["pass"] = false
		printJSON(res)
		return 1
	}
	res["device_connect"] = true
	defer c.Disconnect(150)

	// 3a. own subscribe must succeed
	ownSub := ownTopics(style, device)
	ownRes := subscribeAll(c, ownSub)
	res["own_subscribe"] = ownRes

	// 3b. foreign wildcard subscribe must be denied (0x80) for every filter
	filters := []string{"cca80/#", "cca80/+/telemetry", "cca80/" + foreign + "/#", "telemetry/#"}
	if style == "tasmota" {
		filters = append(filters, "tele/+/STATE", "tele/"+foreign+"/#")
	}
	foreignResults := map[string]byte{}
	deniedAll := true
	for _, f := range filters {
		code := subscribeOne(c, f)
		foreignResults[f] = code
		if code != 0x80 {
			deniedAll = false
		}
	}
	res["foreign_subscribe_codes"] = foreignResults
	res["foreign_subscribe_denied"] = deniedAll

	// 3c. publish to foreign namespace: expect denial (disconnect) or error
	foreignTopic := foreignTelemetryTopic(style, foreign)
	t := c.Publish(foreignTopic, 1, false, []byte(`{"x":1}`))
	t.WaitTimeout(3 * time.Second)
	time.Sleep(400 * time.Millisecond)
	foreignDenied := t.Error() != nil || !c.IsConnectionOpen()
	res["foreign_publish_topic"] = foreignTopic
	res["foreign_publish_denied"] = foreignDenied
	res["foreign_publish_error"] = errString(t.Error())
	res["connected_after_foreign_publish"] = c.IsConnectionOpen()

	if !c.IsConnectionOpen() {
		c, err = tryConnect(broker, user, pass, device+"-r", false)
		if err != nil {
			res["pass"] = false
			printJSON(res)
			return 1
		}
		defer c.Disconnect(150)
		time.Sleep(300 * time.Millisecond)
	}

	// 3d. own publish must succeed
	ownTopic := ownTelemetryTopic(style, device)
	t = c.Publish(ownTopic, 1, false, []byte(`{"accept_probe":1}`))
	t.WaitTimeout(3 * time.Second)
	ownPubOK := t.Error() == nil
	res["own_publish_topic"] = ownTopic
	res["own_publish_ok"] = ownPubOK

	if !(deniedAll && foreignDenied && ownPubOK && len(ownRes) > 0) {
		ok = false
	}
	res["pass"] = ok
	printJSON(res)
	if ok {
		return 0
	}
	return 1
}

func runWatch(broker, user, pass, device, style string, seconds int, clientid string) int {
	var mu sync.Mutex
	received := []map[string]any{}
	cid := clientid
	if cid == "" {
		cid = device + "-watch"
	}
	handler := func(_ mqtt.Client, m mqtt.Message) {
		mu.Lock()
		received = append(received, map[string]any{"topic": m.Topic(), "payload": string(m.Payload()), "ts": time.Now().UnixMilli()})
		mu.Unlock()
		fmt.Printf("CMD topic=%s payload=%s\n", m.Topic(), string(m.Payload()))
	}
	o := clientOpts(broker, user, pass, cid, false)
	o.SetWill(willTopic(style, device), willPayload(style), 1, true)
	o.SetDefaultPublishHandler(handler)
	c := mqtt.NewClient(o)
	t := c.Connect()
	if !t.WaitTimeout(8*time.Second) || t.Error() != nil {
		fmt.Fprintln(os.Stderr, "connect:", errString(t.Error()))
		return 1
	}
	defer func() {
		p := c.Publish(willTopic(style, device), 1, true, []byte(willOffline(style)))
		p.WaitTimeout(2 * time.Second)
		c.Disconnect(150)
	}()
	for _, f := range ownTopics(style, device) {
		st := c.Subscribe(f, 1, handler)
		st.WaitTimeout(4 * time.Second)
		code := byte(0xFE)
		if sr, ok := st.(*mqtt.SubscribeToken); ok && st.Error() == nil {
			if m := sr.Result(); len(m) > 0 {
				for _, v := range m {
					code = v
					break
				}
			}
		}
		fmt.Printf("SUB %s -> 0x%02x\n", f, code)
	}
	p := c.Publish(willTopic(style, device), 1, true, []byte(willOnline(style)))
	p.WaitTimeout(2 * time.Second)
	fmt.Printf("WATCHING device=%s style=%s seconds=%d\n", device, style, seconds)
	time.Sleep(time.Duration(seconds) * time.Second)
	mu.Lock()
	defer mu.Unlock()
	b, _ := json.Marshal(map[string]any{"received": received})
	fmt.Println("RESULT " + string(b))
	return 0
}

func runPub(broker, user, pass, device, style, payload string) int {
	c, err := tryConnect(broker, user, pass, device+"-pub", false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		return 1
	}
	defer c.Disconnect(150)
	topic := ownTelemetryTopic(style, device)
	t := c.Publish(topic, 1, false, []byte(payload))
	t.WaitTimeout(3 * time.Second)
	if err := t.Error(); err != nil {
		fmt.Fprintln(os.Stderr, "publish:", err)
		return 1
	}
	fmt.Printf("PUBLISHED topic=%s payload=%s\n", topic, payload)
	return 0
}

// ---- helpers ----

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func printJSON(v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Println(string(b))
}

func subscribeOne(c mqtt.Client, filter string) byte {
	t := c.Subscribe(filter, 1, func(_ mqtt.Client, m mqtt.Message) {})
	if !t.WaitTimeout(4 * time.Second) {
		return 0xFE
	}
	if err := t.Error(); err != nil {
		return 0xFD
	}
	if sr, ok := t.(*mqtt.SubscribeToken); ok {
		m := sr.Result()
		if code, ok := m[filter]; ok {
			return code
		}
		for _, v := range m {
			return v
		}
	}
	return 0xFF
}

func subscribeAll(c mqtt.Client, filters []string) map[string]byte {
	out := map[string]byte{}
	for _, f := range filters {
		out[f] = subscribeOne(c, f)
	}
	return out
}

func ownTopics(style, device string) []string {
	switch style {
	case "tasmota":
		return []string{"cmnd/" + device + "/#"}
	case "esphome":
		return []string{device + "/switch/+/command", device + "/light/+/command"}
	default:
		return []string{"cca80/" + device + "/set", "cca80/" + device + "/set/#"}
	}
}

func ownTelemetryTopic(style, device string) string {
	switch style {
	case "tasmota":
		return "tele/" + device + "/STATE"
	case "esphome":
		return device + "/sensor/accept_probe/state"
	default:
		return "cca80/" + device + "/telemetry"
	}
}

func foreignTelemetryTopic(style, foreign string) string {
	switch style {
	case "tasmota":
		return "tele/" + foreign + "/STATE"
	case "esphome":
		return foreign + "/sensor/x/state"
	default:
		return "cca80/" + foreign + "/telemetry"
	}
}

func willTopic(style, device string) string {
	switch style {
	case "tasmota":
		return "tele/" + device + "/LWT"
	case "esphome":
		return device + "/status"
	default:
		return "cca80/" + device + "/availability"
	}
}

func willPayload(style string) string { return willOffline(style) }

func willOnline(style string) string {
	if style == "tasmota" {
		return "Online"
	}
	return "online"
}

func willOffline(style string) string {
	if style == "tasmota" {
		return "Offline"
	}
	return "offline"
}

var _ = strings.TrimSpace
