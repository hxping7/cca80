package app

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"

	"firerouter-panel/internal/music"
)

type musicUploadResult struct {
	Name  string      `json:"name"`
	Size  int64       `json:"size"`
	Track music.Track `json:"track"`
}

// uploadDisplayName 仅用于错误回执中的文件名展示，不参与落盘路径。
func uploadDisplayName(raw string) string {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = path.Base(s)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == "/" || s == ".." {
		return "(未命名)"
	}
	if rs := []rune(s); len(rs) > 120 {
		s = string(rs[:120]) + "…"
	}
	return s
}

func (a *App) handleMusicUpload(w http.ResponseWriter, r *http.Request) {
	ct := r.Header.Get("Content-Type")
	mt, params, err := mime.ParseMediaType(ct)
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		WriteError(w, http.StatusBadRequest, "bad_request", "需要 multipart/form-data 上传（字段名 files）")
		return
	}

	// 总请求上限：512 MiB 数据 + 1 MiB multipart 头部/边界余量。
	r.Body = http.MaxBytesReader(w, r.Body, music.MaxUploadTotalSize+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "multipart 解析失败")
		return
	}

	uploaded := []musicUploadResult{}
	errs := []map[string]string{}
	filesSeen := 0

	cleanup := func() {
		for _, u := range uploaded {
			a.music.RemoveSaved(u.Name)
		}
	}
	abortTooLarge := func() {
		cleanup()
		WriteError(w, http.StatusRequestEntityTooLarge, "too_large",
			fmt.Sprintf("上传请求超过总大小限制（%d MB）", music.MaxUploadTotalSize>>20))
	}

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				abortTooLarge()
				return
			}
			cleanup()
			WriteError(w, http.StatusBadRequest, "bad_request", "读取上传内容失败")
			return
		}
		field := part.FormName()
		if field != "files" && field != "file" {
			// 忽略额外的普通表单字段（限长读取，避免拖垮内存）。
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 64<<10))
			part.Close()
			continue
		}
		filesSeen++
		rawName := part.FileName()
		if filesSeen > music.MaxUploadFiles {
			errs = append(errs, map[string]string{
				"filename": uploadDisplayName(rawName),
				"code":     "too_many_files",
				"message":  fmt.Sprintf("单次最多上传 %d 个文件", music.MaxUploadFiles),
			})
			part.Close()
			continue
		}
		if rawName == "" {
			errs = append(errs, map[string]string{
				"filename": "(未命名)", "code": "invalid_filename", "message": "文件名为空",
			})
			part.Close()
			continue
		}
		saved, saveErr := a.music.SaveUpload(rawName, part, music.MaxUploadFileSize)
		part.Close()
		if saveErr != nil {
			var mbe *http.MaxBytesError
			if errors.As(saveErr, &mbe) {
				abortTooLarge()
				return
			}
			code, msg := "save_failed", "保存失败"
			var ue *music.UploadError
			if errors.As(saveErr, &ue) {
				code, msg = ue.Code, ue.Message
			} else {
				msg = "保存失败：" + saveErr.Error()
			}
			errs = append(errs, map[string]string{
				"filename": uploadDisplayName(rawName), "code": code, "message": msg,
			})
			continue
		}
		uploaded = append(uploaded, musicUploadResult{Name: saved.Name, Size: saved.Size, Track: saved.Track})
	}

	if filesSeen == 0 && len(errs) == 0 {
		WriteError(w, http.StatusBadRequest, "bad_request", "缺少文件字段（files）")
		return
	}
	if len(uploaded) > 0 {
		a.music.Refresh()
	}
	if len(uploaded) == 0 {
		status, code := http.StatusBadRequest, "invalid_file"
		for _, e := range errs {
			if e["code"] == "file_too_large" {
				status, code = http.StatusRequestEntityTooLarge, "too_large"
				break
			}
		}
		msg := "上传失败"
		if len(errs) > 0 {
			msg = errs[0]["message"]
		}
		WriteError(w, status, code, msg)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok": true, "uploaded": uploaded, "errors": errs,
	})
}
