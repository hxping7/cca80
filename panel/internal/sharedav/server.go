// Package sharedav 实现 firerouter 的统一 WebDAV 文件共享服务。
//
// 它与 Samba 共用 /etc/firerouter/shares/config.json 中的用户（加盐密码哈希）与共享目录
// （名称/路径/只读或读写 ACL），同一套用户名密码同时用于 SMB 与 WebDAV。
// 服务使用 HTTP Basic 认证；每个共享挂载在 http://<host>:<webdav_port>/<共享名>/。
// 文件访问通过 os.OpenRoot 限制在共享目录内，符号链接无法逃逸到共享根目录之外。
package sharedav

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/webdav"

	"firerouter-panel/internal/sharecfg"
)

const (
	realm          = "firerouter WebDAV"
	authCacheTTL   = 2 * time.Minute
	maxAuthCacheSz = 128
	readOnlyAllow  = "OPTIONS, GET, HEAD, PROPFIND"
)

// Server 是 WebDAV HTTP 处理器；每次请求读取配置，因此用户/密码/共享变更后立即生效。
type Server struct {
	ConfigPath string
	Logger     *log.Logger
	now        func() time.Time

	mu        sync.Mutex
	lockSys   map[string]webdav.LockSystem
	authCache map[string]authCacheEntry
}

type authCacheEntry struct {
	username string
	expires  time.Time
}

// New 构造 WebDAV 服务。
func New(configPath string) *Server {
	if configPath == "" {
		configPath = sharecfg.ConfigPath
	}
	return &Server{
		ConfigPath: configPath,
		now:        time.Now,
		lockSys:    map[string]webdav.LockSystem{},
		authCache:  map[string]authCacheEntry{},
	}
}

func (s *Server) logf(format string, args ...any) {
	if s.Logger != nil {
		s.Logger.Printf(format, args...)
	}
}

func (s *Server) lockFor(shareID string) webdav.LockSystem {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ls, ok := s.lockSys[shareID]; ok {
		return ls
	}
	ls := webdav.NewMemLS()
	s.lockSys[shareID] = ls
	return ls
}

func (s *Server) readConfig() (sharecfg.Config, []byte, error) {
	data, err := os.ReadFile(s.ConfigPath)
	if err != nil {
		return sharecfg.Config{}, nil, err
	}
	cfg, exists, err := sharecfg.LoadConfigFile(s.ConfigPath)
	if err != nil {
		return sharecfg.Config{}, nil, err
	}
	if !exists {
		return sharecfg.Config{}, nil, os.ErrNotExist
	}
	sum := sha256.Sum256(data)
	return cfg, sum[:], nil
}

func (s *Server) configVersionKey(dataHash []byte) string {
	return hex.EncodeToString(dataHash)
}

func (s *Server) authenticate(r *http.Request, cfg sharecfg.Config, verKey string) (string, bool) {
	username, password, ok := r.BasicAuth()
	if !ok {
		return "", false
	}
	username = strings.ToLower(strings.TrimSpace(username))
	authKey := verKey + "|" + r.Header.Get("Authorization")
	now := s.now()
	s.mu.Lock()
	if ent, found := s.authCache[authKey]; found && now.Before(ent.expires) {
		s.mu.Unlock()
		if cfg.UserIndex(username) >= 0 && ent.username == username {
			return username, true
		}
		return "", false
	}
	s.mu.Unlock()

	idx := cfg.UserIndex(username)
	if idx < 0 {
		// 不存在的用户也执行一次等价哈希，降低用户名枚举的时序差异。
		_ = sharecfg.VerifyPassword(password, "00000000000000000000000000000000", strings.Repeat("0", 64))
		return "", false
	}
	u := cfg.Users[idx]
	if !sharecfg.VerifyPassword(password, u.Salt, u.PasswordHash) {
		return "", false
	}
	s.mu.Lock()
	if len(s.authCache) >= maxAuthCacheSz {
		for k, ent := range s.authCache {
			if now.After(ent.expires) {
				delete(s.authCache, k)
			}
		}
		if len(s.authCache) >= maxAuthCacheSz {
			s.authCache = map[string]authCacheEntry{}
		}
	}
	s.authCache[authKey] = authCacheEntry{username: username, expires: now.Add(authCacheTTL)}
	s.mu.Unlock()
	return username, true
}

// accessibleShares 返回用户有权访问的共享（按名称排序）。
func accessibleShares(cfg sharecfg.Config, username string) []sharecfg.Share {
	var out []sharecfg.Share
	for _, sh := range cfg.ActiveWebDAVShares() {
		if a, ok := sh.ACL[username]; ok && (a == "ro" || a == "rw") {
			out = append(out, sh)
		}
	}
	return out
}

