package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 构造最小 MPEG1 Layer III 128kbps 44.1kHz 伪 MP3（帧结构/时长正确）。
func testMP3Bytes(durationSec float64) []byte {
	const frameLen = 417
	frames := int(durationSec * 44100 / 1152)
	if frames < 1 {
		frames = 1
	}
	var buf bytes.Buffer
	for i := 0; i < frames; i++ {
		fr := make([]byte, frameLen)
		copy(fr, []byte{0xFF, 0xFB, 0x90, 0x00})
		buf.Write(fr)
	}
	return buf.Bytes()
}

func writeAppMusic(t *testing.T, a *App, name string, data []byte) string {
	t.Helper()
	dir := filepath.Join(a.store.Dir(), "music")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	a.music.Refresh()
	lib := a.music.Library("", "all", false)
	for _, tr := range lib.Tracks {
		if tr.Rel == name {
			return tr.ID
		}
	}
	t.Fatalf("track %s not found", name)
	return ""
}

func jsonBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("invalid json (%d): %s", rec.Code, rec.Body.String())
	}
	return m
}

func TestStationsAPIRequiresAuth(t *testing.T) {
	a := newTestApp(t)
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/music/stations"},
		{"POST", "/api/music/stations"},
		{"PUT", "/api/music/stations/x"},
		{"DELETE", "/api/music/stations/x"},
		{"POST", "/api/music/stations/x/start"},
		{"POST", "/api/music/stations/x/stop"},
		{"GET", "/api/music/stations/x/status"},
		{"GET", "/api/music/stations/x/stream"},
	} {
		rec := doReq(t, a, tc.method, tc.path, "", "")
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without auth = %d, want 401", tc.method, tc.path, rec.Code)
		}
	}
	// 公开入口无需登录（未知电台 → 404 JSON/HTML，而非 401）
	for _, p := range []string{"/radio/nope/status", "/radio/nope/stream", "/radio/nope/stream.m3u", "/radio/nope"} {
		rec := doReq(t, a, "GET", p, "", "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("public %s = %d, want 404", p, rec.Code)
		}
		if rec.Code == 401 {
			t.Errorf("public %s unexpectedly requires auth", p)
		}
	}
}

