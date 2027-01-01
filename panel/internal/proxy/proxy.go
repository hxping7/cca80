// Package proxy 实现代理订阅、节点、规则、双核心配置生成与启停。
package proxy

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

// Node 别名，便于 handler 引用。
type Node = store.Node

// Rule 别名。
type Rule = store.Rule

// Subscription 别名。
type Subscription = store.Subscription

// CoreInfo 核心探测结果。
type CoreInfo struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version"`
}

// Status 代理运行状态。
type Status struct {
	Running      bool   `json:"running"`
	Core         string `json:"core"`
	CorePath     string `json:"core_path"`
	PID          int    `json:"pid"`
	ActiveNodeID string `json:"active_node_id"`
	LastError    string `json:"last_error"`
	UpdatedAt    string `json:"updated_at"`
}

// Service 代理服务。
type Service struct {
	mu      sync.Mutex
	store   *store.Store
	helper  *helperclient.Client
	dataDir string
	status  Status
}

// New 构造代理服务。
func New(st *store.Store, hc *helperclient.Client, dataDir string) *Service {
	return &Service{store: st, helper: hc, dataDir: dataDir}
}

func atoi(s string) (int, error) { return strconv.Atoi(strings.TrimSpace(s)) }

func strconvItoa(i int) string { return strconv.Itoa(i) }

// Overview 汇总概览。空库时所有集合字段也返回 []，避免前端拿到 null 后渲染失败。
func (s *Service) Overview() map[string]any {
	var d store.ProxyState
	s.store.View(func(data *store.Data) { d = data.Proxy })
	subs := d.Subscriptions
	if subs == nil {
		subs = []Subscription{}
	}
	nodes := d.Nodes
	if nodes == nil {
		nodes = []Node{}
	}
	rules := d.Rules
	if rules == nil {
		rules = []Rule{}
	}
	cores := s.DetectCores()
	selected := s.resolveCore(d.Core, cores)
	st := s.Status(context.Background())
	st.ActiveNodeID = d.ActiveNodeID
	return map[string]any{
		"subscriptions":  subs,
		"nodes":          nodes,
		"active_node_id": d.ActiveNodeID,
		"routing_mode":   d.RoutingMode,
		"core":           d.Core,
		"socks_port":     d.SocksPort,
		"http_port":      d.HTTPPort,
		"rules":          rules,
		"cores":          cores,
		"core_selected":  selected,
		"status":         st,
	}
}

// DetectCores 探测已安装核心。
func (s *Service) DetectCores() map[string]CoreInfo {
	return map[string]CoreInfo{
		"xray":     detectCore("xray"),
		"sing_box": detectCore("sing-box"),
	}
}

func (s *Service) resolveCore(pref string, cores map[string]CoreInfo) string {
	switch pref {
	case "sing-box", "sing_box":
		if cores["sing_box"].Installed {
			return "sing-box"
		}
	case "xray":
		if cores["xray"].Installed {
			return "xray"
		}
	}
	// auto：sing-box 优先，其次 xray
	if cores["sing_box"].Installed {
		return "sing-box"
	}
	if cores["xray"].Installed {
		return "xray"
	}
	return ""
}

// Settings 更新设置并校验。
func (s *Service) Settings(routingMode, core string, socksPort, httpPort int) error {
	if routingMode != "" {
		if routingMode != "rule" && routingMode != "direct" && routingMode != "global" {
			return fmt.Errorf("routing_mode 非法")
		}
	}
	if core != "" && core != "auto" && core != "sing-box" && core != "xray" {
		return fmt.Errorf("core 非法")
	}
	if socksPort != 0 && (socksPort < 1024 || socksPort > 65535) {
		return fmt.Errorf("socks 端口需在 1024–65535")
	}
	if httpPort != 0 && (httpPort < 1024 || httpPort > 65535) {
		return fmt.Errorf("http 端口需在 1024–65535")
	}
	if socksPort != 0 && httpPort != 0 && socksPort == httpPort {
		return fmt.Errorf("socks 与 http 端口不能相同")
	}
	return s.store.Update(func(d *store.Data) {
		if routingMode != "" {
			d.Proxy.RoutingMode = routingMode
		}
		if core != "" {
			d.Proxy.Core = core
		}
		if socksPort != 0 {
			d.Proxy.SocksPort = socksPort
		}
		if httpPort != 0 {
			d.Proxy.HTTPPort = httpPort
		}
	})
}

// findNode 在锁外辅助。
func findNode(nodes []Node, id string) *Node {
	for i := range nodes {
		if nodes[i].ID == id {
			return &nodes[i]
		}
	}
	return nil
}

// ActiveNode 返回当前激活节点。
func (s *Service) ActiveNode() *Node {
	var d store.ProxyState
	s.store.View(func(data *store.Data) { d = data.Proxy })
	return findNode(d.Nodes, d.ActiveNodeID)
}
