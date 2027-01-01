// Package site 实现个人站点页面与静态文件管理。
package site

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"firerouter-panel/internal/store"
)

var (
	slugRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	extAllow = map[string]string{
		".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
		".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8",
		".json": "application/json; charset=utf-8", ".txt": "text/plain; charset=utf-8",
		".md": "text/markdown; charset=utf-8", ".png": "image/png",
		".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
		".webp": "image/webp", ".svg": "image/svg+xml", ".ico": "image/x-icon",
		".pdf": "application/pdf", ".mp3": "audio/mpeg", ".mp4": "video/mp4",
	}
)

const maxContentHTML = 500 * 1024
const maxFileSize = 10 << 20

// ErrSlugExists slug 冲突。
type ErrSlugExists struct{ Slug string }

func (e *ErrSlugExists) Error() string { return "slug_exists" }

// Service 站点服务。
type Service struct {
	store   *store.Store
	dataDir string
}

// New 构造站点服务。
func New(st *store.Store, dataDir string) *Service {
	return &Service{store: st, dataDir: dataDir}
}

// filesDir 静态文件目录。
func (s *Service) filesDir() string { return filepath.Join(s.dataDir, "site", "files") }

// ValidatePage 校验页面字段。
func ValidatePage(p *store.Page, existingID string) error {
	if !slugRe.MatchString(p.Slug) {
		return fmt.Errorf("slug 非法（需小写字母/数字/连字符，开头字母或数字）")
	}
	if len(p.Title) < 1 || len(p.Title) > 120 {
		return fmt.Errorf("标题长度需为 1–120")
	}
	if len(p.ContentHTML) > maxContentHTML {
		return fmt.Errorf("内容不能超过 500KB")
	}
	return nil
}

// ListPages 页面列表（按更新时间倒序由 handler 处理）。
func (s *Service) ListPages() []store.Page {
	var out []store.Page
	s.store.View(func(d *store.Data) { out = d.Site.Pages })
	return out
}

// CreatePage 新建页面。
func (s *Service) CreatePage(in *store.Page) (*store.Page, error) {
	if err := ValidatePage(in, ""); err != nil {
		return nil, err
	}
	exists := false
	s.store.View(func(d *store.Data) {
		for _, p := range d.Site.Pages {
			if p.Slug == in.Slug {
				exists = true
			}
		}
	})
	if exists {
		return nil, &ErrSlugExists{Slug: in.Slug}
	}
	in.ID = store.NewID()
	in.UpdatedAt = store.NowRFC3339()
	s.store.Update(func(d *store.Data) { d.Site.Pages = append(d.Site.Pages, *in) })
	return in, nil
}

// UpdatePage 更新页面。
func (s *Service) UpdatePage(id string, in *store.Page) (*store.Page, error) {
	if err := ValidatePage(in, id); err != nil {
		return nil, err
	}
	var out *store.Page
	err := s.store.Update(func(d *store.Data) {
		for i := range d.Site.Pages {
			if d.Site.Pages[i].ID == id {
				for _, p := range d.Site.Pages {
					if p.ID != id && p.Slug == in.Slug {
						return
					}
				}
				in.ID = id
				in.UpdatedAt = store.NowRFC3339()
				d.Site.Pages[i] = *in
				out = &d.Site.Pages[i]
			}
		}
	})
	if out == nil {
		// slug 冲突或未找到
		exists := false
		s.store.View(func(d *store.Data) {
			for _, p := range d.Site.Pages {
				if p.Slug == in.Slug {
					exists = true
				}
			}
		})
		if exists {
			return nil, &ErrSlugExists{Slug: in.Slug}
		}
		return nil, fmt.Errorf("page_not_found")
	}
	return out, err
}

// DeletePage 删除页面。
func (s *Service) DeletePage(id string) error {
	return s.store.Update(func(d *store.Data) {
		pages := d.Site.Pages[:0]
		for _, p := range d.Site.Pages {
			if p.ID != id {
				pages = append(pages, p)
			}
		}
		d.Site.Pages = pages
	})
}

// GetPublished 按 slug 取已发布页面。
func (s *Service) GetPublished(slug string) *store.Page {
	var out *store.Page
	s.store.View(func(d *store.Data) {
		for i := range d.Site.Pages {
			if d.Site.Pages[i].Slug == slug && d.Site.Pages[i].Published {
				out = &d.Site.Pages[i]
			}
		}
	})
	return out
}

// ValidateFileName 校验文件名与扩展名。
func ValidateFileName(name string) error {
	if !nameRe.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("文件名非法")
	}
	ext := strings.ToLower(filepath.Ext(name))
	if _, ok := extAllow[ext]; !ok {
		return fmt.Errorf("不允许的文件类型: %s", ext)
	}
	return nil
}

// ListFiles 列出静态文件。
func (s *Service) ListFiles() []store.FileMeta {
	entries, err := os.ReadDir(s.filesDir())
	if err != nil {
		return []store.FileMeta{}
	}
	out := []store.FileMeta{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, store.FileMeta{
			Name: e.Name(), Size: info.Size(),
			UpdatedAt: info.ModTime().UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

// UploadFile 写入文件（同名覆盖）。
func (s *Service) UploadFile(name string, content []byte) (*store.FileMeta, error) {
	if err := ValidateFileName(name); err != nil {
		return nil, err
	}
	if len(content) > maxFileSize {
		return nil, fmt.Errorf("文件超过 10MB")
	}
	if err := os.MkdirAll(s.filesDir(), 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(s.filesDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return nil, err
	}
	info, _ := os.Stat(path)
	return &store.FileMeta{Name: name, Size: info.Size(), UpdatedAt: store.NowRFC3339()}, nil
}

// DeleteFile 删除文件。
func (s *Service) DeleteFile(name string) error {
	if err := ValidateFileName(name); err != nil {
		return err
	}
	return os.Remove(filepath.Join(s.filesDir(), name))
}

// FilePath 返回文件绝对路径（已做合法性校验）。
func (s *Service) FilePath(name string) (string, error) {
	if err := ValidateFileName(name); err != nil {
		return "", err
	}
	path := filepath.Join(s.filesDir(), name)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("file_not_found")
	}
	return path, nil
}

// ContentType 返回文件 MIME。
func ContentType(name string) string {
	return extAllow[strings.ToLower(filepath.Ext(name))]
}

// randomName 占位（未使用）。
func randomName() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
