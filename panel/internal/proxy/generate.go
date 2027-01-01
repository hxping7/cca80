package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"firerouter-panel/internal/store"
)

// CoreConfig 单个核心配置预览。
type CoreConfig struct {
	Path      string         `json:"path"`
	Config    map[string]any `json:"config"`
	XrayError string         `json:"xray_error,omitempty"`
}

// Preview 配置生成预览。
type Preview struct {
	SelectedCore string                 `json:"selected_core"`
	Configs      map[string]CoreConfig  `json:"configs"`
}

// Generate 生成双核心配置并落盘到 proxy/configs。
func (s *Service) Generate() (*Preview, error) {
	active := s.ActiveNode()
	if active == nil {
		return nil, fmt.Errorf("no_active_node")
	}
	var d store.ProxyState
	s.store.View(func(data *store.Data) { d = data.Proxy })
	cores := s.DetectCores()
	selected := s.resolveCore(d.Core, cores)

	sbCfg, err := buildSingBox(active, d.Rules, d.RoutingMode, d.SocksPort, d.HTTPPort)
	if err != nil {
		return nil, err
	}
	xrayCfg, xrayErr := buildXray(active, d.Rules, d.RoutingMode, d.SocksPort, d.HTTPPort)

	preview := &Preview{
		SelectedCore: selected,
		Configs: map[string]CoreConfig{
			"sing_box": {Path: s.configPath("sing-box.json"), Config: sbCfg},
		},
	}
	if xrayErr == nil {
		preview.Configs["xray"] = CoreConfig{Path: s.configPath("xray.json"), Config: xrayCfg}
	} else if errors.Is(xrayErr, ErrXrayUnsupported) {
		preview.Configs["xray"] = CoreConfig{Path: s.configPath("xray.json"), XrayError: "xray_unsupported_protocol"}
	} else {
		return nil, xrayErr
	}

	if err := s.writeConfig(preview.Configs["sing_box"].Path, sbCfg); err != nil {
		return nil, err
	}
	if xrayErr == nil {
		if err := s.writeConfig(preview.Configs["xray"].Path, xrayCfg); err != nil {
			return nil, err
		}
	} else {
		// xray 不支持当前协议：删除旧的 xray.json，避免残留过期配置
		_ = os.Remove(preview.Configs["xray"].Path)
	}
	return preview, nil
}

func (s *Service) configPath(name string) string {
	return filepath.Join(s.dataDir, "proxy", "configs", name)
}

func (s *Service) runtimeConfigPath() string {
	return filepath.Join(s.dataDir, "proxy", "runtime", "config.json")
}

func (s *Service) writeConfig(path string, cfg map[string]any) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "cfg.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o600)
	tmp.Close()
	return os.Rename(tmpName, path)
}

// CoreNotInstalledError 核心未安装。
type CoreNotInstalledError struct{ Pref string }

func (e *CoreNotInstalledError) Error() string { return "core_not_installed" }

type statusEnvelope struct {
	Status Status `json:"status"`
}

// Start 生成运行配置并通过 helper 启动代理。
func (s *Service) Start(ctx context.Context) (Status, error) {
	active := s.ActiveNode()
	if active == nil {
		return Status{}, fmt.Errorf("no_active_node")
	}
	var d store.ProxyState
	s.store.View(func(data *store.Data) { d = data.Proxy })
	cores := s.DetectCores()
	selected := s.resolveCore(d.Core, cores)
	if selected == "" {
		return Status{}, &CoreNotInstalledError{}
	}

	var cfg map[string]any
	var err error
	if selected == "sing-box" {
		cfg, err = buildSingBox(active, d.Rules, d.RoutingMode, d.SocksPort, d.HTTPPort)
	} else {
		cfg, err = buildXray(active, d.Rules, d.RoutingMode, d.SocksPort, d.HTTPPort)
	}
	if err != nil {
		return Status{}, err
	}
	if err := s.writeConfig(s.runtimeConfigPath(), cfg); err != nil {
		return Status{}, err
	}

	var env statusEnvelope
	if err := s.helper.Call(ctx, &env, "proxy-start", "--core", selected, "--config", s.runtimeConfigPath()); err != nil {
		return Status{}, err
	}
	out := env.Status
	out.ActiveNodeID = d.ActiveNodeID
	s.status = out
	return out, nil
}

// Stop 通过 helper 停止代理。
func (s *Service) Stop(ctx context.Context) (Status, error) {
	var env statusEnvelope
	if err := s.helper.Call(ctx, &env, "proxy-stop"); err != nil {
		s.status = Status{Running: false, LastError: err.Error(), UpdatedAt: store.NowRFC3339()}
		return s.status, err
	}
	s.status = env.Status
	return env.Status, nil
}

// Restart 重启代理。
func (s *Service) Restart(ctx context.Context) (Status, error) {
	if _, err := s.Stop(ctx); err != nil {
		return Status{}, err
	}
	return s.Start(ctx)
}

// Status 查询代理运行状态；helper 不可用时优雅降级。
func (s *Service) Status(ctx context.Context) Status {
	if !s.helper.Available() {
		return Status{Running: false, LastError: "helper unavailable", UpdatedAt: store.NowRFC3339()}
	}
	var env statusEnvelope
	if err := s.helper.Call(ctx, &env, "proxy-status"); err != nil {
		return Status{Running: false, LastError: err.Error(), UpdatedAt: store.NowRFC3339()}
	}
	out := env.Status
	if out.UpdatedAt == "" {
		out.UpdatedAt = store.NowRFC3339()
	}
	s.status = out
	return out
}
