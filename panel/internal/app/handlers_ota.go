package app

import (
	"context"
	"errors"
	"firerouter-panel/internal/envcompat"
	"io"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/ota"
)

func writeOtaError(w http.ResponseWriter, err error) {
	var oe *ota.Error
	if errors.As(err, &oe) {
		WriteError(w, oe.Status, oe.Code, oe.Message)
		return
	}
	if errors.Is(err, helperclient.ErrUnavailable) {
		WriteError(w, http.StatusBadGateway, "helper_unavailable", "helper 不可用："+err.Error())
		return
	}
	var he *helperclient.HelperError
	if errors.As(err, &he) {
		status := http.StatusBadGateway
		switch {
		case he.Code == "invalid_argument":
			status = http.StatusBadRequest
		case strings.HasPrefix(he.Code, "ota_"):
			status = http.StatusConflict
		}
		WriteError(w, status, he.Code, he.Message)
		return
	}
	WriteError(w, http.StatusInternalServerError, "ota_error", err.Error())
}

func (a *App) handleOtaStatus(w http.ResponseWriter, r *http.Request) {
	st, err := a.ota.Status(r.Context())
	if err != nil {
		writeOtaError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, st)
}

// handleOtaUploadProgress 返回当前上传/板端解压校验进度；轻量只读内存状态，不调用 helper。
func (a *App) handleOtaUploadProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusOK, a.ota.Progress())
}

func (a *App) handleOtaUpload(w http.ResponseWriter, r *http.Request) {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		WriteError(w, http.StatusBadRequest, "bad_request", "需要 multipart/form-data 上传（字段名 file）")
		return
	}
	const overhead = int64(2) << 20
	if r.ContentLength > ota.MaxUploadBytes+overhead {
		WriteError(w, http.StatusRequestEntityTooLarge, "too_large",
			"固件包超过大小上限（1536 MB）")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, ota.MaxUploadBytes+overhead)
	mr, err := r.MultipartReader()
	if err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "multipart 解析失败")
		return
	}
	expectedSHA := r.URL.Query().Get("sha256")
	var uploaded *ota.Staged
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "上传内容超过大小上限（1536 MB）")
				return
			}
			WriteError(w, http.StatusBadRequest, "bad_request", "读取上传内容失败")
			return
		}
		field := part.FormName()
		switch field {
		case "file", "files":
			name := strings.TrimSpace(part.FileName())
			if name == "" {
				part.Close()
				WriteError(w, http.StatusBadRequest, "invalid_argument", "缺少固件文件名")
				return
			}
			if !strings.HasSuffix(strings.ToLower(name), ".gz") {
				part.Close()
				WriteError(w, http.StatusBadRequest, "invalid_filename",
					"仅支持 .img.gz（整盘）、.rootfs.img.gz（仅 rootfs）、.kernel.tar.gz（仅内核）、.boot.img.gz（仅 bootloader）")
				return
			}
			est := int64(0)
			if r.ContentLength > overhead {
				est = r.ContentLength - overhead
			}
			st, saveErr := a.ota.StageUpload(r.Context(), part, name, expectedSHA, est, ota.MaxUploadBytes)
			part.Close()
			if saveErr != nil {
				var mbe *http.MaxBytesError
				if errors.As(saveErr, &mbe) {
					WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "固件包超过大小上限（1536 MB）")
					return
				}
				writeOtaError(w, saveErr)
				return
			}
			uploaded = st
		case "sha256":
			if expectedSHA == "" {
				raw, _ := io.ReadAll(io.LimitReader(part, 128))
				expectedSHA = strings.TrimSpace(string(raw))
			}
			part.Close()
		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 64<<10))
			part.Close()
		}
	}
	if uploaded == nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "缺少文件字段（file）")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"staged":  uploaded,
		"message": "固件上传并校验通过",
	})
}

type otaFlashReq struct {
	SHA256    string `json:"sha256"`
	ImgSHA256 string `json:"img_sha256"`
	Confirm   string `json:"confirm"`
}

func (a *App) flashRebootDelay() time.Duration {
	if raw := strings.TrimSpace(envcompat.Get("FIREROUTER_OTA_REBOOT_DELAY_MS")); raw != "" {
		if d, err := time.ParseDuration(raw + "ms"); err == nil && d >= 0 && d <= 30*time.Second {
			return d
		}
	}
	return 1500 * time.Millisecond
}

func (a *App) handleOtaFlash(w http.ResponseWriter, r *http.Request) {
	var req otaFlashReq
	if err := DecodeJSON(r, 8<<10, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	if req.Confirm != "UPGRADE" {
		WriteError(w, http.StatusBadRequest, "invalid_argument", "确认口令不正确（需提交 confirm=UPGRADE）")
		return
	}
	if p := a.net.ReadPending(); p != nil {
		WriteError(w, http.StatusConflict, "network_pending", "当前有未确认的网络配置变更，请先确认保持或回滚后再升级固件")
		return
	}
	if err := a.ota.Arm(r.Context(), req.SHA256, req.ImgSHA256); err != nil {
		writeOtaError(w, err)
		return
	}
	delay := a.flashRebootDelay()
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"armed":     true,
		"rebooting": true,
		"message":   "升级标记已写入，系统即将重启并写入 eMMC；写入期间请勿断电",
	})
	// 先让 HTTP 响应送达浏览器，再触发重启；helperclient 忽略请求取消。
	// 标记写入成功后必须自动重启进入 initramfs 写盘，失败时记录日志并重试一次。
	go func() {
		time.Sleep(delay)
		var err error
		for attempt := 1; attempt <= 2; attempt++ {
			if err = a.ota.Reboot(context.Background()); err == nil {
				return
			}
			log.Printf("ota: reboot request after arming failed (attempt %d/2): %v", attempt, err)
			time.Sleep(2 * time.Second)
		}
	}()
}

func (a *App) handleOtaDisarm(w http.ResponseWriter, r *http.Request) {
	if err := a.ota.Disarm(r.Context()); err != nil {
		writeOtaError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "pending_armed": false, "message": "已解除固件写入标记"})
}

func (a *App) handleOtaDeleteFirmware(w http.ResponseWriter, r *http.Request) {
	if err := a.ota.RemoveStaged(r.Context()); err != nil {
		writeOtaError(w, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "已删除已上传固件"})
}
