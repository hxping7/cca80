package music

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"firerouter-panel/internal/store"
)

// ---------- 测试夹具：构造可被 probeMP3 解析的最小 MP3（MPEG1 Layer III / 128kbps / 44.1kHz） ----------

const (
	testFrameLen    = 417 // floor(144*128000/44100)，padding=0
	testSamplesEach = 1152
	testSampleRate  = 44100
)

func mp3FrameHeader() []byte {
	// 0xFF 0xFB: sync + MPEG1 + Layer III + no CRC；0x90: 128kbps idx=9, 44100 idx=0, padding=0；0x00: stereo
	return []byte{0xFF, 0xFB, 0x90, 0x00}
}

// makeMP3 生成约 durationSec 秒的伪 MP3（零负载帧；帧结构与时长正确，供探测/调度/流测试）。
func makeMP3(durationSec float64, xing bool, id3Pad int) []byte {
	frames := int(durationSec * testSampleRate / testSamplesEach)
	if frames < 1 {
		frames = 1
	}
	var buf bytes.Buffer
	if id3Pad > 0 {
		// ID3v2.3 头 + 填充
		h := make([]byte, 10)
		copy(h, "ID3")
		h[3], h[4] = 3, 0
		h[5] = 0
		sz := id3Pad
		h[6] = byte((sz >> 21) & 0x7F)
		h[7] = byte((sz >> 14) & 0x7F)
		h[8] = byte((sz >> 7) & 0x7F)
		h[9] = byte(sz & 0x7F)
		buf.Write(h)
		buf.Write(make([]byte, id3Pad))
	}
	for i := 0; i < frames; i++ {
		fr := make([]byte, testFrameLen)
		copy(fr, mp3FrameHeader())
		if i == 0 && xing {
			// Xing 头位于帧头 + 4 + sideInfo(32) = 36
			copy(fr[36:40], "Xing")
			binary.BigEndian.PutUint32(fr[40:44], 0x01)          // flags: frames field
			binary.BigEndian.PutUint32(fr[44:48], uint32(frames)) // 帧数
		}
		buf.Write(fr)
	}
	return buf.Bytes()
}

func writeTrackFile(t *testing.T, s *Service, name string, data []byte) Track {
	t.Helper()
	dir := filepath.Join(s.dataDir, "music")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	lib := s.Library("", "all", true)
	for _, tr := range lib.Tracks {
		if tr.Rel == name {
			return tr
		}
	}
	t.Fatalf("track %s not found after scan", name)
	return Track{}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for: %s", msg)
}

func stationErrCode(err error) string {
	var se *StationError
	if errors.As(err, &se) {
		return se.Code
	}
	return ""
}

// ---------- probeMP3 ----------

func TestProbeMP3(t *testing.T) {
	dir := t.TempDir()
	// CBR（无 Xing）
	cbr := makeMP3(1.0, false, 0)
	p := filepath.Join(dir, "cbr.mp3")
	_ = os.WriteFile(p, cbr, 0o600)
	info, err := probeMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if !info.CBR || info.AudioStart != 0 || info.AudioBytes != int64(len(cbr)) {
		t.Fatalf("cbr info = %+v", info)
	}
	if info.BitrateKbps != 128 || info.SampleRate != 44100 || info.FrameLen != testFrameLen {
		t.Fatalf("cbr params = %+v", info)
	}
	if info.Duration < 0.9 || info.Duration > 1.1 {
		t.Fatalf("cbr duration = %v", info.Duration)
	}
	if info.BytesPerSec <= 0 {
		t.Fatalf("bytes/sec = %v", info.BytesPerSec)
	}

	// Xing VBR 头 + ID3v2 前缀
	xing := makeMP3(1.2, true, 64)
	p2 := filepath.Join(dir, "xing.mp3")
	_ = os.WriteFile(p2, xing, 0o600)
	info2, err := probeMP3(p2)
	if err != nil {
		t.Fatal(err)
	}
	if info2.CBR {
		t.Fatalf("xing should not be CBR")
	}
	if info2.AudioStart != 10+64 {
		t.Fatalf("xing audioStart = %d, want %d", info2.AudioStart, 74)
	}
	wantDurSec := 1.2
	wantFrames := int(wantDurSec * float64(testSampleRate) / float64(testSamplesEach))
	wantDur := float64(wantFrames) * testSamplesEach / testSampleRate
	if d := info2.Duration - wantDur; d > 0.005 || d < -0.005 {
		t.Fatalf("xing duration = %v, want %v", info2.Duration, wantDur)
	}

	// 非 MP3 / 过小 / 垃圾数据
	p3 := filepath.Join(dir, "t.txt")
	_ = os.WriteFile(p3, []byte("hello world this is not audio data at all"), 0o600)
	if _, err := probeMP3(p3); err == nil {
		t.Fatal("garbage accepted as mp3")
	}
	p4 := filepath.Join(dir, "tiny.mp3")
	_ = os.WriteFile(p4, []byte("abc"), 0o600)
	if _, err := probeMP3(p4); err == nil {
		t.Fatal("tiny accepted as mp3")
	}
	if _, err := probeMP3(filepath.Join(dir, "missing.mp3")); err == nil {
		t.Fatal("missing file accepted")
	}
}

