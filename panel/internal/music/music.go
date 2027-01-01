// Package music 实现本地曲库扫描、ID3 解析、流播放、播放列表与电台反代。
package music

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

var audioExts = map[string]bool{
	".mp3": true, ".flac": true, ".wav": true, ".ogg": true,
	".m4a": true, ".aac": true, ".opus": true,
}

const maxTracks = 5000
const cacheTTL = 15 * time.Second

// Track 曲目。
type Track struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration,omitempty"`
	Size     int64   `json:"size"`
	Rel      string  `json:"rel"`
	Source   string  `json:"source"`
	Ext      string  `json:"ext"`
	URL      string  `json:"url"`
}

// Library 曲库响应。
type Library struct {
	Tracks    []Track  `json:"tracks"`
	Counts    Counts   `json:"counts"`
	USBMounts []string `json:"usb_mounts"`
	LastScan  string   `json:"last_scan"`
}

// Counts 来源计数。
type Counts struct {
	Local int `json:"local"`
	USB   int `json:"usb"`
	Total int `json:"total"`
}

// Service 音乐服务。
type Service struct {
	mu       sync.Mutex
	store    *store.Store
	dataDir  string
	usbDirs  []string
	helper   *helperclient.Client
	cache    []Track
	cacheRaw map[string]string // id -> abs path（不回传前端）
	cacheAt  time.Time

	stationsMu sync.Mutex
	stationRts map[string]*stationRuntime // 运行中/最近运行的自建电台
}

// New 构造音乐服务。
func New(st *store.Store, dataDir string, usbDirs []string, hc *helperclient.Client) *Service {
	s := &Service{store: st, dataDir: dataDir, usbDirs: usbDirs, helper: hc, cacheRaw: map[string]string{}, stationRts: map[string]*stationRuntime{}}
	// 恢复上次运行中的自建电台（Running=true 持久化）。
	s.initStations()
	return s
}

// Library 扫描曲库（缓存 15s，refresh=1 强制刷新）。
func (s *Service) Library(query, source string, refresh bool) Library {
	s.mu.Lock()
	defer s.mu.Unlock()
	if refresh || time.Since(s.cacheAt) > cacheTTL {
		s.scanLocked()
	}
	out := Library{Tracks: []Track{}, USBMounts: s.usbMounts(), LastScan: s.cacheAt.Format(time.RFC3339)}
	for _, t := range s.cache {
		if source != "" && source != "all" && t.Source != source {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(t.Title+" "+t.Artist+" "+t.Album), strings.ToLower(query)) {
			continue
		}
		out.Tracks = append(out.Tracks, t)
		if t.Source == "local" {
			out.Counts.Local++
		} else {
			out.Counts.USB++
		}
	}
	out.Counts.Total = len(out.Tracks)
	return out
}

// TrackByID 按 ID 查曲目（仅扫描缓存内的文件）。
func (s *Service) TrackByID(id string) *Track {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cache {
		if s.cache[i].ID == id {
			t := s.cache[i]
			return &t
		}
	}
	return nil
}

// AbsPath 返回曲目绝对路径（仅内部使用）。
func (s *Service) AbsPath(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cacheRaw[id]
}

// Refresh 立即重新扫描曲库并刷新缓存（上传入库后调用）。
func (s *Service) Refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scanLocked()
}

func (s *Service) scanLocked() {
	s.cache = []Track{}
	s.cacheRaw = map[string]string{}
	roots := []string{filepath.Join(s.dataDir, "music")}
	usbRoots := []string{"/media", "/mnt", "/run/media"}
	usbRoots = append(usbRoots, s.usbDirs...)

	localSeen := map[string]bool{}
	for _, root := range roots {
		s.walkRoot(root, "local", localSeen)
	}
	for _, root := range usbRoots {
		s.walkRoot(root, "usb", localSeen)
	}
	s.cacheAt = time.Now().UTC()
}

func (s *Service) walkRoot(root, source string, seen map[string]bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if len(s.cache) >= maxTracks {
			return
		}
		path := filepath.Join(root, e.Name())
		if e.IsDir() {
			s.walkRoot(path, source, seen)
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if !audioExts[ext] {
			continue
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		info, err := e.Info()
		if err != nil {
			continue
		}
		t := buildTrack(path, source, ext, info.Size())
		s.cache = append(s.cache, t)
		s.cacheRaw[t.ID] = path
	}
}

func buildTrack(path, source, ext string, size int64) Track {
	rel := filepath.Base(path)
	if source == "local" {
		if idx := strings.Index(path, string(filepath.Separator)+"music"+string(filepath.Separator)); idx >= 0 {
			rel = path[idx+len("/music/"):]
		}
	}
	title, artist, album := readTags(path, ext)
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(path), ext)
	}
	sum := sha1.Sum([]byte(path))
	id := hex.EncodeToString(sum[:])[:16]
	return Track{
		ID: id, Title: title, Artist: artist, Album: album,
		Size: size, Rel: rel, Source: source, Ext: ext,
		URL: "/api/music/tracks/" + id + "/stream",
	}
}

func (s *Service) usbMounts() []string {
	mounts := []string{}
	for _, root := range []string{"/media", "/mnt", "/run/media"} {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				mounts = append(mounts, filepath.Join(root, e.Name()))
			}
		}
	}
	mounts = append(mounts, s.usbDirs...)
	return mounts
}

// --- 播放列表 ---

