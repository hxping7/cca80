// Package bluetooth 通过 helper 封装蓝牙状态、电源、扫描与配对/连接操作。
package bluetooth

import (
	"context"
	"strconv"
	"sync"

	"firerouter-panel/internal/helperclient"
)

// Status 蓝牙状态。
type Status struct {
	Available   bool   `json:"available"`
	Powered     bool   `json:"powered"`
	Discovering bool   `json:"discovering"`
	Address     string `json:"address"`
	Name        string `json:"name"`
	HCI         string `json:"hci"`
	Paired      bool   `json:"paired,omitempty"`
	Error       string `json:"error,omitempty"`
}

// Device 蓝牙设备。
type Device struct {
	MAC       string `json:"mac"`
	Name      string `json:"name"`
	Paired    bool   `json:"paired"`
	Connected bool   `json:"connected"`
}

// OperationResult 蓝牙配对/连接/断开/移除操作结果。
type OperationResult struct {
	Devices []Device `json:"devices"`
	Status  Status   `json:"status"`
	Message string   `json:"message,omitempty"`
}

// Service 蓝牙服务。
type Service struct {
	opMu   sync.Mutex // 串行化 Power/Scan/Pair/Connect/Disconnect/Remove，避免 bluetoothctl 并发冲突
	mu     sync.Mutex
	helper *helperclient.Client
	cache  []Device
}

// New 构造蓝牙服务。
func New(hc *helperclient.Client) *Service {
	return &Service{helper: hc}
}

// Status 读取蓝牙状态。helper 不可用时返回 available:false 而非报错。
func (s *Service) Status(ctx context.Context) (Status, error) {
	var out struct {
		Status Status `json:"status"`
	}
	if err := s.helper.Call(ctx, &out, "bt-status"); err != nil {
		if err == helperclient.ErrUnavailable {
			return Status{Available: false, HCI: "hci0", Error: "helper_unavailable"}, nil
		}
		return Status{Available: false, HCI: "hci0", Error: err.Error()}, nil
	}
	if out.Status.HCI == "" {
		out.Status.HCI = "hci0"
	}
	return out.Status, nil
}

// Power 开关蓝牙电源。
func (s *Service) Power(ctx context.Context, on bool) (Status, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	v := "false"
	if on {
		v = "true"
	}
	var out struct {
		Status Status `json:"status"`
	}
	if err := s.helper.Call(ctx, &out, "bt-power", "--on", v); err != nil {
		return Status{}, err
	}
	return out.Status, nil
}

// Scan 扫描蓝牙设备，seconds 3–15。
func (s *Service) Scan(ctx context.Context, seconds int) ([]Device, Status, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	var out struct {
		Devices []Device `json:"devices"`
		Status  Status   `json:"status"`
	}
	if err := s.helper.Call(ctx, &out, "bt-scan", "--seconds", strconv.Itoa(seconds)); err != nil {
		return nil, Status{}, err
	}
	devs := out.Devices
	if devs == nil {
		devs = []Device{}
	}
	s.mu.Lock()
	s.cache = devs
	s.mu.Unlock()
	return devs, out.Status, nil
}

// Pair 配对蓝牙设备（成功后 helper 自动 trust）。
func (s *Service) Pair(ctx context.Context, mac string) (OperationResult, error) {
	return s.operation(ctx, "bt-pair", mac)
}

// Connect 连接已配对蓝牙设备。
func (s *Service) Connect(ctx context.Context, mac string) (OperationResult, error) {
	return s.operation(ctx, "bt-connect", mac)
}

// Disconnect 断开已连接蓝牙设备。
func (s *Service) Disconnect(ctx context.Context, mac string) (OperationResult, error) {
	return s.operation(ctx, "bt-disconnect", mac)
}

// Remove 移除配对（取消配对）。
func (s *Service) Remove(ctx context.Context, mac string) (OperationResult, error) {
	return s.operation(ctx, "bt-remove", mac)
}

func (s *Service) operation(ctx context.Context, subcmd, mac string) (OperationResult, error) {
	s.opMu.Lock()
	defer s.opMu.Unlock()
	var out OperationResult
	if err := s.helper.Call(ctx, &out, subcmd, "--mac", mac); err != nil {
		return OperationResult{}, err
	}
	if out.Devices == nil {
		out.Devices = []Device{}
	}
	s.mu.Lock()
	s.cache = out.Devices
	s.mu.Unlock()
	return out, nil
}

// Devices 返回缓存设备列表。
func (s *Service) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		return []Device{}
	}
	return s.cache
}
