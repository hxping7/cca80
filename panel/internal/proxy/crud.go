package proxy

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"firerouter-panel/internal/store"
)

var _ = context.Background

// ParseLinks 从文本批量解析节点链接，忽略空行/注释/无法识别行。
func ParseLinks(text string) []Node {
	var nodes []Node
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		n, err := ParseLink(line)
		if err != nil {
			continue
		}
		if err := ValidateNode(n); err != nil {
			continue
		}
		nodes = append(nodes, *n)
	}
	return nodes
}

// maybeDecodeBase64 整体为 base64 时解码，否则原样返回。
func maybeDecodeBase64(body string) string {
	body = strings.TrimSpace(body)
	if b, err := base64.RawURLEncoding.DecodeString(body); err == nil {
		return string(b)
	}
	if b, err := base64.URLEncoding.DecodeString(body); err == nil {
		return string(b)
	}
	if b, err := base64.StdEncoding.DecodeString(body); err == nil {
		return string(b)
	}
	return body
}

// fetchSubscription 拉取订阅内容（≤2MB，10s，≤3 次重定向）。
func fetchSubscription(ctx context.Context, subURL string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, subURL, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20+1))
	if err != nil {
		return "", err
	}
	if int64(len(raw)) > 2<<20 {
		return "", fmt.Errorf("订阅内容超过 2MB")
	}
	return maybeDecodeBase64(string(raw)), nil
}

// ImportContent 从原始文本/base64 导入订阅节点。
func (s *Service) ImportContent(name, content string) (*Subscription, []Node, error) {
	nodes := ParseLinks(maybeDecodeBase64(content))
	if len(nodes) == 0 {
		return nil, nil, fmt.Errorf("no_nodes")
	}
	sub := Subscription{
		ID:        store.NewID(),
		Name:      name,
		URL:       "",
		NodeCount: len(nodes),
		UpdatedAt: store.NowRFC3339(),
	}
	s.store.Update(func(d *store.Data) {
		d.Proxy.Subscriptions = append(d.Proxy.Subscriptions, sub)
		for i := range nodes {
			nodes[i].ID = store.NewID()
			nodes[i].SubscriptionID = sub.ID
			nodes[i].UpdatedAt = store.NowRFC3339()
			d.Proxy.Nodes = append(d.Proxy.Nodes, nodes[i])
		}
	})
	return &sub, nodes, nil
}

// ImportURL 拉取并导入订阅；同 URL 覆盖该订阅旧节点。
func (s *Service) ImportURL(ctx context.Context, name, subURL string) (*Subscription, []Node, error) {
	subURL = strings.TrimSpace(subURL)
	if !strings.HasPrefix(subURL, "http://") && !strings.HasPrefix(subURL, "https://") {
		return nil, nil, fmt.Errorf("订阅 URL 必须为 http/https")
	}
	content, err := fetchSubscription(ctx, subURL)
	if err != nil {
		s.store.Update(func(d *store.Data) {
			for i := range d.Proxy.Subscriptions {
				if d.Proxy.Subscriptions[i].URL == subURL {
					d.Proxy.Subscriptions[i].LastError = err.Error()
					d.Proxy.Subscriptions[i].UpdatedAt = store.NowRFC3339()
					return
				}
			}
			d.Proxy.Subscriptions = append(d.Proxy.Subscriptions, Subscription{
				ID: store.NewID(), Name: name, URL: subURL, LastError: err.Error(),
				UpdatedAt: store.NowRFC3339(),
			})
		})
		sub := Subscription{URL: subURL, LastError: err.Error()}
		return &sub, []Node{}, nil
	}
	nodes := ParseLinks(content)

	var sub Subscription
	err = s.store.Update(func(d *store.Data) {
		// 查找同 URL 订阅
		idx := -1
		for i := range d.Proxy.Subscriptions {
			if d.Proxy.Subscriptions[i].URL == subURL {
				idx = i
			}
		}
		if idx < 0 {
			sub = Subscription{ID: store.NewID(), Name: name, URL: subURL}
			d.Proxy.Subscriptions = append(d.Proxy.Subscriptions, sub)
		} else {
			sub = d.Proxy.Subscriptions[idx]
			if name != "" {
				sub.Name = name
			}
			d.Proxy.Subscriptions[idx] = sub
		}
		// 覆盖旧节点
		kept := d.Proxy.Nodes[:0]
		for _, n := range d.Proxy.Nodes {
			if n.SubscriptionID != sub.ID {
				kept = append(kept, n)
			}
		}
		d.Proxy.Nodes = kept
		for i := range nodes {
			nodes[i].ID = store.NewID()
			nodes[i].SubscriptionID = sub.ID
			nodes[i].UpdatedAt = store.NowRFC3339()
			d.Proxy.Nodes = append(d.Proxy.Nodes, nodes[i])
		}
		for i := range d.Proxy.Subscriptions {
			if d.Proxy.Subscriptions[i].ID == sub.ID {
				d.Proxy.Subscriptions[i].NodeCount = len(nodes)
				d.Proxy.Subscriptions[i].LastError = ""
				d.Proxy.Subscriptions[i].UpdatedAt = store.NowRFC3339()
				sub = d.Proxy.Subscriptions[i]
			}
		}
	})
	if len(nodes) == 0 {
		return &sub, []Node{}, fmt.Errorf("no_nodes")
	}
	return &sub, nodes, err
}

