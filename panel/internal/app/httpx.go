// Package app 组装 HTTP 路由、中间件与各功能模块处理器。
package app

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
)

// APIError 统一错误体。
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WriteJSON 写 JSON 响应。
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v == nil {
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

// WriteError 写统一错误体。
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, map[string]any{"error": APIError{Code: code, Message: message}})
}

// DecodeJSON 读取请求体并反序列化，限制最大字节数。
func DecodeJSON(r *http.Request, maxBytes int64, v any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > maxBytes {
		return errors.New("body too large")
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}

// ClientIP 取客户端 IP（用于限速）。
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
