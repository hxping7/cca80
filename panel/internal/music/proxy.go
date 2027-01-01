package music

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ErrUpstream 上游直播流非 2xx。
var ErrUpstream = errors.New("upstream_error")

// ProxyRadio 反代上游直播流：转发 Content-Type/icy-*，流式 Copy + Flush，
// 响应头超时 12s；客户端断开即取消上游请求。
func (s *Service) ProxyRadio(ctx context.Context, w http.ResponseWriter, radio *Radio) error {
	transport := &http.Transport{ResponseHeaderTimeout: 12 * time.Second}
	client := &http.Client{Transport: transport, Timeout: 0}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, radio.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "firerouter-panel/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: upstream %d", ErrUpstream, resp.StatusCode)
	}
	// 转发相关响应头
	for _, h := range []string{"Content-Type", "Content-Length", "icy-name", "icy-genre", "icy-br", "ice-audio-info"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			return nil
		}
	}
}
