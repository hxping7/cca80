// Package envcompat 读取平台环境变量，并兼容旧 CCA80_* 名称。
//
// 新的平台命名空间是 FIREROUTER_*；对仍保留在板端旧配置里的 CCA80_*，
// 当新变量未设置时回退读取旧变量，便于旧镜像配置平滑迁移。
package envcompat

import (
	"os"
	"strings"
)

// Get 返回 key 的值；若 key 未设置且形如 FIREROUTER_*，回退读取 CCA80_* 同名后缀。
func Get(key string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	if strings.HasPrefix(key, "FIREROUTER_") {
		if v, ok := os.LookupEnv("CCA80_" + strings.TrimPrefix(key, "FIREROUTER_")); ok {
			return v
		}
	}
	return ""
}
