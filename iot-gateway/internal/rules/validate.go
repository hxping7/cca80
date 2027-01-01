package rules

import (
	"errors"
	"fmt"
	"strings"

	"firerouter-iot/internal/model"
)

// ValidateRule checks a rule against the contract in docs/CONTRACT.md §3.3 /
// §5.3. Returned errors carry a Chinese message that the API can surface
// directly to the user.
func ValidateRule(r *model.Rule) error {
	if r == nil {
		return errors.New("规则不能为空")
	}
	if strings.TrimSpace(r.Name) == "" {
		return errors.New("名称必填")
	}
	if len(r.Name) > 100 {
		return errors.New("名称长度不能超过 100")
	}
	if len(r.Actions) == 0 {
		return errors.New("至少需要一个动作")
	}
	if len(r.Actions) > 16 {
		return errors.New("动作数量不能超过 16")
	}
	if r.CooldownSec < 0 || r.CooldownSec > 86400 {
		return errors.New("cooldown_sec 必须在 0..86400 之间")
	}

	tr := r.Trigger
	switch tr.Type {
	case "threshold":
		if tr.DeviceID == "" {
			return errors.New("threshold 触发必须指定设备")
		}
		if tr.Key == "" {
			return errors.New("threshold 触发必须指定键")
		}
		if !validOp(tr.Op) {
			return errors.New("op 必须为 > >= < <= == != 之一")
		}
		if _, ok := toFloat(tr.Value); !ok {
			return errors.New("threshold 阈值必须为数字")
		}
		if tr.ForSec < 0 || tr.ForSec > 86400 {
			return errors.New("for_sec 必须在 0..86400 之间")
		}
		if tr.Hysteresis < 0 {
			return errors.New("hysteresis 不能为负")
		}
	case "state":
		if tr.DeviceID == "" {
			return errors.New("state 触发必须指定设备")
		}
		if tr.Key == "" {
			return errors.New("state 触发必须指定键")
		}
		if !validStateOp(tr.Op) {
			return errors.New("op 必须为 == != > >= < <= 之一")
		}
	case "event":
		if tr.Key == "" {
			return errors.New("event 触发必须指定事件名（留空表示任意事件）")
		}
	case "schedule":
		if tr.At == "" && tr.EverySec <= 0 {
			return errors.New("schedule 必须配置 at 或 every_sec")
		}
		if tr.At != "" {
			if _, _, ok := parseHHMM(tr.At); !ok {
				return errors.New("at 格式必须为 HH:MM（00:00–23:59）")
			}
		}
		if tr.EverySec > 0 && tr.EverySec < 5 {
			return errors.New("every_sec 不能小于 5")
		}
		for _, d := range tr.Days {
			if d < 0 || d > 6 {
				return errors.New("days 元素必须在 0..6（0=周日）之间")
			}
		}
	default:
		return errors.New("trigger.type 必须为 threshold|state|event|schedule")
	}

	for i, a := range r.Actions {
		if err := validateAction(i, a, tr); err != nil {
			return err
		}
	}
	return nil
}

func validateAction(i int, a model.Action, tr model.Trigger) error {
	switch a.Type {
	case "device_command":
		if strings.TrimSpace(a.Command) == "" {
			return fmt.Errorf("动作 %d: command 必填", i+1)
		}
		if a.DeviceID == "" && tr.DeviceID == "" {
			return fmt.Errorf("动作 %d: 未指定设备，且规则未绑定设备", i+1)
		}
	case "notify":
		if strings.TrimSpace(a.Message) == "" {
			return fmt.Errorf("动作 %d: message 必填", i+1)
		}
	case "delay":
		if a.DelaySec < 1 || a.DelaySec > 300 {
			return fmt.Errorf("动作 %d: delay_sec 必须在 1..300 之间", i+1)
		}
	default:
		return fmt.Errorf("动作 %d: 类型必须为 device_command|notify|delay", i+1)
	}
	return nil
}