// Playlist 别名。
type Playlist = store.Playlist

// ListPlaylists 播放列表。
func (s *Service) ListPlaylists() []Playlist {
	var out []Playlist
	s.store.View(func(d *store.Data) { out = d.Music.Playlists })
	return out
}

// CreatePlaylist 新建播放列表。
func (s *Service) CreatePlaylist(name string, trackIDs []string) (*Playlist, error) {
	if len(name) < 1 || len(name) > 80 {
		return nil, fmt.Errorf("列表名长度需为 1–80")
	}
	trackIDs = dedupIDs(trackIDs)
	if len(trackIDs) > 500 {
		return nil, fmt.Errorf("曲目数量不能超过 500")
	}
	p := &Playlist{ID: store.NewID(), Name: name, TrackIDs: trackIDs, UpdatedAt: store.NowRFC3339()}
	s.store.Update(func(d *store.Data) { d.Music.Playlists = append(d.Music.Playlists, *p) })
	return p, nil
}

// UpdatePlaylist 更新播放列表。
func (s *Service) UpdatePlaylist(id, name string, trackIDs []string) (*Playlist, error) {
	if name != "" && (len(name) < 1 || len(name) > 80) {
		return nil, fmt.Errorf("列表名长度需为 1–80")
	}
	if trackIDs != nil {
		trackIDs = dedupIDs(trackIDs)
		if len(trackIDs) > 500 {
			return nil, fmt.Errorf("曲目数量不能超过 500")
		}
	}
	var out *Playlist
	err := s.store.Update(func(d *store.Data) {
		for i := range d.Music.Playlists {
			if d.Music.Playlists[i].ID == id {
				if name != "" {
					d.Music.Playlists[i].Name = name
				}
				if trackIDs != nil {
					d.Music.Playlists[i].TrackIDs = trackIDs
				}
				d.Music.Playlists[i].UpdatedAt = store.NowRFC3339()
				out = &d.Music.Playlists[i]
			}
		}
	})
	if out == nil {
		return nil, fmt.Errorf("playlist_not_found")
	}
	return out, err
}

// DeletePlaylist 删除播放列表。
func (s *Service) DeletePlaylist(id string) error {
	return s.store.Update(func(d *store.Data) {
		list := d.Music.Playlists[:0]
		for _, p := range d.Music.Playlists {
			if p.ID != id {
				list = append(list, p)
			}
		}
		d.Music.Playlists = list
	})
}

// --- 电台 ---

// Radio 别名。
type Radio = store.Radio

// ListRadios 电台列表。
func (s *Service) ListRadios() []Radio {
	var out []Radio
	s.store.View(func(d *store.Data) { out = d.Music.Radios })
	return out
}

// RadioByID 按 ID 取电台。
func (s *Service) RadioByID(id string) *Radio {
	var out *Radio
	s.store.View(func(d *store.Data) {
		for i := range d.Music.Radios {
			if d.Music.Radios[i].ID == id {
				out = &d.Music.Radios[i]
			}
		}
	})
	return out
}

// ValidateRadioURL 校验电台 URL。
func ValidateRadioURL(u string) error {
	if len(u) > 1024 {
		return fmt.Errorf("URL 长度不能超过 1024")
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return fmt.Errorf("电台 URL 非法")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("电台 URL 必须为 http/https")
	}
	if parsed.Host == "" {
		return fmt.Errorf("电台 URL 缺少主机")
	}
	return nil
}

// CreateRadio 新建电台。
func (s *Service) CreateRadio(name, u, desc string) (*Radio, error) {
	if len(name) < 1 || len(name) > 80 {
		return nil, fmt.Errorf("电台名长度需为 1–80")
	}
	if err := ValidateRadioURL(u); err != nil {
		return nil, err
	}
	r := &Radio{ID: store.NewID(), Name: name, URL: u, Description: desc, UpdatedAt: store.NowRFC3339()}
	s.store.Update(func(d *store.Data) { d.Music.Radios = append(d.Music.Radios, *r) })
	return r, nil
}

// UpdateRadio 更新电台。
func (s *Service) UpdateRadio(id, name, u, desc string) (*Radio, error) {
	if name != "" && (len(name) < 1 || len(name) > 80) {
		return nil, fmt.Errorf("电台名长度需为 1–80")
	}
	if u != "" {
		if err := ValidateRadioURL(u); err != nil {
			return nil, err
		}
	}
	var out *Radio
	err := s.store.Update(func(d *store.Data) {
		for i := range d.Music.Radios {
			if d.Music.Radios[i].ID == id {
				if name != "" {
					d.Music.Radios[i].Name = name
				}
				if u != "" {
					d.Music.Radios[i].URL = u
				}
				d.Music.Radios[i].Description = desc
				d.Music.Radios[i].UpdatedAt = store.NowRFC3339()
				out = &d.Music.Radios[i]
			}
		}
	})
	if out == nil {
		return nil, fmt.Errorf("radio_not_found")
	}
	return out, err
}

// DeleteRadio 删除电台。
func (s *Service) DeleteRadio(id string) error {
	return s.store.Update(func(d *store.Data) {
		list := d.Music.Radios[:0]
		for _, r := range d.Music.Radios {
			if r.ID != id {
				list = append(list, r)
			}
		}
		d.Music.Radios = list
	})
}

func dedupIDs(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

var _ = io.EOF
var _ = http.MethodGet
var _ = context.Background
