package music

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"cca80-panel/internal/store"
)

// 自建电台：由曲库播放列表（或全部曲库）驱动的服务端统一时间线。
// 所有听众共享同一“正在播放”状态；连续流以 audio/mpeg 实时节流输出 MP3。
// 非 MP3 曲目策略：创建/更新/启动时过滤并给出 warnings；若过滤后无 MP3 则拒绝（400 no_mp3_tracks）。
// 说明：为避免混合容器硬拼导致破音，自建电台只接受 MP3（.mp3）曲目。

const (
	StationModeSequential = "sequential" // 顺序循环（一轮播完从头再来）
	StationModeRandom     = "random"     // 随机循环（每轮洗牌，轮内不重复）
	StationModeLoop       = "loop"       // 单曲循环（始终重复当前曲目）
	StationSourceAll      = "all"
	StationSourcePlaylist = "playlists"

	stationHistoryLimit = 20
	stationUpcomingMax  = 5
)

// StationError 带业务错误码的电台错误（由 HTTP 层映射为状态码）。
type StationError struct {
	Code    string
	Message string
}

func (e *StationError) Error() string { return e.Message }

func stationErr(code, format string, args ...any) *StationError {
	return &StationError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// StationInput 创建/更新电台的输入。
type StationInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Source      string   `json:"source"`
	PlaylistIDs []string `json:"playlist_ids"`
	Mode        string   `json:"mode"`
	Autostart   bool     `json:"autostart"`
}

// StationTrackInfo 电台曲目公开信息。
type StationTrackInfo struct {
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Duration float64 `json:"duration"`
	Ext      string  `json:"ext"`
	Rel      string  `json:"rel"`
	URL      string  `json:"url"`
}

// NowPlaying 当前曲目与时间线进度。
type NowPlaying struct {
	StationTrackInfo
	StartedAt     string  `json:"started_at"`
	StartedAtUnix float64 `json:"started_at_unix"`
	ProgressSec   float64 `json:"progress_sec"`
	DurationSec   float64 `json:"duration_sec"`
	RemainingSec  float64 `json:"remaining_sec"`
	Position      int     `json:"position"`
}

// StationHistoryEntry 已播出的曲目记录。
type StationHistoryEntry struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Artist     string  `json:"artist"`
	StartedAt  string  `json:"started_at"`
	EndedAt    string  `json:"ended_at"`
	DurationSec float64 `json:"duration_sec"`
}

// StationStatus 公开电台状态（/radio/{id}/status 与 /api/music/stations/{id}/status 共用）。
type StationStatus struct {
	StationID       string                `json:"station_id"`
	Name            string                `json:"name"`
	Description     string                `json:"description"`
	Source          string                `json:"source"`
	PlaylistIDs     []string              `json:"playlist_ids"`
	Mode            string                `json:"mode"`
	Running         bool                  `json:"running"`
	Listeners       int                   `json:"listeners"`
	Current         *NowPlaying           `json:"current"`
	Next            *StationTrackInfo     `json:"next"`
	Upcoming        []StationTrackInfo    `json:"upcoming"`
	History         []StationHistoryEntry `json:"history"`
	QueueLength     int                   `json:"queue_length"`
	ExcludedNonMP3  int                   `json:"excluded_non_mp3"`
	LastError       string                `json:"last_error"`
	StreamURL       string                `json:"stream_url"`
	M3UURL          string                `json:"m3u_url"`
	PageURL         string                `json:"page_url"`
	ServerTime      string                `json:"server_time"`
	ServerTimeUnix  float64               `json:"server_time_unix"`
}

// StationView 管理端电台视图（包含配置与实时状态）。
type StationView struct {
	ID              string                `json:"id"`
	Name            string                `json:"name"`
	Description     string                `json:"description"`
	Source          string                `json:"source"`
	PlaylistIDs     []string              `json:"playlist_ids"`
	PlaylistNames   []string              `json:"playlist_names"`
	Mode            string                `json:"mode"`
	Running         bool                  `json:"running"`
	CreatedAt       string                `json:"created_at"`
	UpdatedAt       string                `json:"updated_at"`
	Listeners       int                   `json:"listeners"`
	Current         *NowPlaying           `json:"current"`
	Next            *StationTrackInfo     `json:"next"`
	Upcoming        []StationTrackInfo    `json:"upcoming"`
	History         []StationHistoryEntry `json:"history"`
	QueueLength     int                   `json:"queue_length"`
	TrackCount      int                   `json:"track_count"`
	ExcludedNonMP3  int                   `json:"excluded_non_mp3"`
	LastError       string                `json:"last_error"`
	StreamURL       string                `json:"stream_url"`
	M3UURL          string                `json:"m3u_url"`
	PageURL         string                `json:"page_url"`
	ServerTime      string                `json:"server_time"`
	ServerTimeUnix  float64               `json:"server_time_unix"`
}

