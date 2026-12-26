package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

const passwordIterations = 100000

// NewSalt 生成随机盐（hex）。
func NewSalt() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
	}
	return hex.EncodeToString(b)
}

// HashPassword 随机盐 + 迭代 SHA-256（≥100000 次）输出 hex。
func HashPassword(password, salt string) string {
	h := sha256.Sum256([]byte(salt + ":" + password))
	for i := 0; i < passwordIterations; i++ {
		h = sha256.Sum256(h[:])
	}
	return hex.EncodeToString(h[:])
}

// VerifyPassword 恒定时间比较密码哈希。
func VerifyPassword(password, salt, want string) bool {
	got := HashPassword(password, salt)
	if len(got) != len(want) {
		return false
	}
	out := 0
	for i := range got {
		out |= int(got[i] ^ want[i])
	}
	return out == 0
}

func nowUTC() time.Time { return time.Now().UTC() }
