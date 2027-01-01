// Package nathub 保存 NatHub 地址配置并做连通性探测。
package nathub

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"firerouter-panel/internal/store"
)

// EndpointStatus 单个端点探测结果。
type EndpointStatus struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url"`
	Reachable  bool   `json:"reachable"`
	HTTPCode   int    `json:"http_status"`
	LatencyMs  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// Report NatHub 连通性报告。
type Report struct {
	Configured bool           `json:"configured"`
	Web        EndpointStatus `json:"web"`
	API        EndpointStatus `json:"api"`
}

// Service NatHub 服务。
type Service struct {
	store *store.Store
}

// New 构造服务。
func New(st *store.Store) *Service { return &Service{store: st} }

// ValidateURL 校验：为空或 http/https，≤512 字符，无空白。
func ValidateURL(u string) error {
	u = strings.TrimSpace(u)
	if u == "" {
		return nil
	}
	if len(u) > 512 {
		return fmt.Errorf("URL 长度不能超过 512 字符")
	}
	if strings.ContainsAny(u, " \t\r\n") {
		return fmt.Errorf("URL 不能包含空白字符")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return fmt.Errorf("URL 必须以 http:// 或 https:// 开头")
	}
	return nil
}

// Get 返回当前配置。
func (s *Service) Get() store.NathubState {
	var out store.NathubState
	s.store.View(func(d *store.Data) { out = d.Nathub })
	return out
}

// Put 保存配置。
func (s *Service) Put(webURL, apiURL string) (store.NathubState, error) {
	if err := ValidateURL(webURL); err != nil {
		return store.NathubState{}, err
	}
	if err := ValidateURL(apiURL); err != nil {
		return store.NathubState{}, err
	}
	var out store.NathubState
	err := s.store.Update(func(d *store.Data) {
		d.Nathub = store.NathubState{
			WebURL:    strings.TrimSpace(webURL),
			APIURL:    strings.TrimSpace(apiURL),
			UpdatedAt: store.NowRFC3339(),
		}
		out = d.Nathub
	})
	return out, err
}

// Status 探测 web/api 连通性；未配置项 configured:false。
func (s *Service) Status(ctx context.Context) Report {
	cfg := s.Get()
	rep := Report{
		Web: EndpointStatus{URL: cfg.WebURL},
		API: EndpointStatus{URL: cfg.APIURL},
	}
	rep.Web.Configured = cfg.WebURL != ""
	rep.API.Configured = cfg.APIURL != ""
	rep.Configured = rep.Web.Configured || rep.API.Configured

	client := &http.Client{
		Timeout: 3 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	if rep.Web.Configured {
		rep.Web = probe(ctx, client, cfg.WebURL)
		rep.Web.Configured = true
	}
	if rep.API.Configured {
		rep.API = probe(ctx, client, cfg.APIURL)
		rep.API.Configured = true
	}
	return rep
}

func probe(ctx context.Context, client *http.Client, u string) EndpointStatus {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return EndpointStatus{Configured: true, URL: u, Reachable: false, Error: err.Error()}
	}
	resp, err := client.Do(req)
	if err != nil {
		return EndpointStatus{Configured: true, URL: u, Reachable: false, Error: err.Error()}
	}
	defer resp.Body.Close()
	return EndpointStatus{
		Configured: true, URL: u, Reachable: true,
		HTTPCode: resp.StatusCode, LatencyMs: time.Since(start).Milliseconds(),
	}
}
