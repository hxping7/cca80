package rules

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"firerouter-iot/internal/model"
)

// toFloat converts int / int64 / float32 / float64 / json.Number / numeric
// string / bool to float64. The second return value reports success.
func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case float32:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

// compare applies op to a vs b.
func compare(a, b float64, op string) bool {
	switch op {
	case ">":
		return a > b
	case ">=":
		return a >= b
	case "<":
		return a < b
	case "<=":
		return a <= b
	case "==":
		return a == b
	case "!=":
		return a != b
	}
	return false
}

// propCompare compares a state property value against the rule value with the
// given op. Numeric comparison is used when both sides are numbers; otherwise
// equality falls back to loose string comparison.
func propCompare(a, b any, op string) bool {
	af, aok := toFloat(a)
	bf, bok := toFloat(b)
	if aok && bok {
		return compare(af, bf, op)
	}
	eq := strings.EqualFold(fmt.Sprint(a), strings.TrimSpace(fmt.Sprint(b)))
	switch op {
	case "==", "":
		return eq
	case "!=":
		return !eq
	case ">", ">=", "<", "<=":
		// Non-numeric ordering is not meaningful; treat as not satisfied.
		return false
	}
	return false
}

// looseEqual compares two values for equality (used for event payload matching).
func looseEqual(a, b any) bool {
	af, aok := toFloat(a)
	bf, bok := toFloat(b)
	if aok && bok {
		return af == bf
	}
	return strings.EqualFold(fmt.Sprint(a), strings.TrimSpace(fmt.Sprint(b)))
}

// formatValue renders a value for templates: floats use shortest round-trip
// representation (no trailing zeros like 24.500000).
func formatValue(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case json.Number:
		return x.String()
	}
	return fmt.Sprint(v)
}

// renderTemplate replaces {{device.name}} {{device_id}} {{key}} {{value}}
// {{rule.name}} {{time}} placeholders in s.
func renderTemplate(s, ruleName string, info triggerInfo, ctl model.DeviceController, now time.Time) string {
	if s == "" {
		return ""
	}
	devName := ""
	if ctl != nil {
		if d, ok := ctl.GetDevice(info.DeviceID); ok {
			devName = d.Name
		}
	}
	repl := map[string]string{
		"device.name": devName,
		"device_id":   info.DeviceID,
		"key":         info.Key,
		"value":       formatValue(info.Value),
		"rule.name":   ruleName,
		"time":        now.Format("2006-01-02 15:04:05"),
	}
	out := s
	for k, v := range repl {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	return out
}

// cloneRule deep-copies a rule (Actions, Params, Days) so callers cannot mutate
// the engine's in-memory copy.
func cloneRule(r *model.Rule) *model.Rule {
	if r == nil {
		return nil
	}
	cp := *r
	if r.Actions != nil {
		cp.Actions = make([]model.Action, len(r.Actions))
		for i, a := range r.Actions {
			cp.Actions[i] = a
			if a.Params != nil {
				p := make(map[string]any, len(a.Params))
				for k, v := range a.Params {
					p[k] = v
				}
				cp.Actions[i].Params = p
			}
		}
	}
	if r.Trigger.Days != nil {
		cp.Trigger.Days = append([]int(nil), r.Trigger.Days...)
	}
	return &cp
}

// cloneParams deep-copies a params map for command dispatch.
func cloneParams(p map[string]any) map[string]any {
	if p == nil {
		return nil
	}
	out := make(map[string]any, len(p))
	for k, v := range p {
		out[k] = v
	}
	return out
}

// isOnlineKey reports whether the trigger key denotes availability state.
func isOnlineKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	return k == "online" || k == "offline"
}

// expectOnline parses the expected availability value of a state trigger.
func expectOnline(tr model.Trigger) bool {
	v := strings.ToLower(strings.TrimSpace(fmt.Sprint(tr.Value)))
	switch v {
	case "", "online", "true", "1", "on", "online=true":
		return true
	case "offline", "false", "0", "off":
		return false
	}
	return true
}

// parseHHMM parses "HH:MM" (00:00–23:59).
func parseHHMM(at string) (hour, minute int, ok bool) {
	parts := strings.Split(at, ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// dayMatches reports whether a schedule day list matches now. Empty list = every day.
func dayMatches(days []int, now time.Time) bool {
	if len(days) == 0 {
		return true
	}
	w := int(now.Weekday())
	for _, d := range days {
		if d == w {
			return true
		}
	}
	return false
}

func validOp(op string) bool {
	switch op {
	case ">", ">=", "<", "<=", "==", "!=":
		return true
	}
	return false
}

// validStateOp allows the same six operators; empty is accepted (defaults ==).
func validStateOp(op string) bool {
	if op == "" {
		return true
	}
	return validOp(op)
}
