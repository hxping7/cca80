package app

import (
	"errors"
	"net/http"
	"strings"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/sharecfg"
	"firerouter-panel/internal/shares"
)

func writeSharesError(w http.ResponseWriter, err error) {
	if errors.Is(err, helperclient.ErrUnavailable) {
		WriteError(w, http.StatusBadGateway, "helper_unavailable", "helper 不可用："+err.Error())
		return
	}
	var he *helperclient.HelperError
	if errors.As(err, &he) {
		status := http.StatusBadGateway
		switch he.Code {
		case "invalid_argument", "missing_argument":
			status = http.StatusBadRequest
		case "share_user_not_found", "share_not_found":
			status = http.StatusNotFound
		case "share_user_exists", "share_name_exists", "share_user_conflict",
			"share_path_invalid", "share_validation_failed", "share_apply_failed",
			"share_samba_unsupported", "share_webdav_unsupported":
			status = http.StatusConflict
		}
		WriteError(w, status, he.Code, he.Message)
		return
	}
	WriteError(w, http.StatusInternalServerError, "shares_error", err.Error())
}

func writeSharesMutation(w http.ResponseWriter, res *shares.Result, err error) {
	if err != nil {
		writeSharesError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"status":  res.Status,
		"message": res.Message,
	})
}

func (a *App) handleSharesStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.shares.Status(r.Context())
	if err != nil {
		writeSharesError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

type sharesSettingsReq struct {
	SambaEnabled  *bool `json:"samba_enabled"`
	WebDAVEnabled *bool `json:"webdav_enabled"`
	WebDAVPort    int   `json:"webdav_port"`
}

func (a *App) handleSharesSettingsPut(w http.ResponseWriter, r *http.Request) {
	var req sharesSettingsReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.SambaEnabled == nil || req.WebDAVEnabled == nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "缺少 samba_enabled 或 webdav_enabled")
		return
	}
	if err := sharecfg.ValidateWebDAVPort(req.WebDAVPort); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.shares.SetSettings(r.Context(), sharecfg.Settings{
		SambaEnabled:  *req.SambaEnabled,
		WebDAVEnabled: *req.WebDAVEnabled,
		WebDAVPort:    req.WebDAVPort,
	})
	writeSharesMutation(w, res, err)
}

type shareUserReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *App) handleShareUserCreate(w http.ResponseWriter, r *http.Request) {
	var req shareUserReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	username, err := sharecfg.NormalizeUsername(req.Username)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	if err := sharecfg.ValidatePassword(req.Password); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.shares.CreateUser(r.Context(), username, req.Password)
	writeSharesMutation(w, res, err)
}

type shareUserUpdateReq struct {
	Password string `json:"password"`
}

func (a *App) handleShareUserUpdate(w http.ResponseWriter, r *http.Request) {
	username, err := sharecfg.NormalizeUsername(r.PathValue("username"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	var req shareUserUpdateReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.Password != "" {
		if err := sharecfg.ValidatePassword(req.Password); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
			return
		}
	}
	res, err := a.shares.UpdateUser(r.Context(), username, req.Password)
	writeSharesMutation(w, res, err)
}

func (a *App) handleShareUserDelete(w http.ResponseWriter, r *http.Request) {
	username, err := sharecfg.NormalizeUsername(r.PathValue("username"))
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return
	}
	res, err := a.shares.DeleteUser(r.Context(), username)
	writeSharesMutation(w, res, err)
}

type shareSaveReq struct {
	Name    string            `json:"name"`
	Path    string            `json:"path"`
	Comment string            `json:"comment"`
	ACL     map[string]string `json:"acl"`
}

func (a *App) decodeShareSave(w http.ResponseWriter, r *http.Request) (name, sharePath, comment string, acl map[string]string, ok bool) {
	var req shareSaveReq
	if err := DecodeJSON(r, 32<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return "", "", "", nil, false
	}
	name, err := sharecfg.NormalizeShareName(req.Name)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return "", "", "", nil, false
	}
	sharePath, err = sharecfg.NormalizeSharePath(req.Path)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return "", "", "", nil, false
	}
	comment = sharecfg.NormalizeComment(req.Comment)
	if err := sharecfg.ValidateComment(comment); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
		return "", "", "", nil, false
	}
	if len(req.ACL) == 0 {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "请至少为一个共享用户分配只读或读写权限")
		return "", "", "", nil, false
	}
	acl = map[string]string{}
	for rawUser, rawAccess := range req.ACL {
		u := strings.ToLower(strings.TrimSpace(rawUser))
		acc := strings.ToLower(strings.TrimSpace(rawAccess))
		if u == "" {
			continue
		}
		if acc != "ro" && acc != "rw" {
			WriteError(w, http.StatusBadRequest, "invalid_argument", "权限只能为 ro（只读）或 rw（读写）")
			return "", "", "", nil, false
		}
		if _, err := sharecfg.NormalizeUsername(u); err != nil {
			WriteError(w, http.StatusBadRequest, "invalid_argument", err.Error())
			return "", "", "", nil, false
		}
		acl[u] = acc
	}
	if len(acl) == 0 {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "请至少为一个共享用户分配只读或读写权限")
		return "", "", "", nil, false
	}
	return name, sharePath, comment, acl, true
}

func (a *App) handleShareCreate(w http.ResponseWriter, r *http.Request) {
	name, sharePath, comment, acl, ok := a.decodeShareSave(w, r)
	if !ok {
		return
	}
	res, err := a.shares.SaveShare(r.Context(), "", name, sharePath, comment, acl)
	writeSharesMutation(w, res, err)
}

func validShareID(id string) bool {
	if len(id) < 1 || len(id) > 32 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (a *App) handleShareUpdate(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validShareID(id) {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "共享 ID 非法")
		return
	}
	name, sharePath, comment, acl, ok := a.decodeShareSave(w, r)
	if !ok {
		return
	}
	res, err := a.shares.SaveShare(r.Context(), id, name, sharePath, comment, acl)
	writeSharesMutation(w, res, err)
}

func (a *App) handleShareDelete(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validShareID(id) {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "共享 ID 非法")
		return
	}
	res, err := a.shares.DeleteShare(r.Context(), id)
	writeSharesMutation(w, res, err)
}
