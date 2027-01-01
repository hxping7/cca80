// Package helperclient 是面板侧对受限 root helper 的调用客户端。
package helperclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// ErrUnavailable 当前环境没有可用 helper（Windows/本地未配置前缀等）。
var ErrUnavailable = errors.New("helper unavailable")

// HelperError 表示 helper 返回的协议错误。
type HelperError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *HelperError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Result helper 通用返回体。
type Result struct {
	OK    bool           `json:"ok"`
	Error *HelperError   `json:"error"`
	Raw   map[string]any `json:"-"`
}

// Config helper 调用配置。
type Config struct {
	Bin     string
	Prefix  string
	DataDir string
	Timeout time.Duration
	lookup  func(string) (string, error)
}

// FromEnv 从环境变量读取配置。
func FromEnv() Config {
	bin := os.Getenv("CCA80_HELPER_BIN")
	if bin == "" {
		bin = "/usr/local/libexec/cca80-panel-helper"
	}
	dataDir := os.Getenv("CCA80_DATA_DIR")
	if dataDir == "" {
		dataDir = "/var/lib/cca80-panel"
	}
	return Config{
		Bin:     bin,
		Prefix:  os.Getenv("CCA80_HELPER_PREFIX"),
		DataDir: dataDir,
		Timeout: 45 * time.Second,
		lookup:  exec.LookPath,
	}
}

// Available 当前环境是否可能调用 helper。
// 配置了 Prefix（如 fake-helper 脚本/解释器）则始终可用；
// Linux 下未配置前缀时通过 sudo -n 或直接执行；其余平台不可用。
func (c Config) Available() bool {
	if strings.TrimSpace(c.Prefix) != "" {
		return true
	}
	return runtime.GOOS == "linux"
}

// Client helper 客户端。
type Client struct {
	cfg Config
}

// New 构造客户端。
func New(cfg Config) *Client {
	if cfg.Timeout == 0 {
		cfg.Timeout = 45 * time.Second
	}
	if cfg.lookup == nil {
		cfg.lookup = exec.LookPath
	}
	return &Client{cfg: cfg}
}

// Available 透传配置可用性。
func (c *Client) Available() bool { return c.cfg.Available() }

// call 执行 helper 子命令并解析通用返回体。
func (c *Client) call(ctx context.Context, subcmd string, args ...string) (*Result, error) {
	return c.callTimeout(ctx, c.cfg.Timeout, subcmd, args...)
}

// callTimeout 与 call 相同，但允许为耗时子命令（如 ota-arm 重新校验大包）指定独立超时。
func (c *Client) callTimeout(ctx context.Context, timeout time.Duration, subcmd string, args ...string) (*Result, error) {
	if !c.cfg.Available() {
		return nil, ErrUnavailable
	}
	if timeout <= 0 {
		timeout = c.cfg.Timeout
	}
	name, callArgs := c.buildCommand(subcmd, args)
	if _, err := c.cfg.lookup(name); err != nil {
		// 前缀形式下 lookup 失败同样视为不可用
		return nil, fmt.Errorf("%w: %s", ErrUnavailable, name)
	}
	// helper 调用必须对 HTTP 请求取消免疫：管理 IP 切换等操作会主动断开当前连接，
	// 若沿用请求 ctx，exec.CommandContext 会在客户端断开时杀掉 helper，导致配置半应用或未写 pending。
	// 保留请求 ctx 的 value，但去掉取消/截止时间，并统一使用 helper 自身的总超时。
	base := context.WithoutCancel(ctx)
	runCtx, cancel := context.WithTimeout(base, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, name, callArgs...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		res := parseBody(stdout.String())
		if res != nil && res.Error != nil {
			return res, res.Error
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%w: %s", ErrUnavailable, name)
		}
		return res, fmt.Errorf("helper %s exited: %w: %s", subcmd, err, strings.TrimSpace(stderr.String()))
	}
	return parseBody(stdout.String()), nil
}

// buildCommand 按契约 3 节语义拼装命令：
// Prefix 按空白分割为前缀（如 `node E:/path/fake-helper.cjs`），后接子命令与参数；
// 未设置时 Linux 下 euid!=0 用 `sudo -n <bin>`，root 直接执行。
func (c *Client) buildCommand(subcmd string, args []string) (string, []string) {
	if p := strings.TrimSpace(c.cfg.Prefix); p != "" {
		toks := strings.Fields(p)
		name := toks[0]
		rest := append(append([]string{}, toks[1:]...), subcmd)
		rest = append(rest, args...)
		return name, rest
	}
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		return "sudo", append([]string{"-n", c.cfg.Bin, subcmd}, args...)
	}
	return c.cfg.Bin, append([]string{subcmd}, args...)
}

func parseBody(body string) *Result {
	body = strings.TrimSpace(body)
	if body == "" {
		return &Result{OK: false}
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		return &Result{OK: false, Raw: map[string]any{"raw": body}}
	}
	res := &Result{Raw: raw}
	if ok, _ := raw["ok"].(bool); ok {
		res.OK = true
	}
	if e, ok := raw["error"].(map[string]any); ok {
		res.Error = &HelperError{}
		if code, _ := e["code"].(string); code != "" {
			res.Error.Code = code
		}
		if msg, _ := e["message"].(string); msg != "" {
			res.Error.Message = msg
		}
	}
	return res
}

// Call 执行子命令并把结果 JSON 反序列化到 out（可为 nil）。
func (c *Client) Call(ctx context.Context, out any, subcmd string, args ...string) error {
	return c.callDecode(ctx, c.cfg.Timeout, out, subcmd, args...)
}

// CallWithTimeout 与 Call 相同，但为本次耗时命令指定独立超时（如 ota-arm 校验整盘大包需数分钟）。
func (c *Client) CallWithTimeout(ctx context.Context, timeout time.Duration, out any, subcmd string, args ...string) error {
	return c.callDecode(ctx, timeout, out, subcmd, args...)
}

func (c *Client) callDecode(ctx context.Context, timeout time.Duration, out any, subcmd string, args ...string) error {
	res, err := c.callTimeout(ctx, timeout, subcmd, args...)
	if err != nil {
		return err
	}
	if res.Error != nil {
		return res.Error
	}
	if out != nil && res.Raw != nil {
		rawJSON, _ := json.Marshal(res.Raw)
		if err := json.Unmarshal(rawJSON, out); err != nil {
			return fmt.Errorf("decode helper result: %w", err)
		}
	}
	return nil
}