type stationItem struct {
	Track Track
	Path  string
	Info  mp3Info
}

type stationRuntime struct {
	mu             sync.Mutex
	stationID      string
	name           string
	description    string
	mode           string
	running        bool
	stopped        bool
	lastErr        string
	cycle          []stationItem
	pos            int
	current        *stationItem
	currentStarted time.Time
	serial         int64
	listeners      int
	history        []StationHistoryEntry
	excludedNonMP3 int
	changed        chan struct{}
	stopCh         chan struct{}
	rng            *rand.Rand
}

type listenerState struct {
	running   bool
	serial    int64
	path      string
	info      mp3Info
	startedAt time.Time
	track     Track
}

func stationURLs(id string) (stream, m3u, page string) {
	return "/radio/" + id + "/stream", "/radio/" + id + "/stream.m3u", "/radio/" + id
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}


func trackInfo(t Track, duration float64) StationTrackInfo {
	d := duration
	if d <= 0 {
		d = t.Duration
	}
	return StationTrackInfo{
		ID: t.ID, Title: t.Title, Artist: t.Artist, Album: t.Album,
		Duration: round2(d), Ext: t.Ext, Rel: t.Rel, URL: t.URL,
	}
}

func newStationRuntime(st store.Station, items []stationItem, excluded int, now time.Time) *stationRuntime {
	rt := &stationRuntime{
		stationID:      st.ID,
		name:           st.Name,
		description:    st.Description,
		mode:           st.Mode,
		running:        true,
		cycle:          make([]stationItem, len(items)),
		pos:            0,
		serial:         1,
		history:        []StationHistoryEntry{},
		excludedNonMP3: excluded,
		changed:        make(chan struct{}),
		stopCh:         make(chan struct{}),
		rng:            rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(len(st.ID))*7919)),
	}
	copy(rt.cycle, items)
	if rt.mode == StationModeRandom {
		rt.rng.Shuffle(len(rt.cycle), func(i, j int) { rt.cycle[i], rt.cycle[j] = rt.cycle[j], rt.cycle[i] })
	}
	if len(rt.cycle) > 0 {
		rt.current = &rt.cycle[rt.pos]
		rt.currentStarted = now
	}
	return rt
}

func (rt *stationRuntime) notifyLocked() {
	close(rt.changed)
	rt.changed = make(chan struct{})
}

// stop 停止调度并通知所有听众/等待者退出（幂等）。
func (rt *stationRuntime) stop() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.running = false
	rt.current = nil
	rt.listeners = 0
	if !rt.stopped {
		rt.stopped = true
		close(rt.stopCh)
		rt.notifyLocked()
	}
}

func (rt *stationRuntime) setLastError(msg string) {
	rt.mu.Lock()
	rt.lastErr = msg
	rt.mu.Unlock()
}

func (rt *stationRuntime) listenerStateLocked() listenerState {
	ls := listenerState{running: rt.running, serial: rt.serial}
	if rt.running && rt.current != nil && rt.currentStarted.UnixNano() != 0 {
		ls.path = rt.current.Path
		ls.info = rt.current.Info
		ls.startedAt = rt.currentStarted
		ls.track = rt.current.Track
	} else {
		ls.running = false
	}
	return ls
}

// joinStream 原子登记听众并返回当前曲目状态与变更通知 channel。
func (rt *stationRuntime) joinStream() (listenerState, <-chan struct{}, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.running || rt.current == nil {
		return listenerState{}, nil, false
	}
	rt.listeners++
	return rt.listenerStateLocked(), rt.changed, true
}

func (rt *stationRuntime) leaveStream() {
	rt.mu.Lock()
	if rt.listeners > 0 {
		rt.listeners--
	}
	rt.mu.Unlock()
}

func (rt *stationRuntime) currentState() (listenerState, <-chan struct{}, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if !rt.running || rt.current == nil {
		return listenerState{}, nil, false
	}
	return rt.listenerStateLocked(), rt.changed, true
}