// Refresh 刷新订阅：同 URL 覆盖旧节点。
func (s *Service) Refresh(ctx context.Context, id string) (*Subscription, []Node, error) {
	var sub Subscription
	found := false
	s.store.View(func(d *store.Data) {
		for i := range d.Proxy.Subscriptions {
			if d.Proxy.Subscriptions[i].ID == id {
				sub = d.Proxy.Subscriptions[i]
				found = true
			}
		}
	})
	if !found {
		return nil, nil, fmt.Errorf("subscription_not_found")
	}
	content, err := fetchSubscription(ctx, sub.URL)
	if err != nil {
		s.store.Update(func(d *store.Data) {
			for i := range d.Proxy.Subscriptions {
				if d.Proxy.Subscriptions[i].ID == id {
					d.Proxy.Subscriptions[i].LastError = err.Error()
				}
			}
		})
		return &sub, []Node{}, err
	}
	nodes := ParseLinks(content)
	s.store.Update(func(d *store.Data) {
		// 删除旧节点
		kept := d.Proxy.Nodes[:0]
		for _, n := range d.Proxy.Nodes {
			if n.SubscriptionID != id {
				kept = append(kept, n)
			}
		}
		d.Proxy.Nodes = kept
		for i := range nodes {
			nodes[i].ID = store.NewID()
			nodes[i].SubscriptionID = id
			nodes[i].UpdatedAt = store.NowRFC3339()
			d.Proxy.Nodes = append(d.Proxy.Nodes, nodes[i])
		}
		for i := range d.Proxy.Subscriptions {
			if d.Proxy.Subscriptions[i].ID == id {
				d.Proxy.Subscriptions[i].NodeCount = len(nodes)
				d.Proxy.Subscriptions[i].LastError = ""
				d.Proxy.Subscriptions[i].UpdatedAt = store.NowRFC3339()
				sub = d.Proxy.Subscriptions[i]
			}
		}
	})
	return &sub, nodes, nil
}

// DeleteSubscription 删除订阅及其节点。
func (s *Service) DeleteSubscription(id string) error {
	return s.store.Update(func(d *store.Data) {
		subs := d.Proxy.Subscriptions[:0]
		for _, x := range d.Proxy.Subscriptions {
			if x.ID != id {
				subs = append(subs, x)
			}
		}
		d.Proxy.Subscriptions = subs
		nodes := d.Proxy.Nodes[:0]
		for _, n := range d.Proxy.Nodes {
			if n.SubscriptionID != id {
				nodes = append(nodes, n)
			} else if d.Proxy.ActiveNodeID == n.ID {
				d.Proxy.ActiveNodeID = ""
			}
		}
		d.Proxy.Nodes = nodes
	})
}

