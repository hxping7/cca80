package helper

import (
	"io"
	"os"
	"strings"
	"testing"
)

// TestSetupStatusDispatchAllowed 回归：setup-status 必须通过 Run() 外层白名单
// 进入 runLinux，不能返回 unknown_command（否则 /api/setup/status 永远 502）。
func TestSetupStatusDispatchAllowed(t *testing.T) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	code := Run([]string{"setup-status"})
	_ = w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	_ = r.Close()
	s := string(out)
	if strings.Contains(s, "unknown_command") || strings.Contains(s, "未知子命令") {
		t.Fatalf("setup-status rejected by dispatch: code=%d out=%s", code, s)
	}
	if !strings.Contains(s, `"ok":`) {
		t.Fatalf("setup-status produced no JSON result: code=%d out=%s", code, s)
	}
}