// advanceLocked 推进到下一首（由调度器在时间线到点时调用）。
func (rt *stationRuntime) advanceLocked(at time.Time) {
	if !rt.running || len(rt.cycle) == 0 {
		return
	}
	// 记录历史（新→旧）
	if rt.current != nil {
		dur := at.Sub(rt.currentStarted).Seconds()
		if dur < 0 {
			dur = 0
		}
		if dur > rt.current.Info.Duration {
			dur = rt.current.Info.Duration
		}
		entry := StationHistoryEntry{
			ID: rt.current.Track.ID, Title: rt.current.Track.Title, Artist: rt.current.Track.Artist,
			StartedAt: rt.currentStarted.UTC().Format(time.RFC3339Nano),
			EndedAt:   at.UTC().Format(time.RFC3339Nano),
			DurationSec: round2(dur),
		}
		rt.history = append([]StationHistoryEntry{entry}, rt.history...)
		if len(rt.history) > stationHistoryLimit {
			rt.history = rt.history[:stationHistoryLimit]
		}
	}
	switch rt.mode {
	case StationModeLoop:
		// 单曲循环：位置不变
	case StationModeRandom:
		if rt.pos+1 < len(rt.cycle) {
			rt.pos++
		} else {
			lastID := ""
			if rt.current != nil {
				lastID = rt.current.Track.ID
			}
			rt.rng.Shuffle(len(rt.cycle), func(i, j int) { rt.cycle[i], rt.cycle[j] = rt.cycle[j], rt.cycle[i] })
			// 跨轮避免上一首末尾与新一轮开头相同曲目
			if len(rt.cycle) > 1 && rt.cycle[0].Track.ID == lastID {
				rt.cycle[0], rt.cycle[1] = rt.cycle[1], rt.cycle[0]
			}
			rt.pos = 0
		}
	default:
		rt.pos = (rt.pos + 1) % len(rt.cycle)
	}
	rt.current = &rt.cycle[rt.pos]
	rt.currentStarted = at
	// 若调度器落后超过 2s（休眠/挂起），从当前时刻重新计时，避免追帧连播。
	if lag := time.Since(at); lag > 2*time.Second {
		rt.currentStarted = time.Now()
	}
	rt.serial++
	rt.notifyLocked()
}

func (rt *stationRuntime) upcomingLocked() []StationTrackInfo {
	out := []StationTrackInfo{}
	if !rt.running || len(rt.cycle) == 0 || rt.current == nil {
		return out
	}
	if rt.mode == StationModeLoop {
		ti := trackInfo(rt.current.Track, rt.current.Info.Duration)
		for i := 0; i < stationUpcomingMax; i++ {
			out = append(out, ti)
		}
		return out
	}
	n := len(rt.cycle)
	if n > stationUpcomingMax {
		n = stationUpcomingMax
	}
	for i := 1; i <= n; i++ {
		it := &rt.cycle[(rt.pos+i)%len(rt.cycle)]
		out = append(out, trackInfo(it.Track, it.Info.Duration))
	}
	return out
}

func (rt *stationRuntime) snapshotLocked(now time.Time) StationStatus {
	stream, m3u, page := stationURLs(rt.stationID)
	st := StationStatus{
		StationID:      rt.stationID,
		Name:           rt.name,
		Description:    rt.description,
		Mode:           rt.mode,
		Running:        rt.running,
		Listeners:      rt.listeners,
		Current:        nil,
		Next:           nil,
		Upcoming:       []StationTrackInfo{},
		History:        append([]StationHistoryEntry{}, rt.history...),
		QueueLength:    0,
		ExcludedNonMP3: rt.excludedNonMP3,
		LastError:      rt.lastErr,
		StreamURL:      stream,
		M3UURL:         m3u,
		PageURL:        page,
		ServerTime:     now.UTC().Format(time.RFC3339Nano),
		ServerTimeUnix: float64(now.UnixNano()) / 1e9,
	}
	if !rt.running || rt.current == nil {
		return st
	}
	dur := rt.current.Info.Duration
	prog := now.Sub(rt.currentStarted).Seconds()
	if prog < 0 {
		prog = 0
	}
	if prog > dur {
		prog = dur
	}
	np := NowPlaying{
		StationTrackInfo: trackInfo(rt.current.Track, dur),
		StartedAt:        rt.currentStarted.UTC().Format(time.RFC3339Nano),
		StartedAtUnix:    float64(rt.currentStarted.UnixNano()) / 1e9,
		ProgressSec:      round2(prog),
		DurationSec:      round2(dur),
		RemainingSec:     round2(dur - prog),
		Position:         rt.pos + 1,
	}
	st.Current = &np
	st.QueueLength = len(rt.cycle)
	up := rt.upcomingLocked()
	st.Upcoming = up
	if len(up) > 0 {
		next := up[0]
		st.Next = &next
	}
	return st
}

