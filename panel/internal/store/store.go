package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Store 持有持久化数据并负责 data.json 原子读写（0600）。
type Store struct {
	mu   sync.Mutex
	dir  string
	data *Data
}

// New 打开数据目录，文件不存在则初始化默认值。
func New(dir string) (*Store, error) {
	s := &Store{dir: dir}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	for _, sub := range []string{"site/files", "music", "proxy/configs", "proxy/runtime", "backups"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	raw, err := os.ReadFile(s.dataPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.data = defaultData()
			if err := s.saveLocked(); err != nil {
				return nil, err
			}
			return s, nil
		}
		return nil, err
	}
	var d Data
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parse data.json: %w", err)
	}
	s.data = &d
	if s.applyDefaults() {
		_ = s.saveLocked()
	}
	return s, nil
}

func (s *Store) dataPath() string { return filepath.Join(s.dir, "data.json") }

// Dir 返回数据目录。
func (s *Store) Dir() string { return s.dir }

// View 在读锁下读取数据。
func (s *Store) View(fn func(*Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.data)
}

// Update 在写锁下修改数据并原子落盘。
func (s *Store) Update(fn func(*Data)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s.data)
	return s.saveLocked()
}

// Save 主动落盘。
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, "data.json.tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.dataPath())
}

func defaultData() *Data {
	d := &Data{
		Proxy: ProxyState{
			RoutingMode: "rule",
			Core:        "auto",
			SocksPort:   1080,
			HTTPPort:    1081,
		},
		OutputMode: "browser",
	}
	d.Site.Pages = []Page{
		{
			ID:          NewID(),
			Slug:        "welcome",
			Title:       "欢迎",
			ContentHTML: "<h1>欢迎使用 firerouter</h1><p>这是默认示例页面，可在站点管理中编辑或删除。</p>",
			Published:   true,
		},
	}
	d.Site.HomeSlug = "welcome"
	return d
}

func (s *Store) applyDefaults() bool {
	changed := false
	if s.data.Proxy.SocksPort == 0 {
		s.data.Proxy.SocksPort = 1080
	}
	if s.data.Proxy.HTTPPort == 0 {
		s.data.Proxy.HTTPPort = 1081
	}
	if s.data.Proxy.RoutingMode == "" {
		s.data.Proxy.RoutingMode = "rule"
	}
	if s.data.Proxy.Core == "" {
		s.data.Proxy.Core = "auto"
	}
	if s.data.OutputMode == "" {
		s.data.OutputMode = "browser"
	}
	if s.data.Music.Stations == nil {
		// 旧 data.json 无 stations 字段：平滑迁移为空数组，旧公网电台 radios 原样保留。
		s.data.Music.Stations = []Station{}
		changed = true
	}
	for i := range s.data.Site.Pages {
		if s.data.Site.Pages[i].ID == "" {
			s.data.Site.Pages[i].ID = NewID()
			changed = true
		}
	}
	return changed
}

// NewID 生成随机 hex ID（32 字符）。
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// 极端情况下退回时间戳，保证不 panic
		return hex.EncodeToString([]byte(fmt.Sprintf("%d", os.Getpid())))
	}
	return hex.EncodeToString(b)
}

// NowRFC3339 返回当前 UTC 时间 RFC3339 字符串。
func NowRFC3339() string {
	return nowUTC().Format("2006-01-02T15:04:05Z07:00")
}
