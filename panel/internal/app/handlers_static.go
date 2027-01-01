package app

import (
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"firerouter-panel/internal/site"
	"firerouter-panel/web"
)

var distFS fs.FS

func init() {
	sub, err := fs.Sub(web.Dist, "dist")
	if err == nil {
		distFS = sub
	}
}

func (a *App) handleSPA(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/" {
		a.serveIndex(w, r)
		return
	}
	// 其余非 API/站点路径交给静态资源，缺失回退 index.html
	p := strings.TrimPrefix(r.URL.Path, "/")
	if f, err := distFS.Open(p); err == nil {
		f.Close()
		http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
		return
	}
	a.serveIndex(w, r)
}

func (a *App) handleStatic(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if f, err := distFS.Open(p); err == nil {
		f.Close()
		http.FileServer(http.FS(distFS)).ServeHTTP(w, r)
		return
	}
	// 资产文件缺失直接 404，不回退 SPA index.html
	http.NotFound(w, r)
}

// handleAPINotFound 未匹配的 /api/ 路径返回 JSON 404。
func (a *App) handleAPINotFound(w http.ResponseWriter, r *http.Request) {
	WriteError(w, http.StatusNotFound, "not_found", "接口不存在")
}

func (a *App) serveIndex(w http.ResponseWriter, r *http.Request) {
	if distFS == nil {
		http.NotFound(w, r)
		return
	}
	f, err := distFS.Open("index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	raw, _ := io.ReadAll(f)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (a *App) handleSiteIndex(w http.ResponseWriter, r *http.Request) {
	pages := a.site.ListPages()
	var rows []string
	for _, p := range pages {
		if !p.Published {
			continue
		}
		rows = append(rows, "<li><a href=\"/site/"+template.HTMLEscapeString(p.Slug)+"\">"+
			template.HTMLEscapeString(p.Title)+"</a></li>")
	}
	if len(rows) == 0 {
		rows = []string{"<li>暂无已发布页面</li>"}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("<!doctype html><html><head><meta charset=\"utf-8\"><title>站点</title></head><body><h1>站点</h1><ul>" +
		strings.Join(rows, "") + "</ul></body></html>"))
}

func (a *App) handleSitePagePublic(w http.ResponseWriter, r *http.Request) {
	slug := r.PathValue("slug")
	p := a.site.GetPublished(slug)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self' https: http: 'unsafe-inline' 'unsafe-eval' data: blob:; img-src * data: blob:; media-src * data: blob:;")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(p.ContentHTML))
}

func (a *App) handleSiteFilePublic(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	path, err := a.site.FilePath(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", site.ContentType(name))
	http.ServeContent(w, r, name, time.Time{}, f)
}