// ---------------- Service 层：电台配置与运行时管理 ----------------

func (s *Service) initStations() {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	if s.stationRts == nil {
		s.stationRts = map[string]*stationRuntime{}
	}
	var stations []store.Station
	s.store.View(func(d *store.Data) { stations = append(stations, d.Music.Stations...) })
	for _, st := range stations {
		if !st.Running {
			continue
		}
		if _, _, err := s.startStationLocked(st.ID, nil); err != nil {
			// 启动恢复失败：记录错误并持久化 Running=false，避免每次启动反复失败。
			now := store.NowRFC3339()
			s.store.Update(func(d *store.Data) {
				for i := range d.Music.Stations {
					if d.Music.Stations[i].ID == st.ID {
						d.Music.Stations[i].Running = false
						d.Music.Stations[i].UpdatedAt = now
					}
				}
			})
			rt := &stationRuntime{
				stationID: st.ID, name: st.Name, description: st.Description, mode: st.Mode,
				running: false, stopped: true, lastErr: err.Error(),
				changed: make(chan struct{}), stopCh: make(chan struct{}), history: []StationHistoryEntry{},
			}
			close(rt.stopCh)
			close(rt.changed)
			s.stationRts[st.ID] = rt
		}
	}
}

func (s *Service) getStationLocked(id string) (store.Station, bool) {
	var out store.Station
	found := false
	s.store.View(func(d *store.Data) {
		for _, st := range d.Music.Stations {
			if st.ID == id {
				out = st
				found = true
				return
			}
		}
	})
	return out, found
}

func (s *Service) playlistMap() map[string]store.Playlist {
	m := map[string]store.Playlist{}
	s.store.View(func(d *store.Data) {
		for _, p := range d.Music.Playlists {
			m[p.ID] = p
		}
	})
	return m
}

func (s *Service) playlistNames(ids []string) []string {
	pm := s.playlistMap()
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		if p, ok := pm[id]; ok {
			names = append(names, p.Name)
		}
	}
	return names
}

// resolveStationTracks 解析电台来源曲目（有序、去重），区分 MP3 / 非 MP3 / 缺失。
func (s *Service) resolveStationTracks(st store.Station, refresh bool) (mp3 []Track, excludedNonMP3 int, missing int) {
	lib := s.Library("", "all", refresh)
	byID := make(map[string]Track, len(lib.Tracks))
	for _, t := range lib.Tracks {
		byID[t.ID] = t
	}
	seen := map[string]bool{}
	add := func(t Track) {
		if seen[t.ID] {
			return
		}
		seen[t.ID] = true
		if strings.EqualFold(t.Ext, ".mp3") {
			mp3 = append(mp3, t)
		} else {
			excludedNonMP3++
		}
	}
	if st.Source == StationSourceAll {
		for _, t := range lib.Tracks {
			add(t)
		}
		return mp3, excludedNonMP3, 0
	}
	pm := s.playlistMap()
	for _, pid := range dedupIDs(st.PlaylistIDs) {
		pl, ok := pm[pid]
		if !ok {
			continue
		}
		for _, tid := range pl.TrackIDs {
			t, ok := byID[tid]
			if !ok {
				missing++
				continue
			}
			add(t)
		}
	}
	return mp3, excludedNonMP3, missing
}

// buildStationItems 解析来源并探测 MP3，过滤非 MP3/损坏/缺失曲目。
func (s *Service) buildStationItems(st store.Station, refresh bool) (items []stationItem, excludedNonMP3, missing, invalid int, err error) {
	tracks, excludedNonMP3, missing := s.resolveStationTracks(st, refresh)
	for _, t := range tracks {
		p := s.AbsPath(t.ID)
		if p == "" {
			missing++
			continue
		}
		info, perr := probeMP3(p)
		if perr != nil {
			invalid++
			continue
		}
		items = append(items, stationItem{Track: t, Path: p, Info: info})
	}
	if len(items) == 0 {
		if excludedNonMP3 > 0 && invalid == 0 && missing == 0 {
			return nil, excludedNonMP3, missing, invalid, stationErr("no_mp3_tracks",
				"电台仅支持 MP3 连续流；所选来源的 %d 首曲目均为非 MP3，已拒绝创建/启动", excludedNonMP3)
		}
		return nil, excludedNonMP3, missing, invalid, stationErr("no_mp3_tracks",
			"电台仅支持 MP3 连续流；所选来源没有可用的 MP3 曲目（非 MP3 %d 首，无法解析 %d 首，缺失 %d 首）",
			excludedNonMP3, invalid, missing)
	}
	return items, excludedNonMP3, missing, invalid, nil
}

