package helperclient

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMain 让测试二进制在子进程模式下充当 fake helper：
// 睡眠后写标记文件并输出 helper JSON，用于验证父 ctx 取消不会杀死子命令。
func TestMain(m *testing.M) {
	if os.Getenv("CCA80_FAKE_HELPER_CHILD") == "1" {
		time.Sleep(300 * time.Millisecond)
		if marker := os.Getenv("CCA80_FAKE_HELPER_MARKER"); marker != "" {
			_ = os.WriteFile(marker, []byte("done"), 0o644)
		}
		fmt.Println(`{"ok":true,"child":"completed"}`)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestCallSurvivesParentContextCancel(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "child-marker")
	t.Setenv("CCA80_FAKE_HELPER_CHILD", "1")
	t.Setenv("CCA80_FAKE_HELPER_MARKER", marker)

	// 模拟管理 IP 切换：请求 ctx 已被取消，helper 仍必须完整执行到写标记/返回结果。
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(Config{Prefix: os.Args[0], Timeout: 5 * time.Second})
	var out map[string]any
	start := time.Now()
	if err := c.Call(ctx, &out, "mgmt-set", "--cidr", "192.168.10.253/24"); err != nil {
		t.Fatalf("Call with canceled parent ctx failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("child returned too fast (%v), likely not executed", elapsed)
	}
	if out["child"] != "completed" {
		t.Fatalf("unexpected helper output: %+v", out)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "done" {
		t.Fatalf("child marker missing or wrong: %q err=%v", string(b), err)
	}
}

func TestCallWithTimeoutOverridesDefault(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "slow-child-marker")
	t.Setenv("CCA80_FAKE_HELPER_CHILD", "1")
	t.Setenv("CCA80_FAKE_HELPER_MARKER", marker)

	// 通用超时很短，普通 Call 超时失败；ota-arm 这类耗时命令用独立长超时完整执行。
	c := New(Config{Prefix: os.Args[0], Timeout: 50 * time.Millisecond})
	var out map[string]any
	if err := c.Call(context.Background(), &out, "ota-status"); err == nil {
		t.Fatal("expected default timeout to abort slow helper")
	}
	_ = os.Remove(marker)

	start := time.Now()
	if err := c.CallWithTimeout(context.Background(), 5*time.Second, &out, "ota-arm"); err != nil {
		t.Fatalf("CallWithTimeout failed: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 250*time.Millisecond {
		t.Fatalf("child returned too fast (%v), likely not executed", elapsed)
	}
	if out["child"] != "completed" {
		t.Fatalf("unexpected helper output: %+v", out)
	}
	if b, err := os.ReadFile(marker); err != nil || string(b) != "done" {
		t.Fatalf("child marker missing or wrong: %q err=%v", string(b), err)
	}
}

func TestAvailable(t *testing.T) {
	c := Config{Prefix: "node fake-helper.cjs"}
	if !c.Available() {
		t.Fatal("prefix configured should be available")
	}
}

func TestBuildCommandPrefix(t *testing.T) {
	c := New(Config{Prefix: "node E:/fake.cjs", Bin: "/usr/bin/helper"})
	name, args := c.buildCommand("wifi-scan", []string{"--seconds", "8"})
	if name != "node" {
		t.Fatalf("name = %s", name)
	}
	want := []string{"E:/fake.cjs", "wifi-scan", "--seconds", "8"}
	if join(args) != join(want) {
		t.Fatalf("args = %v", args)
	}
}

func TestParseBody(t *testing.T) {
	r := parseBody(`{"ok":false,"error":{"code":"bluetooth_unavailable","message":"no controller"}}`)
	if r.OK || r.Error == nil || r.Error.Code != "bluetooth_unavailable" {
		t.Fatalf("result = %+v", r)
	}
	r2 := parseBody(`{"ok":true,"status":{"running":true}}`)
	if !r2.OK || r2.Raw["status"] == nil {
		t.Fatalf("result = %+v", r2)
	}
}

func join(s []string) string {
	out := ""
	for _, x := range s {
		out += x + ","
	}
	return out
}
