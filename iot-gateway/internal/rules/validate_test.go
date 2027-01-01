package rules

import (
	"encoding/json"
	"testing"

	"firerouter-iot/internal/model"
)

func validRule() *model.Rule {
	return &model.Rule{
		Name:    "规则",
		Enabled: true,
		Trigger: model.Trigger{Type: "threshold", DeviceID: "d1", Key: "temperature", Op: ">", Value: 25},
		Actions: []model.Action{{Type: "device_command", DeviceID: "d1", Command: "set"}},
	}
}

func TestValidateRuleOK(t *testing.T) {
	if err := ValidateRule(validRule()); err != nil {
		t.Fatalf("expected ok: %v", err)
	}
}

func TestValidateRuleInvalid(t *testing.T) {
	cases := []struct {
		name string
		mut  func(r *model.Rule)
	}{
		{"empty name", func(r *model.Rule) { r.Name = "  " }},
		{"long name", func(r *model.Rule) { r.Name = string(make([]byte, 101)) }},
		{"no actions", func(r *model.Rule) { r.Actions = nil }},
		{"threshold no device", func(r *model.Rule) { r.Trigger.DeviceID = "" }},
		{"threshold no key", func(r *model.Rule) { r.Trigger.Key = "" }},
		{"threshold bad op", func(r *model.Rule) { r.Trigger.Op = "><" }},
		{"threshold non-numeric value", func(r *model.Rule) { r.Trigger.Value = "hot" }},
		{"threshold negative hysteresis", func(r *model.Rule) { r.Trigger.Hysteresis = -1 }},
		{"state no device", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "state", Key: "power"} }},
		{"state bad op", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "state", DeviceID: "d1", Key: "power", Op: "~"} }},
		{"event no key", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "event"} }},
		{"schedule neither", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "schedule"} }},
		{"schedule bad at", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "schedule", At: "25:99"} }},
		{"schedule every too small", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "schedule", EverySec: 2} }},
		{"schedule bad day", func(r *model.Rule) { r.Trigger = model.Trigger{Type: "schedule", EverySec: 5, Days: []int{7}} }},
		{"bad trigger type", func(r *model.Rule) { r.Trigger.Type = "foo" }},
		{"command no command", func(r *model.Rule) { r.Actions = []model.Action{{Type: "device_command", DeviceID: "d1"}} }},
		{"command no device", func(r *model.Rule) {
			r.Trigger.DeviceID = ""
			r.Actions = []model.Action{{Type: "device_command", Command: "set"}}
		}},
		{"notify no message", func(r *model.Rule) { r.Actions = []model.Action{{Type: "notify"}} }},
		{"delay bad sec", func(r *model.Rule) { r.Actions = []model.Action{{Type: "delay", DelaySec: 0}} }},
		{"bad action type", func(r *model.Rule) { r.Actions = []model.Action{{Type: "webhook"}} }},
		{"negative cooldown", func(r *model.Rule) { r.CooldownSec = -1 }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := validRule()
			c.mut(r)
			if err := ValidateRule(r); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestToFloat(t *testing.T) {
	good := []struct {
		in  any
		out float64
	}{
		{1, 1}, {int64(2), 2}, {float32(3.5), 3.5}, {4.5, 4.5},
		{json.Number("6.25"), 6.25}, {"  7.5 ", 7.5}, {true, 1}, {false, 0},
	}
	for _, g := range good {
		v, ok := toFloat(g.in)
		if !ok || v != g.out {
			t.Errorf("toFloat(%v) = %v, %v", g.in, v, ok)
		}
	}
	bad := []any{nil, "abc", "", []int{1}}
	for _, b := range bad {
		if _, ok := toFloat(b); ok {
			t.Errorf("toFloat(%v) should fail", b)
		}
	}
}
