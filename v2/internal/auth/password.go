package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
)

// 新密码使用带独立随机盐的 Argon2id。格式包含全部参数，方便以后区分版本。
const passwordPrefix = "$argon2id$v=19$m=19456,t=2,p=1$"

// passwordKey 对完整 UTF-8 密码派生校验值，包括第 72 字节之后的内容。
func passwordKey(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 2, 19*1024, 1, 32)
}

// HashPassword 生成可直接存入现有密码字段的带盐摘要。
func HashPassword(password string) ([]byte, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	enc := base64.RawStdEncoding
	return []byte(passwordPrefix + enc.EncodeToString(salt) + "$" + enc.EncodeToString(passwordKey(password, salt))), nil
}

// PasswordMatches 按数据库摘要格式验证，旧账户继续使用原密码，超长输入不能借旧格式被截断。
func PasswordMatches(stored []byte, password string) bool {
	encoded, modern := strings.CutPrefix(string(stored), passwordPrefix)
	if !modern {
		return len(password) <= 72 && bcrypt.CompareHashAndPassword(stored, []byte(password)) == nil
	}
	saltText, keyText, ok := strings.Cut(encoded, "$")
	enc := base64.RawStdEncoding
	salt, saltErr := enc.DecodeString(saltText)
	key, keyErr := enc.DecodeString(keyText)
	if !ok || saltErr != nil || keyErr != nil || len(salt) != 16 || len(key) != 32 {
		return false
	}
	return subtle.ConstantTimeCompare(key, passwordKey(password, salt)) == 1
}
