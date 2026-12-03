// Package clientconfig 定义服务端与桌面客户端共用的一次性接入文件格式。
package clientconfig

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// MaxSize 限制导入文件和随附证书大小，保证其可通过有界桌面管道传递。
const MaxSize = 64 << 10

// Config 只携带一次性登记码与公开连接参数，不包含账户密码或长期设备令牌。
// 版本字段用于拒绝不兼容文件；证书内容直接嵌入，避免依赖服务端本地路径。
type Config struct {
	Format         string             `json:"format"`
	Version        int                `json:"version"`
	Name           string             `json:"name"`
	Profile        desktopnet.Profile `json:"profile"`
	EnrollmentCode string             `json:"enrollment_code"`
	ExpiresAt      int64              `json:"expires_at"`
}

// New 使用现有登记码生成可下载配置，不额外签发凭据或延长登记码有效期。
func New(profile desktopnet.Profile, code string) Config {
	name := profile.Server
	if utf8.RuneCountInString(name) > 80 {
		name = "Oryumo 服务器"
	}
	return Config{Format: "oryumo-client-config", Version: 1, Name: name, Profile: profile, EnrollmentCode: code, ExpiresAt: time.Now().Unix() + 600}
}

// Parse 在任何网络请求或落盘前严格校验文件，错误信息不回显文件内容与密钥。
func Parse(reader io.Reader) (Config, error) {
	var config Config
	data, err := io.ReadAll(io.LimitReader(reader, MaxSize+1))
	if err != nil || len(data) > MaxSize {
		return config, errors.New("配置文件读取失败或超过 64 KiB")
	}
	// 兼容 Windows 文本工具保存的 UTF-8 BOM，仍拒绝拼接对象和未知字段。
	decoder := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&config) != nil || decoder.Decode(new(any)) != io.EOF {
		return Config{}, errors.New("配置文件格式无效，请选择服务端导出的接入配置")
	}
	if config.Format != "oryumo-client-config" || config.Version != 1 {
		return Config{}, errors.New("不支持此配置文件版本，请更新客户端或重新导出")
	}
	if config.ExpiresAt <= time.Now().Unix() {
		return Config{}, errors.New("接入配置已过期，请在服务端重新生成并导出")
	}
	config.Name = strings.TrimSpace(config.Name)
	if config.Name == "" || utf8.RuneCountInString(config.Name) > 80 || strings.ContainsFunc(config.Name, unicode.IsControl) {
		return Config{}, errors.New("配置中的服务器名称无效")
	}
	if code, err := hex.DecodeString(config.EnrollmentCode); err != nil || len(code) != 32 {
		return Config{}, errors.New("配置中的一次性登记码无效，请重新导出")
	}
	config.Profile, err = desktopnet.Normalize(config.Profile)
	if err != nil {
		return Config{}, err
	}
	if _, err = desktopnet.TLSConfig(config.Profile); err != nil {
		return Config{}, err
	}
	return config, nil
}