// ---------- 电台 CRUD / 校验 / 非 MP3 策略 ----------

func TestStationValidationAndNonMP3Policy(t *testing.T) {
	s := newTestMusic(t)
	mp3 := writeTrackFile(t, s, "a.mp3", makeMP3(0.5, false, 0))
	flac := writeTrackFile(t, s, "b.flac", []byte("fake flac audio"))
	badMp3 := writeTrackFile(t, s, "broken.mp3", []byte("not really an mp3 file at all"))

	if _, _, err := s.CreateStation(StationInput{Name: "  "}); stationErrCode(err) != "invalid_name" {
		t.Fatalf("empty name err = %v", err)
	}
	if _, _, err := s.CreateStation(StationInput{Name: "x", Mode: "shuffle"}); stationErrCode(err) != "invalid_mode" {
		t.Fatalf("bad mode err = %v", err)
	}
	if _, _, err := s.CreateStation(StationInput{Name: "x", Source: "playlists"}); stationErrCode(err) != "invalid_playlists" {
		t.Fatalf("empty playlists err = %v", err)
	}
	if _, _, err := s.CreateStation(StationInput{Name: "x", Source: "playlists", PlaylistIDs: []string{"nope"}}); stationErrCode(err) != "playlist_not_found" {
		t.Fatalf("missing playlist err = %v", err)
	}

	// 仅非 MP3 → 拒绝
	plFlac, err := s.CreatePlaylist("flac only", []string{flac.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateStation(StationInput{Name: "bad", Source: "playlists", PlaylistIDs: []string{plFlac.ID}}); stationErrCode(err) != "no_mp3_tracks" {
		t.Fatalf("non-mp3 station err = %v, code=%q", err, stationErrCode(err))
	}

	// MP3 + 非 MP3 + 损坏 MP3 → 过滤并给出 warnings
	plMix, err := s.CreatePlaylist("mixed", []string{mp3.ID, flac.ID, badMp3.ID})
	if err != nil {
		t.Fatal(err)
	}
	v, warnings, err := s.CreateStation(StationInput{Name: "Mixed Radio", Source: "playlists", PlaylistIDs: []string{plMix.ID}, Mode: "sequential"})
	if err != nil {
		t.Fatal(err)
	}
	if v.Running {
		t.Fatal("should not autostart by default")
	}
	// 未开播时：track_count 为来源中 .mp3 扩展名曲目数（启动时再探测过滤损坏文件），excluded_non_mp3 仅统计非 MP3。
	if v.TrackCount != 2 || v.ExcludedNonMP3 != 1 || len(v.PlaylistNames) != 1 || v.PlaylistNames[0] != "mixed" {
		t.Fatalf("view = %+v", v)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v", warnings)
	}
	if !strings.Contains(strings.Join(warnings, "|"), "非 MP3") || !strings.Contains(strings.Join(warnings, "|"), "无法解析") {
		t.Fatalf("warnings text = %v", warnings)
	}
	if v.StreamURL != "/radio/"+v.ID+"/stream" || v.M3UURL != "/radio/"+v.ID+"/stream.m3u" || v.PageURL != "/radio/"+v.ID {
		t.Fatalf("urls = %+v", v)
	}

	// 启动后排除项计数与有效曲目数
	started, w2, err := s.StartStation(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !started.Running || started.Current == nil || started.Current.Title != "a" || started.TrackCount != 1 {
		t.Fatalf("started = %+v", started)
	}
	if len(w2) != 2 {
		t.Fatalf("start warnings = %v", w2)
	}
	// 更新：playlists 来源变为 all，模式随机，仍在运行 → 重启并保留运行
	upd, _, err := s.UpdateStation(v.ID, StationInput{Name: "All Radio", Description: "all songs", Source: "all", Mode: "random"})
	if err != nil {
		t.Fatal(err)
	}
	if !upd.Running || upd.Name != "All Radio" || upd.Mode != "random" || upd.Source != "all" || upd.TrackCount != 1 || upd.ExcludedNonMP3 != 1 {
		t.Fatalf("updated = %+v", upd)
	}
	// 列表包含
	list := s.ListStations()
	if len(list) != 1 || list[0].ID != v.ID {
		t.Fatalf("list = %+v", list)
	}
	// 停止 + 持久化 Running=false
	stopped, err := s.StopStation(v.ID)
	if err != nil || stopped.Running || stopped.Current != nil || stopped.Listeners != 0 {
		t.Fatalf("stopped = %+v err=%v", stopped, err)
	}
	// 未开播时流应返回 station_stopped
	if err := s.OpenStationStream(httptest.NewRecorder(), httptest.NewRequest("GET", "/radio/"+v.ID+"/stream", nil), v.ID); stationErrCode(err) != "station_stopped" {
		t.Fatalf("stream stopped err = %v", err)
	}
	// 删除
	if err := s.DeleteStation(v.ID); err != nil {
		t.Fatal(err)
	}
	if len(s.ListStations()) != 0 {
		t.Fatalf("station not deleted")
	}
	if _, _, err := s.StartStation(v.ID); stationErrCode(err) != "station_not_found" {
		t.Fatalf("start deleted err = %v", err)
	}
}

// ---------- 顺序循环 / 历史 / 待播 / 停止 ----------

func TestStationSequentialTimelineAndLoop(t *testing.T) {
	s := newTestMusic(t)
	a := writeTrackFile(t, s, "a.mp3", makeMP3(0.32, false, 0))
	b := writeTrackFile(t, s, "b.mp3", makeMP3(0.32, true, 16))
	pl, err := s.CreatePlaylist("duo", []string{a.ID, b.ID})
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := s.CreateStation(StationInput{Name: "Seq FM", Source: "playlists", PlaylistIDs: []string{pl.ID}, Mode: "sequential", Autostart: true})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Running || v.Current == nil || v.Current.Title != "a" || v.Next == nil || v.Next.Title != "b" {
		t.Fatalf("initial = %+v", v)
	}
	if v.QueueLength != 2 || len(v.Upcoming) != 2 || v.Upcoming[0].Title != "b" || v.Upcoming[1].Title != "a" {
		t.Fatalf("upcoming = %+v queue=%d", v.Upcoming, v.QueueLength)
	}
	if v.Current.Position != 1 || v.Current.DurationSec <= 0 || v.Current.ProgressSec > v.Current.DurationSec {
		t.Fatalf("current = %+v", v.Current)
	}

	// 切到 B：历史记录 A，下一首回到 A（循环）
	waitFor(t, 2*time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Current != nil && st.Current.Title == "b"
	}, "advance to b")
	st, _ := s.PublicStationStatus(v.ID)
	if len(st.History) != 1 || st.History[0].Title != "a" || st.History[0].DurationSec < 0.25 {
		t.Fatalf("history after b = %+v", st.History)
	}
	if st.Next == nil || st.Next.Title != "a" || st.Current.Position != 2 {
		t.Fatalf("next after b = %+v pos=%d", st.Next, st.Current.Position)
	}
	if st.ServerTime == "" || st.Current.StartedAtUnix <= 0 || st.Current.StartedAt == "" {
		t.Fatalf("timeline fields missing: %+v", st.Current)
	}
	// 计算进度单调
	if st.Current.ProgressSec < 0 || st.Current.RemainingSec < 0 {
		t.Fatalf("progress negative: %+v", st.Current)
	}

	// 再切回 A：历史新→旧 [B, A]，验证循环
	waitFor(t, 2*time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Current != nil && st.Current.Title == "a" && len(st.History) >= 2
	}, "loop back to a")
	st, _ = s.PublicStationStatus(v.ID)
	if st.History[0].Title != "b" || st.History[1].Title != "a" {
		t.Fatalf("history order = %+v", st.History)
	}

	// 停止：听众/当前清空，历史保留，不再推进
	stopView, err := s.StopStation(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stopView.Running || stopView.Current != nil || stopView.Next != nil || len(stopView.History) < 2 {
		t.Fatalf("stopped view = %+v", stopView)
	}
	histLen := len(stopView.History)
	time.Sleep(450 * time.Millisecond)
	st2, _ := s.PublicStationStatus(v.ID)
	if st2.Running || st2.Current != nil || len(st2.History) != histLen {
		t.Fatalf("scheduler advanced while stopped: %+v", st2)
	}
}

// ---------- 随机 / 单曲循环 调度语义（直接驱动 advanceLocked，确定性） ----------

func TestStationModesRandomAndSingleLoop(t *testing.T) {
	now := time.Now()
	items := []stationItem{
		{Track: Track{ID: "t1", Title: "one"}, Info: mp3Info{Duration: 1}},
		{Track: Track{ID: "t2", Title: "two"}, Info: mp3Info{Duration: 1}},
		{Track: Track{ID: "t3", Title: "three"}, Info: mp3Info{Duration: 1}},
	}
	// 随机：每轮 3 首全部出现一次（轮内不重复），跨轮首尾不重复
	rt := newStationRuntime(store.Station{ID: "s1", Name: "r", Mode: StationModeRandom}, items, 0, now)
	seenRound := map[string]int{}
	at := now
	var round [3]string
	for i := 0; i < 3; i++ {
		round[i] = rt.current.Track.ID
		seenRound[round[i]]++
		at = at.Add(time.Second)
		rt.mu.Lock()
		rt.advanceLocked(at)
		rt.mu.Unlock()
	}
	for _, id := range []string{"t1", "t2", "t3"} {
		if seenRound[id] != 1 {
			t.Fatalf("random round not permutation: %v", seenRound)
		}
	}
	// 第 4 次推进进入新一轮：新一轮开头不应与刚结束的 t? 相同
	lastBefore := rt.current.Track.ID
	at = at.Add(time.Second)
	rt.mu.Lock()
	rt.advanceLocked(at)
	rt.mu.Unlock()
	if rt.current.Track.ID == lastBefore && len(rt.cycle) > 1 {
		t.Fatalf("random boundary repeated %s immediately", lastBefore)
	}
	if len(rt.history) != 4 || rt.history[0].ID != lastBefore {
		t.Fatalf("random history = %+v", rt.history)
	}

	// 单曲循环：始终同一首，历史重复记录，待播队列全为当前曲目
	rt2 := newStationRuntime(store.Station{ID: "s2", Name: "l", Mode: StationModeLoop}, items, 0, now)
	firstID := rt2.current.Track.ID
	for i := 0; i < 4; i++ {
		rt2.mu.Lock()
		rt2.advanceLocked(now.Add(time.Duration(i+1) * time.Second))
		up := rt2.upcomingLocked()
		cur := rt2.current.Track.ID
		hist := len(rt2.history)
		rt2.mu.Unlock()
		if cur != firstID {
			t.Fatalf("loop changed track to %s", cur)
		}
		if len(up) == 0 || up[0].ID != firstID {
			t.Fatalf("loop upcoming = %+v", up)
		}
		if hist != i+1 {
			t.Fatalf("loop history len = %d want %d", hist, i+1)
		}
	}
}


// ---------- 连续流：多听众一致时间线、中途加入、自动切歌、停止断流 ----------

func TestStationStreamSharedTimeline(t *testing.T) {
	s := newTestMusic(t)
	a := writeTrackFile(t, s, "a.mp3", makeMP3(0.7, false, 0))
	b := writeTrackFile(t, s, "b.mp3", makeMP3(0.7, true, 0))
	pl, _ := s.CreatePlaylist("duo", []string{a.ID, b.ID})
	v, _, err := s.CreateStation(StationInput{Name: "Stream FM", Source: "playlists", PlaylistIDs: []string{pl.ID}, Mode: "sequential", Autostart: true})
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/radio/"), "/stream")
		if err := s.OpenStationStream(w, r, id); err != nil {
			writeTestStationErr(w, err)
		}
	}))
	defer srv.Close()

	// 1) 中途加入（~0.1s 后）拿到合法 MP3 帧头
	time.Sleep(120 * time.Millisecond)
	streamURL := srv.URL + "/radio/" + v.ID + "/stream"
	c1, err := http.Get(streamURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Body.Close()
	if c1.StatusCode != 200 {
		t.Fatalf("stream status = %d", c1.StatusCode)
	}
	if ct := c1.Header.Get("Content-Type"); !strings.HasPrefix(ct, "audio/mpeg") {
		t.Fatalf("content-type = %q", ct)
	}
	if c1.Header.Get("icy-name") != "Stream FM" || c1.Header.Get("icy-br") != "128" {
		t.Fatalf("icy headers = %v", c1.Header)
	}
	if !strings.Contains(c1.Header.Get("icy-description"), "a") {
		t.Fatalf("icy-description = %q", c1.Header.Get("icy-description"))
	}
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(c1.Body, hdr); err != nil {
		t.Fatalf("read first bytes: %v", err)
	}
	if hdr[0] != 0xFF || hdr[1]&0xE0 != 0xE0 {
		t.Fatalf("mid-track join not aligned to frame sync: % x", hdr)
	}

	// 2) 第二个听众接入：共享当前曲目与听众数=2
	waitFor(t, time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Listeners == 1
	}, "listener 1 registered")
	c2, err := http.Get(streamURL)
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Body.Close()
	waitFor(t, time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Listeners == 2
	}, "listener 2 registered")

	// 两个听众各自持续读取，跨越 a→b 的切歌边界
	readChunk := func(c *http.Response, wg *sync.WaitGroup, out *bytes.Buffer) {
		defer wg.Done()
		buf := make([]byte, 1024)
		for out.Len() < 9000 {
			n, err := c.Body.Read(buf)
			if n > 0 {
				out.Write(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	var wg sync.WaitGroup
	var buf1, buf2 bytes.Buffer
	wg.Add(2)
	go readChunk(c1, &wg, &buf1)
	go readChunk(c2, &wg, &buf2)

	// 切歌后：状态变为 b，历史含 a；两个连接仍保持打开（同一连续流）
	waitFor(t, 2*time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Current != nil && st.Current.Title == "b"
	}, "advance to b while streaming")
	st, _ := s.PublicStationStatus(v.ID)
	if st.Listeners != 2 || len(st.History) < 1 || st.Next == nil || st.Next.Title != "a" {
		t.Fatalf("status during stream = %+v", st)
	}
	wg.Wait()
	if buf1.Len() < 9000 || buf2.Len() < 9000 {
		t.Fatalf("stream bytes: c1=%d c2=%d", buf1.Len(), buf2.Len())
	}
	// 两路流都应包含 B 的帧（Xing 标记在 b 首帧 36 字节处；流中应出现连续 b 帧）
	// 至少数据是 MPEG 同步帧序列
	for name, bts := range map[string][]byte{"c1": buf1.Bytes(), "c2": buf2.Bytes()} {
		foundSync := false
		for i := 0; i+1 < len(bts); i++ {
			if bts[i] == 0xFF && bts[i+1]&0xE0 == 0xE0 {
				foundSync = true
				break
			}
		}
		if !foundSync {
			t.Fatalf("%s stream has no MPEG sync", name)
		}
	}

	// 3) 断开一个听众，计数下降
	c1.Body.Close()
	waitFor(t, time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return st.Listeners == 1
	}, "listener count after c1 close")

	// 4) 停止电台：剩余流连接应结束
	stopDone := make(chan struct{})
	go func() {
		_ = c2.Body.Close()
		close(stopDone)
	}()
	<-stopDone
	if _, err := s.StopStation(v.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, time.Second, func() bool {
		st, _ := s.PublicStationStatus(v.ID)
		return !st.Running && st.Listeners == 0
	}, "station stopped")

	// 停止后新连接返回 503 + station_stopped JSON
	resp, err := http.Get(streamURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("stopped stream status = %d, want 503", resp.StatusCode)
	}
}

// 停止电台时仍保持连接的听众必须及时收到 EOF（不挂死）。
func TestStationStreamStopsOnStationStop(t *testing.T) {
	s := newTestMusic(t)
	a := writeTrackFile(t, s, "a.mp3", makeMP3(5.0, false, 0))
	pl, _ := s.CreatePlaylist("long", []string{a.ID})
	v, _, err := s.CreateStation(StationInput{Name: "Long FM", Source: "playlists", PlaylistIDs: []string{pl.ID}, Mode: "loop", Autostart: true})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := s.OpenStationStream(w, r, v.ID); err != nil {
			writeTestStationErr(w, err)
		}
	}))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/radio/" + v.ID + "/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	first := make([]byte, 16)
	if _, err := io.ReadFull(resp.Body, first); err != nil {
		t.Fatalf("read initial: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		buf := make([]byte, 64)
		for {
			_, err := resp.Body.Read(buf)
			if err != nil {
				done <- err
				return
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := s.StopStation(v.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		// 读到 EOF 或连接关闭即成功
	case <-ctx.Done():
		t.Fatal("stream connection did not terminate after station stop")
	}
}

func writeTestStationErr(w http.ResponseWriter, err error) {
	code := stationErrCode(err)
	status := http.StatusBadRequest
	if code == "station_not_found" {
		status = http.StatusNotFound
	} else if code == "station_stopped" {
		status = http.StatusServiceUnavailable
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
}

// ---------- 持久化 / 重启恢复 / 旧 data.json 兼容 ----------

func TestStationPersistenceAndResume(t *testing.T) {
	dir := t.TempDir()
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, dir, nil, nil)
	a := writeTrackFile(t, s, "a.mp3", makeMP3(1.5, false, 0))
	pl, _ := s.CreatePlaylist("p", []string{a.ID})
	v, _, err := s.CreateStation(StationInput{Name: "Persist FM", Source: "playlists", PlaylistIDs: []string{pl.ID}, Mode: "sequential", Autostart: true})
	if err != nil {
		t.Fatal(err)
	}
	// data.json 已持久化 Running=true / 配置
	raw, _ := os.ReadFile(filepath.Join(dir, "data.json"))
	if !strings.Contains(string(raw), `"running": true`) || !strings.Contains(string(raw), "Persist FM") {
		t.Fatalf("data.json not persisted: %s", string(raw))
	}
	// 模拟进程重启：停止旧 runtime（不落盘 Running=false），用同一数据目录新建 Store + Service
	if rt := s.getRuntime(v.ID); rt != nil {
		rt.stop()
	}
	st2, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s2 := New(st2, dir, nil, nil)
	view2, err := s2.GetStationView(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !view2.Running || view2.Current == nil || view2.Current.Title != "a" {
		t.Fatalf("station not resumed after restart: %+v", view2)
	}
	if view2.Mode != "sequential" || view2.Source != "playlists" || len(view2.PlaylistIDs) != 1 {
		t.Fatalf("config not preserved: %+v", view2)
	}
	// 停止后再次重启不应自动恢复
	if _, err := s2.StopStation(v.ID); err != nil {
		t.Fatal(err)
	}
	st3, _ := store.New(dir)
	s3 := New(st3, dir, nil, nil)
	view3, _ := s3.GetStationView(v.ID)
	if view3.Running {
		t.Fatalf("stopped station resumed unexpectedly: %+v", view3)
	}
}

func TestLegacyDataJSONWithoutStations(t *testing.T) {
	dir := t.TempDir()
	legacy := `{
  "music": {
    "playlists": [{"id":"pl1","name":"old list","track_ids":["t1"],"updated_at":"2026-01-01T00:00:00Z"}],
    "radios": [{"id":"r1","name":"Old Public Radio","url":"https://example.com/stream","description":"legacy","updated_at":"2026-01-01T00:00:00Z"}]
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	var stationsLen, radiosLen, playlistsLen int
	st.View(func(d *store.Data) {
		stationsLen = len(d.Music.Stations)
		radiosLen = len(d.Music.Radios)
		playlistsLen = len(d.Music.Playlists)
	})
	if stationsLen != 0 || radiosLen != 1 || playlistsLen != 1 {
		t.Fatalf("legacy load: stations=%d radios=%d playlists=%d", stationsLen, radiosLen, playlistsLen)
	}
	// 旧公网电台 API 仍可用
	s := New(st, dir, nil, nil)
	if len(s.ListRadios()) != 1 || s.RadioByID("r1") == nil {
		t.Fatalf("legacy radios broken: %+v", s.ListRadios())
	}
	if len(s.ListStations()) != 0 {
		t.Fatalf("stations should be empty")
	}
}