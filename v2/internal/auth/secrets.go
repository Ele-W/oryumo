// Package auth 集中实现凭据生成与摘要，禁止将原始会话或设备凭据持久化。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// Secret 返回含 256 位随机熵的不透明令牌；随机源失败时必须阻止操作。
func Secret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Digest 用于数据库索引与凭据比对，高熵令牌不需要使用密码哈希算法。
func Digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