func stationWarnings(excludedNonMP3, missing, invalid int) []string {
	w := []string{}
	if excludedNonMP3 > 0 {
		w = append(w, fmt.Sprintf("已忽略 %d 首非 MP3 曲目：自建电台连续流仅支持 MP3（避免混合容器拼接导致破音）", excludedNonMP3))
	}
	if invalid > 0 {
		w = append(w, fmt.Sprintf("%d 首 MP3 无法解析或损坏，已忽略", invalid))
	}
	if missing > 0 {
		w = append(w, fmt.Sprintf("%d 首曲目在曲库中不存在，已忽略", missing))
	}
	return w
}

func (s *Service) normalizeStationInput(in StationInput, existing *store.Station) (store.Station, error) {
	var st store.Station
	if existing != nil {
		st = *existing
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		if existing == nil {
			return st, stationErr("invalid_name", "请填写电台名称")
		}
		name = existing.Name
	}
	if utf8.RuneCountInString(name) > 80 {
		return st, stationErr("invalid_name", "电台名称过长（最多 80 字）")
	}
	desc := strings.TrimSpace(in.Description)
	if utf8.RuneCountInString(desc) > 500 {
		return st, stationErr("invalid_description", "电台描述过长（最多 500 字）")
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		if existing != nil {
			source = existing.Source
		} else if len(dedupIDs(in.PlaylistIDs)) > 0 {
			source = StationSourcePlaylist
		} else {
			source = StationSourceAll
		}
	}
	if source != StationSourceAll && source != StationSourcePlaylist {
		return st, stationErr("invalid_source", "source 仅支持 all 或 playlists")
	}
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		if existing != nil && existing.Mode != "" {
			mode = existing.Mode
		} else {
			mode = StationModeSequential
		}
	}
	if mode != StationModeSequential && mode != StationModeRandom && mode != StationModeLoop {
		return st, stationErr("invalid_mode", "mode 仅支持 sequential / random / loop")
	}
	ids := dedupIDs(in.PlaylistIDs)
	if source == StationSourcePlaylist {
		if len(ids) == 0 {
			return st, stationErr("invalid_playlists", "请至少选择一个播放列表")
		}
		pm := s.playlistMap()
		for _, id := range ids {
			if _, ok := pm[id]; !ok {
				return st, stationErr("playlist_not_found", "播放列表不存在：%s", id)
			}
		}
	} else {
		ids = []string{}
	}
	st.Name = name
	st.Description = desc
	st.Source = source
	st.PlaylistIDs = ids
	st.Mode = mode
	return st, nil
}

// startStationLocked 启动电台（调用方持有 stationsMu）。prepped 非 nil 时复用已探测结果。
// 返回 warnings 与 error。
func (s *Service) startStationLocked(id string, prepped *stationBuild) ([]string, StationStatus, error) {
	st, ok := s.getStationLocked(id)
	if !ok {
		return nil, StationStatus{}, stationErr("station_not_found", "电台不存在")
	}
	// 已运行则直接返回
	if rt := s.stationRts[id]; rt != nil {
		rt.mu.Lock()
		active := rt.running && rt.current != nil
		rt.mu.Unlock()
		if active {
			status, _ := s.publicStatusLocked(id)
			return nil, status, nil
		}
	}
	var b *stationBuild
	if prepped != nil {
		b = prepped
	} else {
		var berr error
		b, berr = s.prepareStationBuild(st)
		if berr != nil {
			// 启动失败：把错误挂到 runtime 便于查看
			rt := s.stationRts[id]
			if rt == nil {
				rt = &stationRuntime{stationID: id, name: st.Name, description: st.Description, mode: st.Mode,
					running: false, stopped: true, changed: make(chan struct{}), stopCh: make(chan struct{}), history: []StationHistoryEntry{}}
				close(rt.stopCh)
				close(rt.changed)
				s.stationRts[id] = rt
			}
			rt.setLastError(berr.Error())
			return nil, StationStatus{}, berr
		}
	}
	now := time.Now()
	rt := newStationRuntime(st, b.items, b.excludedNonMP3, now)
	if old := s.stationRts[id]; old != nil {
		old.stop()
	}
	s.stationRts[id] = rt
	stamp := store.NowRFC3339()
	s.store.Update(func(d *store.Data) {
		for i := range d.Music.Stations {
			if d.Music.Stations[i].ID == id {
				d.Music.Stations[i].Running = true
				d.Music.Stations[i].UpdatedAt = stamp
			}
		}
	})
	go s.runScheduler(rt)
	status, _ := s.publicStatusLocked(id)
	return b.warnings(), status, nil
}

