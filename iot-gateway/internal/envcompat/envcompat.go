// Package envcompat 读取平台环境变量，并兼容旧 CCA80_* 名称。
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
