// Package boardprofile 提供编译期注入的板级 profile 摘要。
//
// 构建脚本通过 -ldflags -X firerouter-iot/internal/boardprofile.BuildProfileB64=...
// 注入 boards/<id>/profile.json 的 Base64 内容；平台代码只读取这里暴露的
// 通用字段（板型 id、蓝牙能力与默认 HCI），不在源码中绑定具体板子。
package boardprofile

import (
	"encoding/base64"
	"encoding/json"
	"strings"
)

// BuildProfileB64 由构建脚本注入。
var BuildProfileB64 string

// Profile 是 IoT 网关关心的板级 profile 子集。
type Profile struct {
	ID        string `json:"id"`
	Arch      string `json:"arch"`
	Features  struct {
		Bluetooth bool `json:"bluetooth"`
	} `json:"features"`
	Bluetooth struct {
		Enabled bool   `json:"enabled"`
		HCI     string `json:"hci"`
	} `json:"bluetooth"`
}

// Builtin 返回编译期注入的 profile；缺失或非法时回退 cubieboard4 兼容默认值。
func Builtin() Profile {
	if raw := strings.TrimSpace(BuildProfileB64); raw != "" {
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
			var p Profile
			if err := json.Unmarshal(decoded, &p); err == nil && strings.TrimSpace(p.ID) != "" {
				return p
			}
		}
	}
	p := Profile{ID: "cubieboard4", Arch: "armv7"}
	p.Features.Bluetooth = true
	p.Bluetooth.Enabled = true
	p.Bluetooth.HCI = "auto"
	return p
}

// BLEDefaults 返回默认的 BLE 启用状态与 HCI 名。
func BLEDefaults() (enabled bool, hci string) {
	p := Builtin()
	enabled = p.Features.Bluetooth && p.Bluetooth.Enabled
	hci = strings.TrimSpace(p.Bluetooth.HCI)
	if hci == "" || hci == "auto" {
		hci = "hci0"
	}
	return enabled, hci
}