func readOnlyAllowed(method string) bool {
	switch method {
	case http.MethodOptions, http.MethodGet, http.MethodHead, "PROPFIND":
		return true
	}
	return false
}

// ServeHTTP 处理所有 WebDAV 请求。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Server", "firerouter-webdav")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	cfg, cfgHash, err := s.readConfig()
	if err != nil {
		s.logf("read share config: %v", err)
		http.Error(w, "503 WebDAV 共享配置不可用", http.StatusServiceUnavailable)
		return
	}
	if !cfg.Settings.WebDAVEnabled {
		http.Error(w, "503 WebDAV 未启用", http.StatusServiceUnavailable)
		return
	}
	username, ok := s.authenticate(r, cfg, s.configVersionKey(cfgHash))
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="`+realm+`", charset="UTF-8"`)
		http.Error(w, "401 Unauthorized", http.StatusUnauthorized)
		return
	}
	urlPath := r.URL.Path
	if urlPath == "" {
		urlPath = "/"
	}
	if !strings.HasPrefix(urlPath, "/") {
		http.Error(w, "400 Bad Request", http.StatusBadRequest)
		return
	}
	trimmed := strings.TrimPrefix(urlPath, "/")
	if trimmed == "" {
		s.serveRoot(w, r, cfg, username)
		return
	}
	shareName := trimmed
	if i := strings.IndexByte(trimmed, '/'); i >= 0 {
		shareName = trimmed[:i]
	}
	if shareName == "" {
		s.serveRoot(w, r, cfg, username)
		return
	}
	idx := cfg.ShareIndexByName(shareName)
	if idx < 0 {
		http.Error(w, "404 Not Found", http.StatusNotFound)
		return
	}
	sh := cfg.Shares[idx]
	access, ok := sh.ACL[username]
	if !ok || (access != "ro" && access != "rw") {
		http.Error(w, "404 Not Found", http.StatusNotFound)
		return
	}
	if access != "rw" && !readOnlyAllowed(r.Method) {
		w.Header().Set("Allow", readOnlyAllow)
		http.Error(w, "403 Forbidden：该共享对当前用户为只读", http.StatusForbidden)
		return
	}
	prefix := "/" + sh.Name
	if urlPath == prefix {
		// 统一成带尾斜杠的目录 URL，避免 webdav.Handler 把空前缀当成异常。
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			w.Header().Set("Location", prefix+"/")
			w.WriteHeader(http.StatusMovedPermanently)
			return
		}
		r.URL.Path = prefix + "/"
		r.URL.RawPath = ""
	}
	root, err := os.OpenRoot(sh.Path)
	if err != nil {
		s.logf("open share root %q (%s): %v", sh.Name, sh.Path, err)
		http.Error(w, "404 Not Found：共享目录不存在或不可访问", http.StatusNotFound)
		return
	}
	defer root.Close()
	// 浏览器直接打开目录 URL 时给出简单目录索引；WebDAV 客户端仍走 PROPFIND。
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		rel := strings.TrimPrefix(urlPath, prefix)
		if st, statErr := root.Stat(rootName(rel)); statErr == nil && st.IsDir() {
			if !strings.HasSuffix(urlPath, "/") {
				w.Header().Set("Location", prefix+rel+"/")
				w.WriteHeader(http.StatusMovedPermanently)
				return
			}
			s.serveDirIndex(w, r, root, prefix, rel, sh.Comment, access, username)
			return
		}
	}
	h := &webdav.Handler{
		Prefix:     prefix,
		FileSystem: &rootFS{root: root},
		LockSystem: s.lockFor(sh.ID),
		Logger: func(req *http.Request, err error) {
			if err != nil && !errors.Is(err, webdav.ErrNotImplemented) {
				s.logf("webdav %s %s: %v", req.Method, req.URL.Path, err)
			}
		},
	}
	h.ServeHTTP(w, r)
}

func (s *Server) serveRoot(w http.ResponseWriter, r *http.Request, cfg sharecfg.Config, username string) {
	shares := accessibleShares(cfg, username)
	switch r.Method {
	case http.MethodOptions:
		w.Header().Set("DAV", "1, 2")
		w.Header().Set("MS-Author-Via", "DAV")
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
		w.WriteHeader(http.StatusOK)
	case http.MethodGet, http.MethodHead:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = io.WriteString(w, rootPage(shares, username))
	case "PROPFIND":
		body := rootPropfindXML(shares)
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("DAV", "1, 2")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, body)
	default:
		w.Header().Set("Allow", "OPTIONS, GET, HEAD, PROPFIND")
		http.Error(w, "405 Method Not Allowed", http.StatusMethodNotAllowed)
	}
}

func rootPage(shares []sharecfg.Share, username string) string {
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>firerouter WebDAV</title>")
	b.WriteString("<style>body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;max-width:760px;margin:32px auto;padding:0 16px;color:#1f2937;line-height:1.6}h1{font-size:22px}ul{list-style:none;padding:0}li{border:1px solid #e5e7eb;border-radius:10px;padding:12px 14px;margin:10px 0}a{font-weight:600;text-decoration:none;color:#0f62fe}small{color:#6b7280}.tip{color:#6b7280;font-size:14px}code{background:#f3f4f6;padding:2px 6px;border-radius:5px}</style></head><body>")
	b.WriteString("<h1>firerouter WebDAV</h1>")
	b.WriteString("<p class=\"tip\">当前用户：<code>" + html.EscapeString(username) + "</code>。请使用 WebDAV 客户端连接对应共享目录的 URL；此页仅列出你可访问的共享。</p>")
	if len(shares) == 0 {
		b.WriteString("<p>当前账号暂未分配任何共享目录，请联系管理员在「共享管理」中授权。</p>")
	} else {
		b.WriteString("<ul>")
		for _, sh := range shares {
			href := "/" + url.PathEscape(sh.Name) + "/"
			desc := sh.Name + "/"
			if sh.Comment != "" {
				desc += " — " + html.EscapeString(sh.Comment)
			}
			perm := "只读"
			if sh.ACL[username] == "rw" {
				perm = "读写"
			}
			b.WriteString("<li><a href=\"" + href + "\">" + html.EscapeString(desc) + "</a> <small>（" + perm + "）</small><br><small>WebDAV 地址：<code>" + href + "</code></small></li>")
		}
		b.WriteString("</ul>")
	}
	b.WriteString("</body></html>")
	return b.String()
}

func escapeHref(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func (s *Server) serveDirIndex(w http.ResponseWriter, r *http.Request, root *os.Root, prefix, rel, comment, access, username string) {
	f, err := root.Open(rootName(rel))
	if err != nil {
		http.Error(w, "404 Not Found", http.StatusNotFound)
		return
	}
	entries, err := f.Readdir(-1)
	_ = f.Close()
	if err != nil {
		http.Error(w, "500 Internal Server Error", http.StatusInternalServerError)
		return
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir() != entries[j].IsDir() {
			return entries[i].IsDir()
		}
		return entries[i].Name() < entries[j].Name()
	})
	cleanRel := strings.Trim(rel, "/")
	base := prefix
	if cleanRel != "" {
		base = prefix + "/" + cleanRel
	}
	perm := "只读"
	if access == "rw" {
		perm = "读写"
	}
	var b strings.Builder
	b.WriteString("<!doctype html><html lang=\"zh-CN\"><head><meta charset=\"utf-8\"><meta name=\"viewport\" content=\"width=device-width,initial-scale=1\"><title>")
	b.WriteString(html.EscapeString(base + "/"))
	b.WriteString(" - firerouter WebDAV</title><style>body{font-family:system-ui,-apple-system,'Segoe UI',sans-serif;max-width:860px;margin:28px auto;padding:0 16px;color:#1f2937;line-height:1.6}h1{font-size:20px;word-break:break-all}table{width:100%;border-collapse:collapse}td,th{padding:7px 8px;border-bottom:1px solid #e5e7eb;text-align:left;font-size:14px}th{color:#6b7280;font-weight:500}a{color:#0f62fe;text-decoration:none}a:hover{text-decoration:underline}.meta{color:#6b7280;font-size:13px;margin-bottom:12px}.name{word-break:break-all}</style></head><body>")
	b.WriteString("<h1>" + html.EscapeString(base+"/") + "</h1>")
	b.WriteString("<div class=\"meta\">用户 " + html.EscapeString(username) + " · 权限：" + perm)
	if comment != "" {
		b.WriteString(" · " + html.EscapeString(comment))
	}
	b.WriteString("</div>")
	if base != prefix {
		parent := path.Dir(base)
		if !strings.HasSuffix(parent, "/") {
			parent += "/"
		}
		b.WriteString("<p><a href=\"" + escapeHref(parent) + "\">⬆ 上一级</a></p>")
	}
	if len(entries) == 0 {
		b.WriteString("<p>（空目录）</p>")
	} else {
		b.WriteString("<table><thead><tr><th>名称</th><th>大小</th><th>修改时间</th></tr></thead><tbody>")
		for _, ent := range entries {
			name := ent.Name()
			if strings.HasPrefix(name, ".firerouter-") || name == ".DS_Store" {
				continue
			}
			child := name
			if cleanRel != "" {
				child = cleanRel + "/" + name
			}
			if lfi, lerr := root.Lstat(child); lerr != nil || lfi.Mode()&os.ModeSymlink != 0 {
				continue
			}
			href := escapeHref(base + "/" + name)
			label := html.EscapeString(name)
			size := "-"
			if ent.IsDir() {
				label += "/"
				href += "/"
			} else {
				size = fmt.Sprintf("%d B", ent.Size())
			}
			b.WriteString("<tr><td class=\"name\"><a href=\"" + href + "\">" + label + "</a></td><td>" + size + "</td><td>" + ent.ModTime().Format("2006-01-02 15:04") + "</td></tr>")
		}
		b.WriteString("</tbody></table>")
	}
	b.WriteString("<p class=\"meta\" style=\"margin-top:18px\">WebDAV 地址请从「共享管理」页面复制；只读权限在网页中不能上传/删除。</p></body></html>")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.WriteString(w, b.String())
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func rootPropfindXML(shares []sharecfg.Share) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n")
	b.WriteString(`<D:multistatus xmlns:D="DAV:">` + "\n")
	for _, sh := range shares {
		href := "/" + url.PathEscape(sh.Name) + "/"
		b.WriteString("  <D:response><D:href>" + xmlEscape(href) + "</D:href>")
		b.WriteString("<D:propstat><D:prop><D:displayname>" + xmlEscape(sh.Name) + "</D:displayname>")
		b.WriteString("<D:resourcetype><D:collection/></D:resourcetype></D:prop>")
		b.WriteString("<D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>\n")
	}
	b.WriteString("</D:multistatus>\n")
	return b.String()
}

// rootFS 使用 Go os.Root 把 webdav.FileSystem 限制在单个共享目录内：
// 任何 ../ 或指向目录外的符号链接都会返回错误，无法逃逸共享根目录。
type rootFS struct {
	root *os.Root
}

func rootName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.TrimPrefix(name, "/")
	name = path.Clean("/" + name)
	name = strings.TrimPrefix(name, "/")
	if name == "" {
		return "."
	}
	return name
}

// refuseSymlink 额外禁止访问任何符号链接（即使 os.Root 在某些平台允许）。
// 与 Samba 的 follow symlinks = no 保持一致，避免共享目录内的链接把访问带到目录外。
func (fs *rootFS) refuseSymlink(name string) error {
	n := rootName(name)
	if n == "." {
		return nil
	}
	cur := ""
	for _, part := range strings.Split(n, "/") {
		if cur == "" {
			cur = part
		} else {
			cur += "/" + part
		}
		fi, err := fs.root.Lstat(cur)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symbolic link not allowed in share: %w", os.ErrNotExist)
		}
	}
	return nil
}

func (fs *rootFS) Mkdir(ctx context.Context, name string, perm os.FileMode) error {
	n := rootName(name)
	if err := fs.refuseSymlink(n); err != nil {
		return err
	}
	return fs.root.Mkdir(n, perm)
}

func (fs *rootFS) OpenFile(ctx context.Context, name string, flag int, perm os.FileMode) (webdav.File, error) {
	n := rootName(name)
	if err := fs.refuseSymlink(n); err != nil {
		return nil, err
	}
	f, err := fs.root.OpenFile(n, flag, perm)
	if err != nil {
		return nil, err
	}
	return &safeFile{File: f, root: fs.root, rel: n}, nil
}

// safeFile 在目录枚举（Readdir）时过滤掉符号链接，避免 PROPFIND/网页目录索引暴露链接。
type safeFile struct {
	*os.File
	root *os.Root
	rel  string
}

func (f *safeFile) Readdir(count int) ([]os.FileInfo, error) {
	entries, err := f.File.Readdir(count)
	if err != nil && len(entries) == 0 {
		return entries, err
	}
	out := entries[:0]
	for _, ent := range entries {
		child := ent.Name()
		if f.rel != "." && f.rel != "" {
			child = f.rel + "/" + child
		}
		if fi, lerr := f.root.Lstat(child); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		out = append(out, ent)
	}
	return out, err
}

func (fs *rootFS) RemoveAll(ctx context.Context, name string) error {
	n := rootName(name)
	if n == "." {
		return fmt.Errorf("refusing to remove share root")
	}
	if err := fs.refuseSymlink(n); err != nil {
		return err
	}
	return fs.root.RemoveAll(n)
}

func (fs *rootFS) Rename(ctx context.Context, oldName, newName string) error {
	o, n := rootName(oldName), rootName(newName)
	if o == "." || n == "." {
		return fmt.Errorf("refusing to rename share root")
	}
	if err := fs.refuseSymlink(o); err != nil {
		return err
	}
	if err := fs.refuseSymlink(n); err != nil {
		return err
	}
	return fs.root.Rename(o, n)
}

func (fs *rootFS) Stat(ctx context.Context, name string) (os.FileInfo, error) {
	n := rootName(name)
	if err := fs.refuseSymlink(n); err != nil {
		return nil, err
	}
	return fs.root.Stat(n)
}

var _ webdav.FileSystem = (*rootFS)(nil)
