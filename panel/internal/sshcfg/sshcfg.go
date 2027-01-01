// Package sshcfg 封装面板对 root helper 的 SSH 配置调用。
package sshcfg

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"
	"sync"

	"firerouter-panel/internal/helper"
	"firerouter-panel/internal/helperclient"
)

// Result 是 SSH 写操作返回给上层的通用结果。
type Result struct {
	Status  *helper.SSHStatus `json:"status"`
	Message string            `json:"message"`
	Added   int               `json:"added,omitempty"`
	Skipped int               `json:"skipped,omitempty"`
	Removed int               `json:"removed,omitempty"`
}

type helperSSHResult struct {
	Status  *helper.SSHStatus `json:"status"`
	Message string            `json:"message"`
	Added   int               `json:"added"`
	Skipped int               `json:"skipped"`
	Removed int               `json:"removed"`
}

// Service 串行化面板触发的 SSH 变更，避免并发写入 authorized_keys / sshd drop-in。
type Service struct {
	hc *helperclient.Client
	mu sync.Mutex
}

func New(hc *helperclient.Client) *Service {
	return &Service{hc: hc}
}

func (s *Service) Status(ctx context.Context) (*helper.SSHStatus, error) {
	var out struct {
		Status *helper.SSHStatus `json:"status"`
	}
	if err := s.hc.Call(ctx, &out, "ssh-status"); err != nil {
		return nil, err
	}
	if out.Status == nil {
		return nil, fmt.Errorf("helper ssh-status 返回缺少 status")
	}
	return out.Status, nil
}

func (s *Service) SetConfig(ctx context.Context, port int, permitRootLogin string, passwordAuth, pubkeyAuth bool) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out helperSSHResult
	err := s.hc.Call(ctx, &out, "ssh-config-set",
		"--port", strconv.Itoa(port),
		"--permit-root-login", permitRootLogin,
		"--password-auth", strconv.FormatBool(passwordAuth),
		"--pubkey-auth", strconv.FormatBool(pubkeyAuth),
	)
	if err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message}, nil
}

func (s *Service) AddAuthorizedKeys(ctx context.Context, keyText string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keysB64 := base64.StdEncoding.EncodeToString([]byte(keyText))
	var out helperSSHResult
	if err := s.hc.Call(ctx, &out, "ssh-authorized-add", "--keys-b64", keysB64); err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message, Added: out.Added, Skipped: out.Skipped}, nil
}

func (s *Service) RemoveAuthorizedKey(ctx context.Context, fingerprint string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out helperSSHResult
	if err := s.hc.Call(ctx, &out, "ssh-authorized-remove", "--fingerprint", fingerprint); err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message, Removed: out.Removed}, nil
}

func (s *Service) ServiceAction(ctx context.Context, action string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out helperSSHResult
	if err := s.hc.Call(ctx, &out, "ssh-service", "--action", action); err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message}, nil
}

func (s *Service) SetRootPassword(ctx context.Context, password string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pwB64 := base64.StdEncoding.EncodeToString([]byte(password))
	var out helperSSHResult
	if err := s.hc.Call(ctx, &out, "ssh-root-password", "--password-b64", pwB64); err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message}, nil
}
