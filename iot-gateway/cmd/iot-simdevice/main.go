// iot-simdevice simulates one MQTT device for gateway acceptance testing.
// It supports the three device styles understood by the firerouter-iot gateway:
// cca80 (self-developed ESP32), tasmota and esphome.
//
// Usage:
//
//	iot-simdevice -broker 192.168.1.253:1883 -user dev-esp32-1 -pass xxx \
//	    -id esp32-1 -style cca80 -interval 3s -temp 24.5 -hum 52 \
//	    -battery 87 -rssi -58 [-meta] [-room 客厅] [-name 模拟温湿度] \
//	    [-command-response] [-once]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

type options struct {
	broker          string
	user            string
	pass            string
	id              string
	style           string
	interval        time.Duration
	temp            float64
	hum             float64
	battery         float64
	rssi            float64
	count           int
	publishMeta     bool
	room            string
	name            string
	commandResponse bool
	once            bool
}

func parseFlags() options {
	o := options{}
	flag.StringVar(&o.broker, "broker", "192.168.1.253:1883", "MQTT broker host:port")
	flag.StringVar(&o.user, "user", "", "MQTT username")
	flag.StringVar(&o.pass, "pass", "", "MQTT password")
	flag.StringVar(&o.id, "id", "esp32-1", "device id / MQTT namespace")
	flag.StringVar(&o.style, "style", "cca80", "device style: cca80|tasmota|esphome")
	flag.DurationVar(&o.interval, "interval", 3*time.Second, "telemetry publish interval")
	flag.Float64Var(&o.temp, "temp", 24.5, "temperature value")
	flag.Float64Var(&o.hum, "hum", 52, "humidity value %")
	flag.Float64Var(&o.battery, "battery", 87, "battery level %")
	flag.Float64Var(&o.rssi, "rssi", -58, "WiFi RSSI dBm")
	flag.IntVar(&o.count, "count", 0, "telemetry messages to publish (0 = run until interrupted)")
	flag.BoolVar(&o.publishMeta, "meta", false, "publish retained device meta")
	flag.StringVar(&o.room, "room", "", "room name (meta)")
	flag.StringVar(&o.name, "name", "模拟温湿度", "display name (meta)")
	flag.BoolVar(&o.commandResponse, "command-response", true, "reply to commands on result/RESULT topics")
	flag.BoolVar(&o.once, "once", false, "publish one telemetry cycle and exit")
	flag.Parse()

	switch o.style {
	case "cca80", "tasmota", "esphome":
	default:
		log.Fatalf("unknown style %q (want cca80|tasmota|esphome)", o.style)
	}
	return o
}

type simulator struct {
	o     options
	c     mqtt.Client
	power string
}