// AddNode 添加手动节点（link 或字段）。
func (s *Service) AddNode(n *Node) (*Node, error) {
	if n.RawLink != "" {
		parsed, err := ParseLink(n.RawLink)
		if err != nil {
			return nil, err
		}
		*n = *parsed
	}
	if err := ValidateNode(n); err != nil {
		return nil, err
	}
	n.ID = store.NewID()
	n.UpdatedAt = store.NowRFC3339()
	s.store.Update(func(d *store.Data) { d.Proxy.Nodes = append(d.Proxy.Nodes, *n) })
	return n, nil
}

// UpdateNode 更新节点。
func (s *Service) UpdateNode(id string, n *Node) (*Node, error) {
	var out *Node
	err := s.store.Update(func(d *store.Data) {
		for i := range d.Proxy.Nodes {
			if d.Proxy.Nodes[i].ID == id {
				n.ID = id
				n.SubscriptionID = d.Proxy.Nodes[i].SubscriptionID
				n.UpdatedAt = store.NowRFC3339()
				if err := ValidateNode(n); err != nil {
					return
				}
				d.Proxy.Nodes[i] = *n
				out = &d.Proxy.Nodes[i]
			}
		}
	})
	if out == nil {
		return nil, fmt.Errorf("node_not_found")
	}
	return out, err
}

// DeleteNode 删除节点。
func (s *Service) DeleteNode(id string) error {
	return s.store.Update(func(d *store.Data) {
		nodes := d.Proxy.Nodes[:0]
		for _, n := range d.Proxy.Nodes {
			if n.ID != id {
				nodes = append(nodes, n)
			}
		}
		d.Proxy.Nodes = nodes
		if d.Proxy.ActiveNodeID == id {
			d.Proxy.ActiveNodeID = ""
		}
	})
}

// Activate 激活节点。
func (s *Service) Activate(id string) error {
	found := false
	err := s.store.Update(func(d *store.Data) {
		for _, n := range d.Proxy.Nodes {
			if n.ID == id {
				found = true
				d.Proxy.ActiveNodeID = id
			}
		}
	})
	if !found {
		return fmt.Errorf("node_not_found")
	}
	return err
}

// AddRule 添加规则。
func (s *Service) AddRule(r *Rule) (*Rule, error) {
	if err := ValidateRule(r); err != nil {
		return nil, err
	}
	r.ID = store.NewID()
	s.store.Update(func(d *store.Data) { d.Proxy.Rules = append(d.Proxy.Rules, *r) })
	return r, nil
}

// UpdateRule 更新规则。
func (s *Service) UpdateRule(id string, r *Rule) (*Rule, error) {
	r.ID = id
	if err := ValidateRule(r); err != nil {
		return nil, err
	}
	var out *Rule
	err := s.store.Update(func(d *store.Data) {
		for i := range d.Proxy.Rules {
			if d.Proxy.Rules[i].ID == id {
				d.Proxy.Rules[i] = *r
				out = &d.Proxy.Rules[i]
			}
		}
	})
	if out == nil {
		return nil, fmt.Errorf("rule_not_found")
	}
	return out, err
}

// DeleteRule 删除规则。
func (s *Service) DeleteRule(id string) error {
	return s.store.Update(func(d *store.Data) {
		rules := d.Proxy.Rules[:0]
		for _, r := range d.Proxy.Rules {
			if r.ID != id {
				rules = append(rules, r)
			}
		}
		d.Proxy.Rules = rules
	})
}

// RuleList 返回规则列表；空库返回 [] 而不是 null。
func (s *Service) RuleList() []Rule {
	var out []Rule
	s.store.View(func(d *store.Data) { out = d.Proxy.Rules })
	if out == nil {
		return []Rule{}
	}
	return out
}

// NodeList 返回节点列表；空库返回 [] 而不是 null。
func (s *Service) NodeList() []Node {
	var out []Node
	s.store.View(func(d *store.Data) { out = d.Proxy.Nodes })
	if out == nil {
		return []Node{}
	}
	return out
}

// SubList 返回订阅列表；空库返回 [] 而不是 null。
func (s *Service) SubList() []Subscription {
	var out []Subscription
	s.store.View(func(d *store.Data) { out = d.Proxy.Subscriptions })
	if out == nil {
		return []Subscription{}
	}
	return out
}

