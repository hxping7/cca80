package mqttbroker

import (
	"encoding/json"
	"fmt"
	"strings"

	"firerouter-iot/internal/adapter"
	"firerouter-iot/internal/model"
)

// outboundCommand is one mapped device command: one or more topic/payload
// pairs to publish (QoS1, retain=false).
type outboundCommand struct {
	topics   []string
	payloads [][]byte
}

// buildCommand maps a protocol-neutral command to concrete MQTT topics and
// payloads according to the device style (§4). It returns ErrInvalidParams or
// ErrUnsupportedCommand when the command cannot be mapped. Every produced
// topic is validated so a crafted device address, config override or parameter
// key can never inject wildcards/extra levels into a broker publish.
func buildCommand(dev *model.Device, cmd adapter.Command) (*outboundCommand, error) {
	if dev == nil {
		return nil, ErrInvalidParams
	}
	addr := strings.TrimSpace(dev.Address)
	if addr == "" {
		addr = strings.TrimSpace(dev.ID)
	}
	if addr == "" || !validSegment(addr) {
		return nil, ErrInvalidParams
	}
	if strings.TrimSpace(cmd.Name) == "" {
		return nil, ErrInvalidParams
	}

	style := dev.Style
	if style == "" {
		style = StyleCCA80
	}

	var (
		plan *outboundCommand
		err  error
	)
	switch style {
	case StyleCCA80:
		plan, err = buildCCA80Command(addr, cmd)
	case StyleTasmota:
		plan, err = buildTasmotaCommand(addr, cmd)
	case StyleESPHome:
		plan, err = buildESPHomeCommand(dev, addr, cmd)
	default:
		return nil, ErrUnsupportedCommand
	}
	if err != nil {
		return nil, err
	}
	for _, t := range plan.topics {
		if !validPublishTopicName(t) {
			return nil, ErrInvalidParams
		}
	}
	return plan, nil
}

func buildCCA80Command(addr string, cmd adapter.Command) (*outboundCommand, error) {
	// set:<key> → cca80/<addr>/set/<key> with a scalar text payload.
	if strings.HasPrefix(cmd.Name, "set:") {
		key := strings.TrimPrefix(cmd.Name, "set:")
		if !validSegment(key) {
			return nil, ErrInvalidParams
		}
		value := ""
		if v, ok := cmd.Params["value"]; ok {
			value = fmt.Sprintf("%v", v)
		}
		return &outboundCommand{
			topics:   []string{"cca80/" + addr + "/set/" + key},
			payloads: [][]byte{[]byte(value)},
		}, nil
	}

	body := map[string]any{"command": cmd.Name, "params": cmd.Params}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, ErrInvalidParams
	}
	return &outboundCommand{
		topics:   []string{"cca80/" + addr + "/set"},
		payloads: [][]byte{payload},
	}, nil
}

func powerPayload(v any) string {
	switch t := v.(type) {
	case bool:
		if t {
			return "ON"
		}
		return "OFF"
	case string:
		switch strings.ToLower(t) {
		case "on", "true", "1":
			return "ON"
		case "off", "false", "0":
			return "OFF"
		}
		return strings.ToUpper(t)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func buildTasmotaCommand(addr string, cmd adapter.Command) (*outboundCommand, error) {
	switch cmd.Name {
	case "read":
		return &outboundCommand{
			topics:   []string{"cmnd/" + addr + "/STATUS"},
			payloads: [][]byte{nil},
		}, nil
	case "set":
		power, hasPower := cmd.Params["power"]
		if !hasPower {
			power, hasPower = cmd.Params["state"]
		}
		if hasPower {
			return &outboundCommand{
				topics:   []string{"cmnd/" + addr + "/POWER"},
				payloads: [][]byte{[]byte(powerPayload(power))},
			}, nil
		}
		// Single other param → cmnd/<addr>/<CMD uppercase>.
		if len(cmd.Params) == 1 {
			for k, v := range cmd.Params {
				if !validSegment(k) {
					return nil, ErrInvalidParams
				}
				return &outboundCommand{
					topics:   []string{"cmnd/" + addr + "/" + strings.ToUpper(k)},
					payloads: [][]byte{[]byte(fmt.Sprintf("%v", v))},
				}, nil
			}
		}
		if len(cmd.Params) == 0 {
			// Tasmota toggle/status semantics: empty payload on POWER.
			return &outboundCommand{
				topics:   []string{"cmnd/" + addr + "/POWER"},
				payloads: [][]byte{nil},
			}, nil
		}
		return nil, ErrInvalidParams
	default:
		return nil, ErrUnsupportedCommand
	}
}

func buildESPHomeCommand(dev *model.Device, addr string, cmd adapter.Command) (*outboundCommand, error) {
	if cmd.Name == "read" {
		return nil, ErrUnsupportedCommand
	}
	if cmd.Name != "set" {
		return nil, ErrUnsupportedCommand
	}
	if len(cmd.Params) == 0 {
		return nil, ErrInvalidParams
	}

	prefix := addr
	if dev.Config != nil {
		if cp, ok := dev.Config["topic_prefix"].(string); ok && strings.TrimSpace(cp) != "" {
			prefix = strings.TrimSpace(cp)
		}
	}
	if !validPublishTopicName(prefix) {
		return nil, ErrInvalidParams
	}
	commandTopics := map[string]string{}
	if dev.Config != nil {
		switch ct := dev.Config["command_topics"].(type) {
		case map[string]any:
			for k, v := range ct {
				if s, ok := v.(string); ok {
					commandTopics[k] = s
				}
			}
		case map[string]string:
			for k, v := range ct {
				commandTopics[k] = v
			}
		}
	}

	topics := make([]string, 0, len(cmd.Params))
	payloads := make([][]byte, 0, len(cmd.Params))
	for key, v := range cmd.Params {
		var topic string
		if override, ok := commandTopics[key]; ok {
			if !validPublishTopicName(strings.TrimSpace(override)) {
				return nil, ErrInvalidParams
			}
			topic = strings.TrimSpace(override)
		} else {
			if !validSegment(key) {
				return nil, ErrInvalidParams
			}
			component := "switch"
			kl := strings.ToLower(key)
			if strings.Contains(kl, "light") || strings.Contains(kl, "brightness") {
				component = "light"
			}
			topic = prefix + "/" + component + "/" + key + "/command"
		}
		topics = append(topics, topic)
		payloads = append(payloads, []byte(fmt.Sprintf("%v", v)))
	}
	return &outboundCommand{topics: topics, payloads: payloads}, nil
}