func main() {
	o := parseFlags()

	s := &simulator{o: o, power: "OFF"}

	opts := mqtt.NewClientOptions().
		AddBroker("tcp://" + o.broker).
		SetClientID(o.id).
		SetCleanSession(true).
		SetAutoReconnect(false).
		SetConnectRetry(false).
		SetConnectTimeout(5 * time.Second)
	if o.user != "" {
		opts.SetUsername(o.user).SetPassword(o.pass)
	}
	// Last Will: availability offline on unexpected disconnect.
	opts.SetWill(s.willTopic(), s.willPayload(), 1, true)

	s.c = mqtt.NewClient(opts)
	token := s.c.Connect()
	token.WaitTimeout(5 * time.Second)
	if err := token.Error(); err != nil {
		log.Fatalf("connect to %s: %v", o.broker, err)
	}
	log.Printf("connected to %s as %s (style=%s)", o.broker, o.id, o.style)

	s.subscribe()
	s.publishAvailability(true)
	if o.publishMeta {
		s.publishMeta()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	if o.once {
		s.publishTelemetry()
	} else {
		ticker := time.NewTicker(o.interval)
		defer ticker.Stop()
		published := 0
	loop:
		for {
			select {
			case <-ticker.C:
				s.publishTelemetry()
				published++
				if o.count > 0 && published >= o.count {
					break loop
				}
			case <-stop:
				break loop
			}
		}
	}

	s.publishAvailability(false)
	s.c.Disconnect(250)
	log.Println("simulator stopped")
}

// ---------- topic helpers per style ----------

func (s *simulator) willTopic() string {
	switch s.o.style {
	case "tasmota":
		return "tele/" + s.o.id + "/LWT"
	case "esphome":
		return s.o.id + "/status"
	default:
		return "cca80/" + s.o.id + "/availability"
	}
}

func (s *simulator) willPayload() string {
	switch s.o.style {
	case "tasmota":
		return "Offline"
	case "esphome":
		return "offline"
	default:
		return "offline"
	}
}

func (s *simulator) subscribe() {
	switch s.o.style {
	case "tasmota":
		s.mustSubscribe("cmnd/" + s.o.id + "/#")
	case "esphome":
		s.mustSubscribe(s.o.id + "/switch/+/command")
		s.mustSubscribe(s.o.id + "/light/+/command")
	default:
		s.mustSubscribe("cca80/" + s.o.id + "/set")
		s.mustSubscribe("cca80/" + s.o.id + "/set/#")
	}
}

func (s *simulator) mustSubscribe(topic string) {
	token := s.c.Subscribe(topic, 1, s.onMessage)
	token.WaitTimeout(3 * time.Second)
	if err := token.Error(); err != nil {
		log.Printf("subscribe %q: %v", topic, err)
		return
	}
	log.Printf("subscribed %s", topic)
}

func (s *simulator) publish(topic string, qos byte, retain bool, payload []byte) {
	token := s.c.Publish(topic, qos, retain, payload)
	token.WaitTimeout(3 * time.Second)
	if err := token.Error(); err != nil {
		log.Printf("publish %q: %v", topic, err)
	}
}

func (s *simulator) publishAvailability(online bool) {
	payload := "offline"
	if online {
		payload = "online"
	}
	switch s.o.style {
	case "tasmota":
		if online {
			payload = "Online"
		} else {
			payload = "Offline"
		}
		s.publish("tele/"+s.o.id+"/LWT", 1, true, []byte(payload))
	case "esphome":
		s.publish(s.o.id+"/status", 1, true, []byte(payload))
	default:
		s.publish("cca80/"+s.o.id+"/availability", 1, true, []byte(payload))
	}
}

func (s *simulator) publishMeta() {
	meta := map[string]any{
		"name":     s.o.name,
		"model":    "ESP32-DevKit",
		"vendor":   "simulator",
		"firmware": "sim-1.0.0",
		"room":     s.o.room,
		"capabilities": []map[string]any{
			{"key": "temperature", "kind": "sensor", "unit": "°C"},
			{"key": "humidity", "kind": "sensor", "unit": "%"},
			{"key": "battery", "kind": "sensor", "unit": "%"},
			{"key": "rssi", "kind": "sensor", "unit": "dBm"},
			{"key": "power", "kind": "binary", "writable": true, "options": []string{"ON", "OFF"}},
		},
	}
	payload, _ := json.Marshal(meta)
	s.publish("cca80/"+s.o.id+"/meta", 1, true, payload)
}

func (s *simulator) publishTelemetry() {
	o := s.o
	switch o.style {
	case "tasmota":
		state := map[string]any{
			"TEMP":   o.temp,
			"HUM":    o.hum,
			"RSSI":   int(o.rssi),
			"POWER":  s.power,
			"ENERGY": map[string]any{"Power": 12.3, "Voltage": 220},
		}
		payload, _ := json.Marshal(state)
		s.publish("tele/"+o.id+"/STATE", 0, false, payload)

	case "esphome":
		s.publishScalar("sensor/temperature", o.temp)
		s.publishScalar("sensor/humidity", o.hum)
		s.publishScalar("sensor/battery", o.battery)
		s.publishScalar("sensor/rssi", int(o.rssi))
		s.publishScalar("switch/power", s.power)

	default:
		tele := map[string]any{
			"temperature": o.temp,
			"humidity":    o.hum,
			"battery":     o.battery,
			"rssi":        int(o.rssi),
			"power":       s.power,
		}
		payload, _ := json.Marshal(tele)
		s.publish("cca80/"+o.id+"/telemetry", 0, false, payload)
	}
	log.Printf("telemetry published (temp=%.1f hum=%.1f battery=%.0f rssi=%.0f power=%s)",
		o.temp, o.hum, o.battery, o.rssi, s.power)
}

func (s *simulator) publishScalar(component string, value any) {
	text := fmt.Sprintf("%v", value)
	s.publish(s.o.id+"/"+component+"/state", 0, false, []byte(text))
}

// ---------- command handling ----------

func (s *simulator) onMessage(_ mqtt.Client, m mqtt.Message) {
	payload := string(m.Payload())
	fmt.Printf("CMD %s %s\n", m.Topic(), payload)

	if !s.o.commandResponse {
		return
	}

	switch s.o.style {
	case "tasmota":
		s.handleTasmota(m.Topic(), payload)
	case "esphome":
		s.handleESPHome(m.Topic(), payload)
	default:
		s.handleCCA80(m.Topic(), payload)
	}
}

func (s *simulator) handleCCA80(topic, payload string) {
	var cmd struct {
		Command string         `json:"command"`
		Params  map[string]any `json:"params"`
	}
	_ = json.Unmarshal([]byte(payload), &cmd)

	if cmd.Params != nil {
		if power, ok := cmd.Params["power"]; ok {
			s.power = strings.ToUpper(fmt.Sprintf("%v", power))
		}
	}
	if strings.HasPrefix(topic, "cca80/"+s.o.id+"/set/") {
		// scalar set:<key> style: topic suffix is the key.
		parts := strings.Split(topic, "/")
		if key := parts[len(parts)-1]; key == "power" {
			s.power = strings.ToUpper(payload)
		}
	}

	result := map[string]any{
		"command": cmd.Command,
		"ok":      true,
		"message": "simulator applied",
	}
	body, _ := json.Marshal(result)
	s.publish("cca80/"+s.o.id+"/result", 1, false, body)
}

func (s *simulator) handleTasmota(topic, payload string) {
	upper := strings.ToUpper(topic)
	if strings.HasSuffix(upper, "/POWER") {
		s.power = strings.ToUpper(strings.TrimSpace(payload))
	}
	result := map[string]any{"POWER": s.power}
	body, _ := json.Marshal(result)
	s.publish("stat/"+s.o.id+"/RESULT", 1, false, body)
}

func (s *simulator) handleESPHome(topic, payload string) {
	parts := strings.Split(topic, "/")
	if len(parts) >= 3 && parts[len(parts)-1] == "command" {
		key := parts[len(parts)-2]
		if strings.Contains(key, "power") {
			s.power = strings.ToUpper(strings.TrimSpace(payload))
		}
	}
	s.publishScalar(strings.Join(parts[len(parts)-3:len(parts)-1], "/"), payload)
}
