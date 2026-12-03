package clientconfig

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// TestPortableConfigValidation 验证跨端格式和危险输入拒绝，失败时不输出原始凭据。
func TestPortableConfigValidation(t *testing.T) {
	valid := New(desktopnet.Profile{Server: "https://edge.example", Bridge: "edge.example:8025"}, strings.Repeat("a", 64))
	encode := func(value Config) string {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal("测试配置编码失败")
		}
		return string(data)
	}
	for _, prefix := range []string{"", "\xef\xbb\xbf"} {
		got, err := Parse(strings.NewReader(prefix + encode(valid)))
		if err != nil || got != valid {
			t.Fatal("有效接入配置无法往返解析", err)
		}
	}
	cases := map[string]func(*Config){
		"过期":     func(value *Config) { value.ExpiresAt = time.Now().Unix() - 1 },
		"其他格式":   func(value *Config) { value.Format = "other" },
		"未来版本":   func(value *Config) { value.Version = 2 },
		"控制字符名称": func(value *Config) { value.Name = "测试\x00" },
		"无效登记码":  func(value *Config) { value.EnrollmentCode = "invalid" },
		"服务器路径":  func(value *Config) { value.Profile.Server += "/unexpected" },
		"通道缺少端口": func(value *Config) { value.Profile.Bridge = "edge.example" },
		"远程明文":   func(value *Config) { value.Profile.InsecureLoopback = true },
		"无效证书":   func(value *Config) { value.Profile.CA = "不是证书" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			value := valid
			mutate(&value)
			if _, err := Parse(strings.NewReader(encode(value))); err == nil {
				t.Fatal("无效接入配置被接受")
			}
		})
	}
	for _, data := range []string{encode(valid) + "{}", strings.TrimSuffix(encode(valid), "}") + `,"unknown":true}`, strings.Repeat("x", MaxSize+1)} {
		if _, err := Parse(strings.NewReader(data)); err == nil {
			t.Fatal("拼接、额外字段或超大配置被接受")
		}
	}
}