type stationBuild struct {
	station        store.Station
	items          []stationItem
	excludedNonMP3 int
	missing        int
	invalid        int
}

func (b *stationBuild) warnings() []string {
	return stationWarnings(b.excludedNonMP3, b.missing, b.invalid)
}

func (s *Service) prepareStationBuild(st store.Station) (*stationBuild, error) {
	items, excluded, missing, invalid, err := s.buildStationItems(st, true)
	if err != nil {
		return nil, err
	}
	return &stationBuild{station: st, items: items, excludedNonMP3: excluded, missing: missing, invalid: invalid}, nil
}

func (s *Service) runScheduler(rt *stationRuntime) {
	for {
		rt.mu.Lock()
		if !rt.running || rt.current == nil {
			rt.mu.Unlock()
			return
		}
		dur := rt.current.Info.Duration
		if dur <= 0 {
			dur = 1
		}
		nextAt := rt.currentStarted.Add(time.Duration(dur * float64(time.Second)))
		stopCh := rt.stopCh
		rt.mu.Unlock()

		if wait := time.Until(nextAt); wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-timer.C:
			case <-stopCh:
				timer.Stop()
				return
			}
		}
		rt.mu.Lock()
		if !rt.running || rt.current == nil {
			rt.mu.Unlock()
			return
		}
		// 若在等待期间时间线被重置（不应发生；运行中不做原地重配），按当前时间兜底。
		if rt.currentStarted.Add(time.Duration(rt.current.Info.Duration*float64(time.Second))).Sub(nextAt) > 50*time.Millisecond {
			rt.mu.Unlock()
			continue
		}
		rt.advanceLocked(nextAt)
		rt.mu.Unlock()
	}
}

func (s *Service) CreateStation(in StationInput) (*StationView, []string, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	st, err := s.normalizeStationInput(in, nil)
	if err != nil {
		return nil, nil, err
	}
	b, err := s.prepareStationBuild(st)
	if err != nil {
		return nil, nil, err
	}
	now := store.NowRFC3339()
	st.ID = store.NewID()
	st.CreatedAt = now
	st.UpdatedAt = now
	st.Running = false
	s.store.Update(func(d *store.Data) {
		d.Music.Stations = append(d.Music.Stations, st)
	})
	warnings := b.warnings()
	if in.Autostart {
		if _, _, err := s.startStationLocked(st.ID, b); err != nil {
			// 创建已成功，但自动开播失败：返回电台（stopped + last_error）
			v := s.viewForStationLocked(st.ID)
			return &v, warnings, nil
		}
	}
	v := s.viewForStationLocked(st.ID)
	return &v, warnings, nil
}

func (s *Service) UpdateStation(id string, in StationInput) (*StationView, []string, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	existing, ok := s.getStationLocked(id)
	if !ok {
		return nil, nil, stationErr("station_not_found", "电台不存在")
	}
	st, err := s.normalizeStationInput(in, &existing)
	if err != nil {
		return nil, nil, err
	}
	b, err := s.prepareStationBuild(st)
	if err != nil {
		return nil, nil, err
	}
	wasRunning := existing.Running
	if rt := s.stationRts[id]; rt != nil {
		rt.mu.Lock()
		wasRunning = wasRunning || rt.running
		rt.mu.Unlock()
	}
	stamp := store.NowRFC3339()
	st.UpdatedAt = stamp
	if wasRunning {
		st.Running = true
	} else {
		st.Running = false
	}
	s.store.Update(func(d *store.Data) {
		for i := range d.Music.Stations {
			if d.Music.Stations[i].ID == id {
				st.CreatedAt = d.Music.Stations[i].CreatedAt
				d.Music.Stations[i] = st
			}
		}
	})
	if wasRunning {
		now := time.Now()
		rt := newStationRuntime(st, b.items, b.excludedNonMP3, now)
		if old := s.stationRts[id]; old != nil {
			old.stop()
		}
		s.stationRts[id] = rt
		go s.runScheduler(rt)
	}
	v := s.viewForStationLocked(id)
	return &v, b.warnings(), nil
}

