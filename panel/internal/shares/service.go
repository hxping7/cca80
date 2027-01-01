// Package shares 封装面板对 root helper 的「共享管理」调用（统一 Samba / WebDAV 配置）。
package shares

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/sharecfg"
)

// Result 是共享写操作返回给上层的结果。
type Result struct {
	Status  *sharecfg.Status `json:"status"`
	Message string           `json:"message"`
}

// Service 串行化面板触发的共享配置变更，避免并发写 config.json / smb.conf。
type Service struct {
	hc *helperclient.Client
	mu sync.Mutex
}

func New(hc *helperclient.Client) *Service { return &Service{hc: hc} }

func (s *Service) Status(ctx context.Context) (*sharecfg.Status, error) {
	var out struct {
		Status *sharecfg.Status `json:"status"`
	}
	if err := s.hc.Call(ctx, &out, "share-status"); err != nil {
		return nil, err
	}
	if out.Status == nil {
		return nil, fmt.Errorf("helper share-status 返回缺少 status")
	}
	return out.Status, nil
}

func (s *Service) callMutation(ctx context.Context, subcmd string, args ...string) (*Result, error) {
	var out struct {
		Status  *sharecfg.Status `json:"status"`
		Message string           `json:"message"`
	}
	if err := s.hc.Call(ctx, &out, subcmd, args...); err != nil {
		return nil, err
	}
	return &Result{Status: out.Status, Message: out.Message}, nil
}

func (s *Service) SetSettings(ctx context.Context, st sharecfg.Settings) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callMutation(ctx, "share-settings-set",
		"--samba-enabled", strconv.FormatBool(st.SambaEnabled),
		"--webdav-enabled", strconv.FormatBool(st.WebDAVEnabled),
		"--webdav-port", strconv.Itoa(st.WebDAVPort),
	)
}

func (s *Service) CreateUser(ctx context.Context, username, password string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callMutation(ctx, "share-user-set",
		"--username", username,
		"--create", "true",
		"--password-b64", base64.StdEncoding.EncodeToString([]byte(password)),
	)
}

// UpdateUser 修改已有用户；password 为空表示不改密码。
func (s *Service) UpdateUser(ctx context.Context, username, password string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	args := []string{"--username", username, "--create", "false"}
	if password != "" {
		args = append(args, "--password-b64", base64.StdEncoding.EncodeToString([]byte(password)))
	}
	return s.callMutation(ctx, "share-user-set", args...)
}

func (s *Service) DeleteUser(ctx context.Context, username string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callMutation(ctx, "share-user-delete", "--username", username)
}

func aclJSON(acl map[string]string) string {
	if acl == nil {
		acl = map[string]string{}
	}
	b, _ := json.Marshal(acl)
	return base64.StdEncoding.EncodeToString(b)
}

func (s *Service) SaveShare(ctx context.Context, id, name, path, comment string, acl map[string]string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callMutation(ctx, "share-set",
		"--id", id,
		"--name", name,
		"--path", path,
		"--comment-b64", base64.StdEncoding.EncodeToString([]byte(comment)),
		"--acl-b64", aclJSON(acl),
	)
}

func (s *Service) DeleteShare(ctx context.Context, id string) (*Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callMutation(ctx, "share-delete", "--id", id)
}
