package proxy

import (
	"context"
	"net"
	"sync"
	"time"
)

// SpeedResult 测速结果。
type SpeedResult struct {
	NodeID   string `json:"node_id"`
	Name     string `json:"name"`
	OK       bool   `json:"ok"`
	LatencyMs int64 `json:"latency_ms"`
	Error    string `json:"error,omitempty"`
}

// Speedtest 对节点 TCP 拨号测速，并发 ≤5，超时 500–10000ms。
func (s *Service) Speedtest(nodeIDs []string, timeoutMs int) []SpeedResult {
	if timeoutMs < 500 {
		timeoutMs = 500
	}
	if timeoutMs > 10000 {
		timeoutMs = 10000
	}
	nodes := s.NodeList()
	targets := map[string]Node{}
	for _, n := range nodes {
		if len(nodeIDs) == 0 {
			targets[n.ID] = n
		} else {
			for _, id := range nodeIDs {
				if n.ID == id {
					targets[n.ID] = n
				}
			}
		}
	}

	results := make([]SpeedResult, 0, len(targets))
	var mu sync.Mutex
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup
	for _, n := range targets {
		wg.Add(1)
		go func(n Node) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			res := SpeedResult{NodeID: n.ID, Name: n.Name}
			start := time.Now()
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(n.Server, itoaStr(n.Port)), time.Duration(timeoutMs)*time.Millisecond)
			if err != nil {
				res.Error = err.Error()
			} else {
				conn.Close()
				res.OK = true
				res.LatencyMs = time.Since(start).Milliseconds()
			}
			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}(n)
	}
	wg.Wait()
	_ = context.Background()
	return results
}

func itoaStr(i int) string {
	return strconvItoa(i)
}
