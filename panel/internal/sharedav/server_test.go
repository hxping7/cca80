package sharedav

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"firerouter-panel/internal/sharecfg"
)

type testEnv struct {
	server   *Server
	ts       *httptest.Server
	cfgPath  string
	mediaDir string
	docsDir  string
}

func writeTestConfig(t *testing.T, cfgPath string, cfg sharecfg.Config) {
	t.Helper()
	sharecfg.NormalizeConfig(&cfg)
	data, err := sharecfg.MarshalConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	base := t.TempDir()
	mediaDir := filepath.Join(base, "media")
	docsDir := filepath.Join(base, "docs")
	if err := os.MkdirAll(filepath.Join(mediaDir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(docsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mediaDir, "readme.txt"), []byte("hello media"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(docsDir, "secret.txt"), []byte("docs secret"), 0644); err != nil {
		t.Fatal(err)
	}
	// 共享根目录外的文件 + 指向它的符号链接：必须无法通过 WebDAV 读取。
	outside := filepath.Join(base, "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("outside secret"), 0644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outside, filepath.Join(mediaDir, "escape-link.txt"))

	cfgPath := filepath.Join(base, "config.json")
	aliceSalt, bobSalt := sharecfg.NewSalt(), sharecfg.NewSalt()
	cfg := sharecfg.Config{
		Version:  1,
		Settings: sharecfg.Settings{SambaEnabled: true, WebDAVEnabled: true, WebDAVPort: 8081},
		Users: []sharecfg.User{
			{Username: "alice", Salt: aliceSalt, PasswordHash: sharecfg.HashPassword("alice-pass-123", aliceSalt)},
			{Username: "bob", Salt: bobSalt, PasswordHash: sharecfg.HashPassword("bob-pass-1234", bobSalt)},
		},
		Shares: []sharecfg.Share{
			{ID: "id-media", Name: "media", Path: mediaDir, Comment: "影音库", ACL: map[string]string{"alice": "rw", "bob": "ro"}},
			{ID: "id-docs", Name: "docs", Path: docsDir, Comment: "文档", ACL: map[string]string{"alice": "ro"}},
			{ID: "id-hidden", Name: "hidden", Path: docsDir, ACL: map[string]string{}},
		},
	}
	writeTestConfig(t, cfgPath, cfg)
	srv := New(cfgPath)
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return &testEnv{server: srv, ts: ts, cfgPath: cfgPath, mediaDir: mediaDir, docsDir: docsDir}
}

func doReq(t *testing.T, ts *httptest.Server, method, path string, user, pass string, body string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, ts.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func TestWebDAVAuth(t *testing.T) {
	env := newTestEnv(t)
	resp, _ := doReq(t, env.ts, "GET", "/", "", "", "", nil)
	if resp.StatusCode != 401 {
		t.Fatalf("unauth GET / = %d, want 401", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("WWW-Authenticate"), "Basic") {
		t.Fatalf("missing Basic challenge: %q", resp.Header.Get("WWW-Authenticate"))
	}
	resp, _ = doReq(t, env.ts, "GET", "/", "alice", "wrong-pass", "", nil)
	if resp.StatusCode != 401 {
		t.Fatalf("wrong password = %d, want 401", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "GET", "/", "ghost", "whatever", "", nil)
	if resp.StatusCode != 401 {
		t.Fatalf("unknown user = %d, want 401", resp.StatusCode)
	}
	resp, body := doReq(t, env.ts, "GET", "/", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "/media/") || !strings.Contains(body, "/docs/") {
		t.Fatalf("root listing failed: %d %s", resp.StatusCode, body)
	}
	if strings.Contains(body, "hidden") {
		t.Fatalf("root listing leaked hidden share: %s", body)
	}
}

func TestWebDAVReadOnlyAndReadWrite(t *testing.T) {
	env := newTestEnv(t)
	// bob 对 media 只读：GET 允许，PUT/MKCOL/DELETE 拒绝。
	resp, body := doReq(t, env.ts, "GET", "/media/readme.txt", "bob", "bob-pass-1234", "", nil)
	if resp.StatusCode != 200 || body != "hello media" {
		t.Fatalf("bob read media = %d %q", resp.StatusCode, body)
	}
	for _, tc := range []struct{ method, path, body string }{
		{"PUT", "/media/new.txt", "x"},
		{"DELETE", "/media/readme.txt", ""},
		{"MKCOL", "/media/newdir", ""},
		{"MOVE", "/media/readme.txt", ""},
	} {
		hdr := map[string]string{}
		if tc.method == "MOVE" {
			hdr["Destination"] = env.ts.URL + "/media/moved.txt"
		}
		resp, _ := doReq(t, env.ts, tc.method, tc.path, "bob", "bob-pass-1234", tc.body, hdr)
		if resp.StatusCode != 403 {
			t.Fatalf("bob ro %s %s = %d, want 403", tc.method, tc.path, resp.StatusCode)
		}
		if tc.method != "PUT" || true {
			if _, err := os.Stat(filepath.Join(env.mediaDir, "new.txt")); err == nil {
				t.Fatalf("bob ro request modified media/new.txt")
			}
		}
	}
	// alice 对 media 读写：PUT / GET / MKCOL / COPY / MOVE / DELETE。
	resp, body = doReq(t, env.ts, "PUT", "/media/new.txt", "alice", "alice-pass-123", "new content", nil)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("alice PUT = %d %s", resp.StatusCode, body)
	}
	resp, body = doReq(t, env.ts, "GET", "/media/new.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 200 || body != "new content" {
		t.Fatalf("alice GET new = %d %q", resp.StatusCode, body)
	}
	resp, _ = doReq(t, env.ts, "MKCOL", "/media/newdir", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("alice MKCOL = %d, want 201", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "COPY", "/media/new.txt", "alice", "alice-pass-123", "", map[string]string{"Destination": env.ts.URL + "/media/copied.txt"})
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("alice COPY = %d", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "MOVE", "/media/copied.txt", "alice", "alice-pass-123", "", map[string]string{"Destination": env.ts.URL + "/media/moved.txt"})
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		t.Fatalf("alice MOVE = %d", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "DELETE", "/media/moved.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("alice DELETE = %d, want 204", resp.StatusCode)
	}
	// alice 对 docs 只读：PUT 拒绝。
	resp, _ = doReq(t, env.ts, "PUT", "/docs/x.txt", "alice", "alice-pass-123", "x", nil)
	if resp.StatusCode != 403 {
		t.Fatalf("alice PUT ro docs = %d, want 403", resp.StatusCode)
	}
	// 未授权用户看不到 hidden / docs。
	resp, _ = doReq(t, env.ts, "GET", "/hidden/secret.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("alice hidden = %d, want 404", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "GET", "/docs/secret.txt", "bob", "bob-pass-1234", "", nil)
	if resp.StatusCode != 404 {
		t.Fatalf("bob docs = %d, want 404", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "GET", "/docs/secret.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("alice read docs = %d, want 200", resp.StatusCode)
	}
}

func TestWebDAVPropfindOptionsAndEscape(t *testing.T) {
	env := newTestEnv(t)
	resp, body := doReq(t, env.ts, "PROPFIND", "/media/", "alice", "alice-pass-123", "", map[string]string{"Depth": "1"})
	if resp.StatusCode != 207 {
		t.Fatalf("PROPFIND share = %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(body, "readme.txt") {
		t.Fatalf("PROPFIND missing readme.txt: %s", body)
	}
	resp, _ = doReq(t, env.ts, "OPTIONS", "/media/", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("OPTIONS share = %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Allow"), "PROPFIND") && !strings.Contains(resp.Header.Get("DAV"), "1") {
		t.Fatalf("OPTIONS missing DAV/Allow headers: %v", resp.Header)
	}
	resp, body = doReq(t, env.ts, "PROPFIND", "/", "alice", "alice-pass-123", "", map[string]string{"Depth": "1"})
	if resp.StatusCode != 207 || !strings.Contains(body, "/media/") || !strings.Contains(body, "/docs/") {
		t.Fatalf("PROPFIND root = %d %s", resp.StatusCode, body)
	}
	resp, body = doReq(t, env.ts, "GET", "/media", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(body, "readme.txt") {
		t.Fatalf("GET /media (followed redirect) = %d, body=%s", resp.StatusCode, body)
	}
	// 路径穿越：.. 必须在共享根内清理，不能读出 docs/secret.txt；符号链接不能逃逸根目录。
	resp, body = doReq(t, env.ts, "GET", "/media/%2e%2e/docs/secret.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode == 200 && strings.Contains(body, "docs secret") {
		t.Fatalf("path traversal leaked docs secret: %d %q", resp.StatusCode, body)
	}
	resp, body = doReq(t, env.ts, "GET", "/media/escape-link.txt", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode == 200 && strings.Contains(body, "outside secret") {
		t.Fatalf("symlink escaped share root: %d %q", resp.StatusCode, body)
	}
	// 根目录不支持写方法。
	resp, _ = doReq(t, env.ts, "PUT", "/", "alice", "alice-pass-123", "x", nil)
	if resp.StatusCode != 405 {
		t.Fatalf("PUT / = %d, want 405", resp.StatusCode)
	}
}

func TestWebDAVConfigChangesAndDisabled(t *testing.T) {
	env := newTestEnv(t)
	// 修正配置后无需重启：读请求即时生效。
	cfg, _, err := sharecfg.LoadConfigFile(env.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Settings.WebDAVEnabled = false
	writeTestConfig(t, env.cfgPath, cfg)
	resp, _ := doReq(t, env.ts, "GET", "/", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 503 {
		t.Fatalf("disabled WebDAV = %d, want 503", resp.StatusCode)
	}
	cfg.Settings.WebDAVEnabled = true
	// 修改 alice 密码：旧密码立即失效，新密码可用。
	newSalt := sharecfg.NewSalt()
	for i := range cfg.Users {
		if cfg.Users[i].Username == "alice" {
			cfg.Users[i].Salt = newSalt
			cfg.Users[i].PasswordHash = sharecfg.HashPassword("alice-new-pass", newSalt)
		}
	}
	writeTestConfig(t, env.cfgPath, cfg)
	resp, _ = doReq(t, env.ts, "GET", "/", "alice", "alice-pass-123", "", nil)
	if resp.StatusCode != 401 {
		t.Fatalf("old password after change = %d, want 401", resp.StatusCode)
	}
	resp, _ = doReq(t, env.ts, "GET", "/", "alice", "alice-new-pass", "", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("new password after change = %d, want 200", resp.StatusCode)
	}
	// 配置文件损坏 -> 503；缺失 -> 503。
	if err := os.WriteFile(env.cfgPath, []byte("{broken"), 0600); err != nil {
		t.Fatal(err)
	}
	resp, _ = doReq(t, env.ts, "GET", "/", "alice", "alice-new-pass", "", nil)
	if resp.StatusCode != 503 {
		t.Fatalf("corrupt config = %d, want 503", resp.StatusCode)
	}
	if err := os.Remove(env.cfgPath); err != nil {
		t.Fatal(err)
	}
	resp, _ = doReq(t, env.ts, "GET", "/", "alice", "alice-new-pass", "", nil)
	if resp.StatusCode != 503 {
		t.Fatalf("missing config = %d, want 503", resp.StatusCode)
	}
}

func TestRootFSBlocksEscape(t *testing.T) {
	base := t.TempDir()
	share := filepath.Join(base, "share")
	if err := os.MkdirAll(share, 0755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(share, "inside.txt"), []byte("inside"), 0644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(share)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fs := &rootFS{root: root}
	ctx := context.Background()
	f, err := fs.OpenFile(ctx, "/inside.txt", os.O_RDONLY, 0)
	if err != nil {
		t.Fatalf("open inside: %v", err)
	}
	b, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(b, []byte("inside")) {
		t.Fatalf("unexpected inside content %q", b)
	}
	// 符号链接逃逸在支持符号链接的平台必须被拒绝。
	if err := os.Symlink(outside, filepath.Join(share, "link.txt")); err == nil {
		if f, err := fs.OpenFile(ctx, "/link.txt", os.O_RDONLY, 0); err == nil {
			got, _ := io.ReadAll(f)
			f.Close()
			if strings.Contains(string(got), "outside") {
				t.Fatalf("symlink escaped root: %q", got)
			}
		}
	}
	// 根目录不能被删除/重命名。
	if err := fs.RemoveAll(ctx, "/"); err == nil {
		t.Fatal("RemoveAll root allowed")
	}
	if err := fs.Rename(ctx, "/", "/x"); err == nil {
		t.Fatal("Rename root allowed")
	}
}

func TestXMLHelpers(t *testing.T) {
	if !strings.Contains(rootPropfindXML([]sharecfg.Share{{Name: "media", Comment: "a&b"}}), "/media/") {
		t.Fatal("propfind xml missing href")
	}
	page := rootPage([]sharecfg.Share{{Name: "media", Comment: "<x>"}}, "alice")
	if !strings.Contains(page, "/media/") || strings.Contains(page, "<x>") {
		t.Fatalf("root page escaping broken: %s", page)
	}
	_ = time.Now
}
