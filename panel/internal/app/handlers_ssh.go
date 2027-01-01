package app

import (
	"errors"
	"net/http"
	"strings"

	"firerouter-panel/internal/helper"
	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/sshcfg"
)

func writeSSHError(w http.ResponseWriter, err error) {
	if errors.Is(err, helperclient.ErrUnavailable) {
		WriteError(w, http.StatusBadGateway, "helper_unavailable", "helper 不可用："+err.Error())
		return
	}
	var he *helperclient.HelperError
	if errors.As(err, &he) {
		status := http.StatusBadGateway
		switch he.Code {
		case "invalid_argument", "ssh_invalid_key":
			status = http.StatusBadRequest
		case "ssh_key_not_found":
			status = http.StatusNotFound
		case "ssh_unsupported", "ssh_validation_failed", "ssh_apply_failed", "ssh_service_failed", "ssh_password_failed":
			status = http.StatusConflict
		}
		WriteError(w, status, he.Code, he.Message)
		return
	}
	WriteError(w, http.StatusInternalServerError, "ssh_error", err.Error())
}

func writeSSHMutation(w http.ResponseWriter, res *sshcfg.Result, err error) {
	if err != nil {
		writeSSHError(w, err)
		return
	}
	payload := map[string]any{
		"ok":      true,
		"status":  res.Status,
		"message": res.Message,
	}
	if res.Added > 0 || res.Skipped > 0 {
		payload["added"] = res.Added
		payload["skipped"] = res.Skipped
	}
	if res.Removed > 0 {
		payload["removed"] = res.Removed
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (a *App) handleSSHStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.ssh.Status(r.Context())
	if err != nil {
		writeSSHError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

type sshConfigReq struct {
	Port                   int    `json:"port"`
	PermitRootLogin        string `json:"permit_root_login"`
	PasswordAuthentication *bool  `json:"password_authentication"`
	PubkeyAuthentication   *bool  `json:"pubkey_authentication"`
}

func (a *App) handleSSHConfigPut(w http.ResponseWriter, r *http.Request) {
	var req sshConfigReq
	if err := DecodeJSON(r, 16<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if err := helper.ValidateSSHPort(req.Port); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	permit, err := helper.NormalizePermitRootLogin(req.PermitRootLogin)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if req.PasswordAuthentication == nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "缺少 password_authentication")
		return
	}
	if req.PubkeyAuthentication == nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "缺少 pubkey_authentication")
		return
	}
	res, err := a.ssh.SetConfig(r.Context(), req.Port, permit, *req.PasswordAuthentication, *req.PubkeyAuthentication)
	writeSSHMutation(w, res, err)
}

type sshKeyAddReq struct {
	Key string `json:"key"`
}

func (a *App) handleSSHKeyAdd(w http.ResponseWriter, r *http.Request) {
	var req sshKeyAddReq
	if err := DecodeJSON(r, 128<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	keyText := strings.TrimSpace(req.Key)
	if keyText == "" {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "请粘贴 SSH 公钥内容")
		return
	}
	if err := helper.ValidateAuthorizedKeysInput(keyText); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.ssh.AddAuthorizedKeys(r.Context(), keyText)
	writeSSHMutation(w, res, err)
}

type sshKeyRemoveReq struct {
	Fingerprint string `json:"fingerprint"`
}

func (a *App) handleSSHKeyRemove(w http.ResponseWriter, r *http.Request) {
	var req sshKeyRemoveReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	fp := strings.TrimSpace(req.Fingerprint)
	if err := helper.ValidateSSHKeyFingerprint(fp); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.ssh.RemoveAuthorizedKey(r.Context(), fp)
	writeSSHMutation(w, res, err)
}

type sshServiceReq struct {
	Action string `json:"action"`
}

var sshAllowedActions = map[string]bool{
	"start": true, "stop": true, "restart": true, "enable": true, "disable": true,
}

func (a *App) handleSSHService(w http.ResponseWriter, r *http.Request) {
	var req sshServiceReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !sshAllowedActions[action] {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "action 仅支持 start/stop/restart/enable/disable")
		return
	}
	res, err := a.ssh.ServiceAction(r.Context(), action)
	writeSSHMutation(w, res, err)
}

type sshRootPasswordReq struct {
	Password string `json:"password"`
}

func (a *App) handleSSHRootPassword(w http.ResponseWriter, r *http.Request) {
	var req sshRootPasswordReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if err := helper.ValidateRootPassword(req.Password); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.ssh.SetRootPassword(r.Context(), req.Password)
	writeSSHMutation(w, res, err)
}
