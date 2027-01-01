package music

import (
	"context"
	"os/exec"
	"runtime"
	"time"

	"firerouter-panel/internal/store"
)

// BTOutput 蓝牙输出能力。
type BTOutput struct {
	Available bool   `json:"available"`
	Powered   bool   `json:"powered"`
	Address   string `json:"address"`
	A2DPReady bool   `json:"a2dp_ready"`
	Note      string `json:"note"`
}

// Outputs 输出能力探测结果。
type Outputs struct {
	Mode    string   `json:"mode"`
	Modes   []string `json:"modes"`
	Browser struct {
		Available bool `json:"available"`
	} `json:"browser"`
	USB struct {
		Available bool     `json:"available"`
		Cards     []string `json:"cards"`
		Devices   []string `json:"devices"`
	} `json:"usb"`
	Bluetooth   BTOutput `json:"bluetooth"`
	LocalPlayer struct {
		Installed bool   `json:"installed"`
		Path      string `json:"path"`
		Note      string `json:"note"`
	} `json:"local_player"`
}

// Outputs 探测当前输出能力。
func (s *Service) Outputs(ctx context.Context) Outputs {
	var out Outputs
	var mode string
	s.store.View(func(d *store.Data) { mode = d.OutputMode })
	out.Mode = mode
	out.Modes = []string{"browser", "usb", "bluetooth"}
	out.Browser.Available = true

	cards, devices := detectUSBCards()
	out.USB.Available = len(cards) > 0
	out.USB.Cards = cards
	out.USB.Devices = devices

	out.Bluetooth = s.detectBluetooth(ctx)

	if p, err := exec.LookPath("mpv"); err == nil {
		out.LocalPlayer.Installed = true
		out.LocalPlayer.Path = p
	} else {
		out.LocalPlayer.Note = "未安装 mpv，仅支持浏览器播放；USB/蓝牙本机直出需安装 mpv 与对应 ALSA/A2DP sink"
	}
	return out
}

func (s *Service) detectBluetooth(ctx context.Context) BTOutput {
	if s.helper == nil || !s.helper.Available() {
		return BTOutput{Available: false, Note: "helper_unavailable"}
	}
	var env struct {
		Status struct {
			Available   bool   `json:"available"`
			Powered     bool   `json:"powered"`
			Address     string `json:"address"`
			Discovering bool   `json:"discovering"`
			Error       string `json:"error"`
		} `json:"status"`
	}
	if err := s.helper.Call(ctx, &env, "bt-status"); err != nil {
		return BTOutput{Available: false, Note: err.Error()}
	}
	st := env.Status
	note := st.Error
	if !st.Available && note == "" {
		note = "控制器不可用或固件未加载"
	}
	return BTOutput{
		Available: st.Available, Powered: st.Powered, Address: st.Address,
		A2DPReady: st.Powered && st.Address != "", Note: note,
	}
}

// SetMode 持久化输出模式偏好。
func (s *Service) SetMode(mode string) error {
	if mode != "browser" && mode != "usb" && mode != "bluetooth" {
		return errInvalidMode
	}
	return s.store.Update(func(d *store.Data) { d.OutputMode = mode })
}

var errInvalidMode = &modeError{"invalid_mode"}

type modeError struct{ s string }

func (e *modeError) Error() string { return e.s }

var _ = runtime.GOOS
var _ = time.Second