func (s *Service) DeleteStation(id string) error {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	if _, ok := s.getStationLocked(id); !ok {
		return stationErr("station_not_found", "电台不存在")
	}
	if rt := s.stationRts[id]; rt != nil {
		rt.stop()
		delete(s.stationRts, id)
	}
	s.store.Update(func(d *store.Data) {
		out := d.Music.Stations[:0]
		for _, st := range d.Music.Stations {
			if st.ID != id {
				out = append(out, st)
			}
		}
		if out == nil {
			out = []store.Station{}
		}
		d.Music.Stations = out
	})
	return nil
}

func (s *Service) StartStation(id string) (*StationView, []string, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	if _, ok := s.getStationLocked(id); !ok {
		return nil, nil, stationErr("station_not_found", "电台不存在")
	}
	warnings, _, err := s.startStationLocked(id, nil)
	if err != nil {
		return nil, nil, err
	}
	v := s.viewForStationLocked(id)
	return &v, warnings, nil
}

func (s *Service) StopStation(id string) (*StationView, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	if _, ok := s.getStationLocked(id); !ok {
		return nil, stationErr("station_not_found", "电台不存在")
	}
	if rt := s.stationRts[id]; rt != nil {
		rt.stop()
	}
	stamp := store.NowRFC3339()
	s.store.Update(func(d *store.Data) {
		for i := range d.Music.Stations {
			if d.Music.Stations[i].ID == id {
				d.Music.Stations[i].Running = false
				d.Music.Stations[i].UpdatedAt = stamp
			}
		}
	})
	v := s.viewForStationLocked(id)
	return &v, nil
}

func (s *Service) ListStations() []StationView {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	var stations []store.Station
	s.store.View(func(d *store.Data) {
		stations = append(stations, d.Music.Stations...)
	})
	// 稳定排序：按创建时间、ID
	sort.SliceStable(stations, func(i, j int) bool {
		if stations[i].CreatedAt == stations[j].CreatedAt {
			return stations[i].ID < stations[j].ID
		}
		return stations[i].CreatedAt < stations[j].CreatedAt
	})
	out := make([]StationView, 0, len(stations))
	for _, st := range stations {
		out = append(out, s.viewForStationLocked(st.ID))
	}
	return out
}

func (s *Service) GetStationView(id string) (*StationView, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	if _, ok := s.getStationLocked(id); !ok {
		return nil, stationErr("station_not_found", "电台不存在")
	}
	v := s.viewForStationLocked(id)
	return &v, nil
}

// publicStatusLocked 组装公开状态（调用方持有 stationsMu）。
func (s *Service) publicStatusLocked(id string) (StationStatus, bool) {
	st, ok := s.getStationLocked(id)
	if !ok {
		return StationStatus{}, false
	}
	now := time.Now()
	stream, m3u, page := stationURLs(id)
	rt := s.stationRts[id]
	if rt != nil {
		rt.mu.Lock()
		status := rt.snapshotLocked(now)
		rt.mu.Unlock()
		// 配置字段以最新持久化配置为准（运行中更新会重建 runtime，通常一致）
		status.Name = st.Name
		status.Description = st.Description
		status.Source = st.Source
		status.PlaylistIDs = cloneStrings(st.PlaylistIDs)
		status.Mode = st.Mode
		status.StreamURL, status.M3UURL, status.PageURL = stream, m3u, page
		return status, true
	}
	status := StationStatus{
		StationID:      id,
		Name:           st.Name,
		Description:    st.Description,
		Source:         st.Source,
		PlaylistIDs:    cloneStrings(st.PlaylistIDs),
		Mode:           st.Mode,
		Running:        false,
		Listeners:      0,
		Current:        nil,
		Next:           nil,
		Upcoming:       []StationTrackInfo{},
		History:        []StationHistoryEntry{},
		QueueLength:    0,
		ExcludedNonMP3: 0,
		LastError:      "",
		StreamURL:      stream,
		M3UURL:         m3u,
		PageURL:        page,
		ServerTime:     now.UTC().Format(time.RFC3339Nano),
		ServerTimeUnix: float64(now.UnixNano()) / 1e9,
	}
	return status, true
}

