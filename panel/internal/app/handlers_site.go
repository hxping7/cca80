package app

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"firerouter-panel/internal/site"
	"firerouter-panel/internal/store"
)

const maxSiteFileSize = 10 << 20

type pageReq struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	ContentHTML string `json:"content_html"`
	Published   bool   `json:"published"`
}

func (a *App) handleSitePages(w http.ResponseWriter, r *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]any{"pages": a.site.ListPages()})
}

func (a *App) handleSitePageAdd(w http.ResponseWriter, r *http.Request) {
	var req pageReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	p, err := a.site.CreatePage(&store.Page{
		Slug: req.Slug, Title: req.Title, ContentHTML: req.ContentHTML, Published: req.Published,
	})
	if err != nil {
		var se *site.ErrSlugExists
		if errors.As(err, &se) {
			WriteError(w, http.StatusConflict, "slug_exists", "slug 已存在: "+req.Slug)
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid_page", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"page": p})
}

func (a *App) handleSitePageUpdate(w http.ResponseWriter, r *http.Request) {
	var req pageReq
	if err := DecodeJSON(r, 8<<20, &req); err != nil {
		WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
		return
	}
	p, err := a.site.UpdatePage(r.PathValue("id"), &store.Page{
		Slug: req.Slug, Title: req.Title, ContentHTML: req.ContentHTML, Published: req.Published,
	})
	if err != nil {
		var se *site.ErrSlugExists
		if errors.As(err, &se) {
			WriteError(w, http.StatusConflict, "slug_exists", "slug 已存在: "+req.Slug)
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid_page", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"page": p})
}

func (a *App) handleSitePageDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.site.DeletePage(r.PathValue("id")); err != nil {
		WriteError(w, http.StatusInternalServerError, "delete_failed", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleSiteFiles(w http.ResponseWriter, r *http.Request) {
	files := a.site.ListFiles()
	out := make([]map[string]any, 0, len(files))
	for _, f := range files {
		out = append(out, map[string]any{
			"name": f.Name, "size": f.Size, "updated_at": f.UpdatedAt,
			"url": "/site-files/" + f.Name,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"files": out})
}

type fileUploadReq struct {
	Name          string `json:"name"`
	ContentBase64 string `json:"content_base64"`
}

func (a *App) handleSiteFileUpload(w http.ResponseWriter, r *http.Request) {
	var name string
	var content []byte
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxSiteFileSize)
		if err := r.ParseMultipartForm(maxSiteFileSize); err != nil {
			WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "文件超过 10MB")
			return
		}
		fh, hdr, err := r.FormFile("file")
		if err != nil {
			WriteError(w, http.StatusBadRequest, "bad_request", "缺少 file 字段")
			return
		}
		defer fh.Close()
		name = filepath.Base(strings.ReplaceAll(hdr.Filename, "\\", "/"))
		content, err = io.ReadAll(fh)
		if err != nil {
			WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "文件超过 10MB")
			return
		}
	} else {
		var req fileUploadReq
		if err := DecodeJSON(r, maxSiteFileSize, &req); err != nil {
			WriteError(w, http.StatusBadRequest, "bad_request", "请求体非法")
			return
		}
		name = req.Name
		raw, err := base64.StdEncoding.DecodeString(req.ContentBase64)
		if err != nil {
			WriteError(w, http.StatusBadRequest, "bad_request", "content_base64 非法")
			return
		}
		content = raw
	}
	if len(content) > maxSiteFileSize {
		WriteError(w, http.StatusRequestEntityTooLarge, "too_large", "文件超过 10MB")
		return
	}
	f, err := a.site.UploadFile(name, content)
	if err != nil {
		if strings.Contains(err.Error(), "超过 10MB") {
			WriteError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
			return
		}
		WriteError(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"file": map[string]any{
		"name": f.Name, "size": f.Size, "updated_at": f.UpdatedAt, "url": "/site-files/" + f.Name,
	}})
}

func (a *App) handleSiteFileDelete(w http.ResponseWriter, r *http.Request) {
	if err := a.site.DeleteFile(r.PathValue("name")); err != nil {
		WriteError(w, http.StatusNotFound, "file_not_found", err.Error())
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleSiteOverview(w http.ResponseWriter, r *http.Request) {
	pages := a.site.ListPages()
	files := a.site.ListFiles()
	home := ""
	for _, p := range pages {
		if p.Published {
			home = p.Slug
			break
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"site_url": "/site/", "pages_count": len(pages),
		"files_count": len(files), "home_slug": home,
	})
}
