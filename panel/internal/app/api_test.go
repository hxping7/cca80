package app

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"firerouter-panel/internal/auth"
	"firerouter-panel/internal/helperclient"
	"firerouter-panel/internal/store"
)

func newTestApp(t *testing.T) *App {
	st, err := store.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	salt := store.NewSalt()
	_ = st.Update(func(d *store.Data) {
		d.AdminSalt = salt
		d.AdminPasswordHash = store.HashPassword("admin123", salt)
	})
	hc := helperclient.New(helperclient.Config{})
	return New(Config{Store: st, Helper: hc, Version: "test"})
}

func doReq(t *testing.T, a *App, method, path, token, body string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

type uploadPart struct {
	field, filename string
	data            []byte
}

func multipartReq(t *testing.T, a *App, path, token string, parts []uploadPart, extraFields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		_ = mw.WriteField(k, v)
	}
	for _, p := range parts {
		fw, err := mw.CreateFormFile(p.field, p.filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(p.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if token != "" {
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
	}
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	return rec
}

func login(t *testing.T, a *App) string {
	rec := doReq(t, a, "POST", "/api/auth/login", "", `{"username":"admin","password":"admin123"}`)
	if rec.Code != 200 {
		t.Fatalf("login %d: %s", rec.Code, rec.Body.String())
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return m["token"].(string)
}

func TestHealthz(t *testing.T) {
	a := newTestApp(t)
	rec := doReq(t, a, "GET", "/healthz", "", "")
	if rec.Code != 200 {
		t.Fatalf("code %d", rec.Code)
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m["ok"] != true {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestAPINotFound(t *testing.T) {
	a := newTestApp(t)
	tok := login(t, a)
	rec := doReq(t, a, "GET", "/api/proxy/nope", tok, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	errObj := m["error"].(map[string]any)
	if errObj["code"] != "not_found" {
		t.Errorf("error code = %v", errObj["code"])
	}
}

func TestMissingAssetNotFound(t *testing.T) {
	a := newTestApp(t)
	rec := doReq(t, a, "GET", "/assets/does-not-exist.js", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
}

func TestUnauthorized(t *testing.T) {
	a := newTestApp(t)
	rec := doReq(t, a, "GET", "/api/system/status", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("code %d, want 401", rec.Code)
	}
}

func TestLoginWrong(t *testing.T) {
	a := newTestApp(t)
	rec := doReq(t, a, "POST", "/api/auth/login", "", `{"username":"admin","password":"wrong"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("code %d", rec.Code)
	}
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	if m["error"].(map[string]any)["code"] != "invalid_credentials" {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestLoginMe(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)
	rec := doReq(t, a, "GET", "/api/auth/me", token, "")
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
}

func TestSitePagesCRUD(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)

	rec := doReq(t, a, "GET", "/api/site/pages", token, "")
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}

	rec = doReq(t, a, "POST", "/api/site/pages", token,
		`{"slug":"my-page","title":"我的页面","content_html":"<h1>hi</h1>","published":true}`)
	if rec.Code != 200 {
		t.Fatalf("create %d: %s", rec.Code, rec.Body.String())
	}

	// 公开访问
	pub := httptest.NewRequest("GET", "/site/my-page", nil)
	pubRec := httptest.NewRecorder()
	a.Handler().ServeHTTP(pubRec, pub)
	if pubRec.Code != 200 || !strings.Contains(pubRec.Body.String(), "hi") {
		t.Fatalf("public page %d: %s", pubRec.Code, pubRec.Body.String())
	}

	// slug 冲突
	rec = doReq(t, a, "POST", "/api/site/pages", token,
		`{"slug":"my-page","title":"x","content_html":"y"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dup slug code %d: %s", rec.Code, rec.Body.String())
	}

	// 公开 404
	miss := httptest.NewRequest("GET", "/site/nope", nil)
	missRec := httptest.NewRecorder()
	a.Handler().ServeHTTP(missRec, miss)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("code %d", missRec.Code)
	}
}

func TestSiteFileUpload(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)
	b64 := base64.StdEncoding.EncodeToString([]byte("hello"))
	rec := doReq(t, a, "POST", "/api/site/files", token,
		`{"name":"note.txt","content_base64":"`+b64+`"}`)
	if rec.Code != 200 {
		t.Fatalf("upload %d: %s", rec.Code, rec.Body.String())
	}
	// 非法文件名
	rec = doReq(t, a, "POST", "/api/site/files", token,
		`{"name":"../evil.exe","content_base64":"`+b64+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad name code %d", rec.Code)
	}
}

func TestProxyRulesValidation(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)
	rec := doReq(t, a, "POST", "/api/proxy/rules", token,
		`{"type":"ip_cidr","value":"999.1.1.1/8","action":"direct"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, a, "POST", "/api/proxy/rules", token,
		`{"type":"domain_suffix","value":"cn","action":"direct"}`)
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
}

func TestNathubValidation(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)
	rec := doReq(t, a, "PUT", "/api/nathub", token, `{"web_url":"ftp://x","api_url":""}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code %d", rec.Code)
	}
	rec = doReq(t, a, "PUT", "/api/nathub", token, `{"web_url":"https://example.com","api_url":""}`)
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGracefulDegrade(t *testing.T) {
	a := newTestApp(t)
	token := login(t, a)
	for _, p := range []string{"/api/system/status", "/api/network/overview", "/api/bluetooth/status",
		"/api/music/outputs", "/api/proxy/overview"} {
		rec := doReq(t, a, "GET", p, token, "")
		if rec.Code != 200 {
			t.Fatalf("%s code %d: %s", p, rec.Code, rec.Body.String())
		}
	}
}

func TestRadioStreamProxy(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("STREAMDATA"))
	}))
	defer up.Close()

	a := newTestApp(t)
	token := login(t, a)
	radio, err := a.music.CreateRadio("up", up.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(t, a, "GET", "/api/music/radios/"+radio.ID+"/stream", token, "")
	if rec.Code != 200 {
		t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "STREAMDATA") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestMusicUploadAPI(t *testing.T) {
	a := newTestApp(t)
	musicDir := filepath.Join(a.store.Dir(), "music")

	// 未登录必须 401。
	unauth := multipartReq(t, a, "/api/music/upload", "", []uploadPart{{"files", "a.mp3", []byte("x")}}, nil)
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauth code = %d", unauth.Code)
	}

	tok := login(t, a)

	// 非 multipart 请求 -> 400。
	badCT := doReq(t, a, "POST", "/api/music/upload", tok, `{}`)
	if badCT.Code != http.StatusBadRequest {
		t.Fatalf("bad content-type code = %d: %s", badCT.Code, badCT.Body.String())
	}
	// 没有文件字段 -> 400。
	noFile := multipartReq(t, a, "/api/music/upload", tok, nil, map[string]string{"foo": "bar"})
	if noFile.Code != http.StatusBadRequest {
		t.Fatalf("no files code = %d: %s", noFile.Code, noFile.Body.String())
	}
	// 仅非法扩展名 -> 400。
	onlyBad := multipartReq(t, a, "/api/music/upload", tok, []uploadPart{{"files", "notes.txt", []byte("nope")}}, nil)
	if onlyBad.Code != http.StatusBadRequest || !strings.Contains(onlyBad.Body.String(), "invalid_file") {
		t.Fatalf("bad ext code = %d: %s", onlyBad.Code, onlyBad.Body.String())
	}
	// 空文件 -> 400。
	empty := multipartReq(t, a, "/api/music/upload", tok, []uploadPart{{"files", "empty.mp3", nil}}, nil)
	if empty.Code != http.StatusBadRequest {
		t.Fatalf("empty file code = %d: %s", empty.Code, empty.Body.String())
	}

	// 多文件混合：2 个合法（其中一个含路径穿越）+ 1 个非法扩展名。
	rec := multipartReq(t, a, "/api/music/upload", tok, []uploadPart{
		{"files", "hello.mp3", []byte("mp3-bytes")},
		{"files", "../../evil.wav", []byte("wav-bytes")},
		{"files", "notes.txt", []byte("nope")},
	}, nil)
	if rec.Code != 200 {
		t.Fatalf("upload code = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK       bool `json:"ok"`
		Uploaded []struct {
			Name  string `json:"name"`
			Size  int64  `json:"size"`
			Track struct {
				ID, Title, Ext, Rel, URL, Source string
			} `json:"track"`
		} `json:"uploaded"`
		Errors []struct {
			Filename, Code, Message string
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || len(resp.Uploaded) != 2 || len(resp.Errors) != 1 || resp.Errors[0].Code != "unsupported_type" {
		t.Fatalf("upload response = %s", rec.Body.String())
	}
	byName := map[string]int{}
	for i, u := range resp.Uploaded {
		byName[u.Name] = i
		if u.Track.ID == "" || u.Track.Source != "local" || u.Track.URL == "" {
			t.Errorf("uploaded track invalid: %+v", u)
		}
	}
	if _, ok := byName["hello.mp3"]; !ok {
		t.Fatalf("hello.mp3 missing: %v", byName)
	}
	if _, ok := byName["evil.wav"]; !ok {
		t.Fatalf("evil.wav missing: %v", byName)
	}
	// 文件必须落在 music 目录，且未被穿越写出去。
	for _, name := range []string{"hello.mp3", "evil.wav"} {
		if _, err := os.Stat(filepath.Join(musicDir, name)); err != nil {
			t.Errorf("saved file %s missing: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(a.store.Dir(), "evil.wav")); !os.IsNotExist(err) {
		t.Fatalf("traversal file escaped music dir: %v", err)
	}

	// 上传后曲库自动包含新曲目（不需要 refresh=1）。
	libRec := doReq(t, a, "GET", "/api/music/library", tok, "")
	var lib struct {
		Tracks []struct {
			ID, Title, Rel, Source, Ext string
		} `json:"tracks"`
		Counts struct {
			Local, Total int
		} `json:"counts"`
	}
	_ = json.Unmarshal(libRec.Body.Bytes(), &lib)
	if lib.Counts.Local != 2 || lib.Counts.Total != 2 {
		t.Fatalf("library counts = %+v body=%s", lib.Counts, libRec.Body.String())
	}
	helloID := resp.Uploaded[byName["hello.mp3"]].Track.ID
	found := false
	for _, tr := range lib.Tracks {
		if tr.ID == helloID && tr.Title == "hello" && tr.Rel == "hello.mp3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("uploaded track not in library: %s", libRec.Body.String())
	}

	// 流播放可访问（Range 206）。
	streamReq := httptest.NewRequest("GET", "/api/music/tracks/"+helloID+"/stream", nil)
	streamReq.AddCookie(&http.Cookie{Name: auth.CookieName, Value: tok})
	streamReq.Header.Set("Range", "bytes=0-2")
	streamRec := httptest.NewRecorder()
	a.Handler().ServeHTTP(streamRec, streamReq)
	if streamRec.Code != http.StatusPartialContent || streamRec.Body.String() != "mp3" {
		t.Fatalf("stream code=%d body=%q", streamRec.Code, streamRec.Body.String())
	}

	// 解析失败的临时文件不得残留。
	if entries, _ := os.ReadDir(musicDir); len(entries) != 2 {
		t.Fatalf("unexpected files in music dir: %v", entries)
	}
}

func TestMusicUploadTooMany(t *testing.T) {
	a := newTestApp(t)
	tok := login(t, a)
	parts := make([]uploadPart, 0, 21)
	for i := 0; i < 21; i++ {
		parts = append(parts, uploadPart{"files", "f.mp3", []byte("x")})
	}
	rec := multipartReq(t, a, "/api/music/upload", tok, parts, nil)
	if rec.Code != 200 {
		t.Fatalf("code=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Uploaded []any `json:"uploaded"`
		Errors   []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Uploaded) != 20 || len(resp.Errors) != 1 || resp.Errors[0].Code != "too_many_files" {
		t.Fatalf("uploaded=%d errors=%+v", len(resp.Uploaded), resp.Errors)
	}
}