func TestStationsAPIFlow(t *testing.T) {
	a := newTestApp(t)
	tok := login(t, a)
	mp3A := writeAppMusic(t, a, "alpha.mp3", testMP3Bytes(0.6))
	mp3B := writeAppMusic(t, a, "beta.mp3", testMP3Bytes(0.8))
	flacID := writeAppMusic(t, a, "gamma.flac", []byte("fake flac audio content"))

	// 建播放列表（含非 MP3，验证过滤 warning）
	rec := doReq(t, a, "POST", "/api/music/playlists", tok,
		`{"name":"电台歌单","track_ids":["`+mp3A+`","`+flacID+`","`+mp3B+`"]}`)
	if rec.Code != 200 {
		t.Fatalf("create playlist %d: %s", rec.Code, rec.Body.String())
	}
	plID := jsonBody(t, rec)["playlist"].(map[string]any)["id"].(string)

	// 仅非 MP3 → 400 no_mp3_tracks
	rec = doReq(t, a, "POST", "/api/music/playlists", tok, `{"name":"flac only","track_ids":["`+flacID+`"]}`)
	flacPl := jsonBody(t, rec)["playlist"].(map[string]any)["id"].(string)
	rec = doReq(t, a, "POST", "/api/music/stations", tok,
		`{"name":"Bad","source":"playlists","playlist_ids":["`+flacPl+`"],"mode":"sequential"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-mp3 station status = %d: %s", rec.Code, rec.Body.String())
	}
	if errObj := jsonBody(t, rec)["error"].(map[string]any); errObj["code"] != "no_mp3_tracks" {
		t.Fatalf("non-mp3 error = %v", errObj)
	}

	// 创建并自动开播（名称包含 HTML/换行，验证转义与 m3u 注入清洗）
	rec = doReq(t, a, "POST", "/api/music/stations", tok,
		`{"name":"测试 <b>电台</b>\nINJECT","description":"自建 <script>alert(1)</script>","source":"playlists","playlist_ids":["`+plID+`"],"mode":"sequential","autostart":true}`)
	if rec.Code != 200 {
		t.Fatalf("create station %d: %s", rec.Code, rec.Body.String())
	}
	body := jsonBody(t, rec)
	warnings := body["warnings"].([]any)
	if len(warnings) != 1 || !strings.Contains(warnings[0].(string), "非 MP3") {
		t.Fatalf("warnings = %v", warnings)
	}
	stView := body["station"].(map[string]any)
	id := stView["id"].(string)
	if stView["running"] != true || stView["track_count"].(float64) != 2 || stView["excluded_non_mp3"].(float64) != 1 {
		t.Fatalf("station view = %v", stView)
	}
	cur := stView["current"].(map[string]any)
	if cur["title"] != "alpha" || stView["next"].(map[string]any)["title"] != "beta" {
		t.Fatalf("current/next = %v / %v", cur, stView["next"])
	}
	if stView["stream_url"] != "/radio/"+id+"/stream" || stView["page_url"] != "/radio/"+id {
		t.Fatalf("urls = %v", stView)
	}

	// 列表与状态
	rec = doReq(t, a, "GET", "/api/music/stations", tok, "")
	if rec.Code != 200 || len(jsonBody(t, rec)["stations"].([]any)) != 1 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, a, "GET", "/api/music/stations/"+id+"/status", tok, "")
	if rec.Code != 200 || jsonBody(t, rec)["running"] != true {
		t.Fatalf("admin status = %d %s", rec.Code, rec.Body.String())
	}
	// 公开状态（不登录）
	pub := doReq(t, a, "GET", "/radio/"+id+"/status", "", "")
	if pub.Code != 200 || pub.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("public status = %d %v", pub.Code, pub.Header())
	}
	pubSt := jsonBody(t, pub)
	if pubSt["station_id"] != id || pubSt["current"].(map[string]any)["title"] != "alpha" || pubSt["mode"] != "sequential" {
		t.Fatalf("public status body = %v", pubSt)
	}

	// HEAD 流：公开 /radio 与管理 API alias 都返回 audio/mpeg + icy 头
	head := doReq(t, a, "HEAD", "/radio/"+id+"/stream", "", "")
	if head.Code != 200 {
		t.Fatalf("public HEAD stream = %d: %s", head.Code, head.Body.String())
	}
	if !strings.HasPrefix(head.Header().Get("Content-Type"), "audio/mpeg") ||
		head.Header().Get("icy-name") == "" || head.Header().Get("icy-description") == "" || head.Header().Get("icy-br") != "128" {
		t.Fatalf("stream headers = %v", head.Header())
	}
	headAdmin := doReq(t, a, "HEAD", "/api/music/stations/"+id+"/stream", tok, "")
	if headAdmin.Code != 200 {
		t.Fatalf("admin HEAD stream = %d: %s", headAdmin.Code, headAdmin.Body.String())
	}
	headNoAuth := doReq(t, a, "HEAD", "/api/music/stations/"+id+"/stream", "", "")
	if headNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("admin stream without auth = %d", headNoAuth.Code)
	}

	// .m3u：无鉴权、含绝对流地址、换行/逗号已清洗（不产生注入行）
	m3u := doReq(t, a, "GET", "/radio/"+id+"/stream.m3u", "", "")
	if m3u.Code != 200 || !strings.HasPrefix(m3u.Header().Get("Content-Type"), "audio/x-mpegurl") {
		t.Fatalf("m3u = %d %v", m3u.Code, m3u.Header())
	}
	txt := m3u.Body.String()
	lines := strings.Split(strings.TrimSpace(txt), "\n")
	if len(lines) != 3 || lines[0] != "#EXTM3U" || !strings.HasPrefix(lines[1], "#EXTINF:-1,") || strings.Contains(lines[1], "INJECT\n") {
		t.Fatalf("m3u lines = %q", lines)
	}
	if !strings.Contains(lines[2], "/radio/"+id+"/stream") || !strings.HasPrefix(lines[2], "http://") {
		t.Fatalf("m3u url line = %q", lines[2])
	}
	if strings.Contains(txt, "\nINJECT") {
		t.Fatalf("m3u header injection: %q", txt)
	}

	// 播放页：HTML 转义、audio src、CSP 头
	page := doReq(t, a, "GET", "/radio/"+id, "", "")
	if page.Code != 200 || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page = %d %v", page.Code, page.Header())
	}
	html := page.Body.String()
	if strings.Contains(html, "<script>alert(1)</script>") || strings.Contains(html, "<b>电台</b>") {
		t.Fatalf("page did not escape HTML: %s", html)
	}
	if !strings.Contains(html, "/radio/"+id+"/stream") || !strings.Contains(html, "<audio") {
		t.Fatalf("page missing audio stream entry")
	}
	if csp := page.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "media-src 'self'") {
		t.Fatalf("page CSP = %q", csp)
	}
	// 尾部斜杠也返回播放页
	page2 := doReq(t, a, "GET", "/radio/"+id+"/", "", "")
	if page2.Code != 200 || !strings.Contains(page2.Body.String(), "<audio") {
		t.Fatalf("page slash = %d", page2.Code)
	}

	// 更新：改为全部曲库 + 单曲循环，仍运行
	rec = doReq(t, a, "PUT", "/api/music/stations/"+id, tok,
		`{"name":"更新电台","description":"desc","source":"all","mode":"loop"}`)
	if rec.Code != 200 {
		t.Fatalf("update station %d: %s", rec.Code, rec.Body.String())
	}
	upd := jsonBody(t, rec)["station"].(map[string]any)
	if upd["name"] != "更新电台" || upd["mode"] != "loop" || upd["source"] != "all" || upd["running"] != true {
		t.Fatalf("updated = %v", upd)
	}
	// 停止
	rec = doReq(t, a, "POST", "/api/music/stations/"+id+"/stop", tok, "")
	if rec.Code != 200 || jsonBody(t, rec)["station"].(map[string]any)["running"] != false {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body.String())
	}
	// 停止后 HEAD 流返回 503 JSON
	headStop := doReq(t, a, "HEAD", "/radio/"+id+"/stream", "", "")
	if headStop.Code != http.StatusServiceUnavailable {
		t.Fatalf("stopped HEAD stream = %d", headStop.Code)
	}
	// 再次启动
	rec = doReq(t, a, "POST", "/api/music/stations/"+id+"/start", tok, "")
	if rec.Code != 200 || jsonBody(t, rec)["station"].(map[string]any)["running"] != true {
		t.Fatalf("restart = %d %s", rec.Code, rec.Body.String())
	}
	// 删除
	rec = doReq(t, a, "DELETE", "/api/music/stations/"+id, tok, "")
	if rec.Code != 200 {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if rec2 := doReq(t, a, "GET", "/api/music/stations/"+id+"/status", tok, ""); rec2.Code != http.StatusNotFound {
		t.Fatalf("status after delete = %d", rec2.Code)
	}
	if rec3 := doReq(t, a, "GET", "/radio/"+id, "", ""); rec3.Code != http.StatusNotFound {
		t.Fatalf("page after delete = %d", rec3.Code)
	}
}

func TestStationsLegacyRadiosUntouched(t *testing.T) {
	a := newTestApp(t)
	tok := login(t, a)
	// 旧公网电台 API 行为不变
	rec := doReq(t, a, "POST", "/api/music/radios", tok, `{"name":"Legacy","url":"https://example.com/live","description":"old"}`)
	if rec.Code != 200 {
		t.Fatalf("legacy radio create = %d: %s", rec.Code, rec.Body.String())
	}
	radioID := jsonBody(t, rec)["radio"].(map[string]any)["id"].(string)
	rec = doReq(t, a, "GET", "/api/music/radios", tok, "")
	if rec.Code != 200 || len(jsonBody(t, rec)["radios"].([]any)) != 1 {
		t.Fatalf("legacy radios = %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, a, "DELETE", "/api/music/radios/"+radioID, tok, "")
	if rec.Code != 200 {
		t.Fatalf("legacy radio delete = %d", rec.Code)
	}
}