func (s *Service) viewForStationLocked(id string) StationView {
	st, ok := s.getStationLocked(id)
	if !ok {
		return StationView{}
	}
	status, _ := s.publicStatusLocked(id)
	v := StationView{
		ID:             st.ID,
		Name:           st.Name,
		Description:    st.Description,
		Source:         st.Source,
		PlaylistIDs:    cloneStrings(st.PlaylistIDs),
		PlaylistNames:  s.playlistNames(st.PlaylistIDs),
		Mode:           st.Mode,
		Running:        status.Running,
		CreatedAt:      st.CreatedAt,
		UpdatedAt:      st.UpdatedAt,
		Listeners:      status.Listeners,
		Current:        status.Current,
		Next:           status.Next,
		Upcoming:       status.Upcoming,
		History:        status.History,
		QueueLength:    status.QueueLength,
		ExcludedNonMP3: status.ExcludedNonMP3,
		LastError:      status.LastError,
		StreamURL:      status.StreamURL,
		M3UURL:         status.M3UURL,
		PageURL:        status.PageURL,
		ServerTime:     status.ServerTime,
		ServerTimeUnix: status.ServerTimeUnix,
	}
	if status.Running {
		v.TrackCount = status.QueueLength
	} else {
		tracks, excluded, _ := s.resolveStationTracks(st, false)
		v.TrackCount = len(tracks)
		v.ExcludedNonMP3 = excluded
	}
	return v
}

// PublicStationStatus 公开状态（不需要登录）：/radio/{id}/status。
func (s *Service) PublicStationStatus(id string) (StationStatus, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	status, ok := s.publicStatusLocked(id)
	if !ok {
		return StationStatus{}, stationErr("station_not_found", "电台不存在")
	}
	return status, nil
}

// StationStreamInfo 供 HTTP 层在开流前获取基础信息（404/503 映射与响应头）。
type StationStreamInfo struct {
	ID          string
	Name        string
	Running     bool
	TrackTitle  string
	TrackArtist string
	BitrateKbps int
	Serial      int64
}

// StationStreamMeta 返回电台流基础元信息（不占用听众数）。
func (s *Service) StationStreamMeta(id string) (StationStreamInfo, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	st, ok := s.getStationLocked(id)
	if !ok {
		return StationStreamInfo{}, stationErr("station_not_found", "电台不存在")
	}
	info := StationStreamInfo{ID: id, Name: st.Name}
	if rt := s.stationRts[id]; rt != nil {
		rt.mu.Lock()
		if rt.running && rt.current != nil {
			info.Running = true
			info.TrackTitle = rt.current.Track.Title
			info.TrackArtist = rt.current.Track.Artist
			info.BitrateKbps = rt.current.Info.BitrateKbps
			info.Serial = rt.serial
		}
		rt.mu.Unlock()
	}
	return info, nil
}

// StationM3U 生成 .m3u 播放列表文本（绝对流地址；对名称做换行注入清洗）。
func (s *Service) StationM3U(id, baseURL string) (string, string, error) {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	st, ok := s.getStationLocked(id)
	if !ok {
		return "", "", stationErr("station_not_found", "电台不存在")
	}
	name := sanitizeM3ULine(st.Name)
	if name == "" {
		name = "CCA80 Radio"
	}
	streamURL := strings.TrimRight(baseURL, "/") + "/radio/" + id + "/stream"
	var sb strings.Builder
	sb.WriteString("#EXTM3U\n")
	sb.WriteString(fmt.Sprintf("#EXTINF:-1,%s\n", name))
	sb.WriteString(streamURL + "\n")
	return sb.String(), name, nil
}

func sanitizeM3ULine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, ",", " ")
	return strings.TrimSpace(s)
}

// getRuntime 供流 handler 查找运行时。
func (s *Service) getRuntime(id string) *stationRuntime {
	s.stationsMu.Lock()
	defer s.stationsMu.Unlock()
	return s.stationRts[id]
}

// MarshalStationStatusJSON 仅用于测试/调试的稳定 JSON 序列化辅助。
func MarshalStationStatusJSON(st StationStatus) []byte {
	b, _ := json.Marshal(st)
	return b
}

// 保证 context 引入被流实现使用（station_stream.go 同包）。
var _ = context.Background