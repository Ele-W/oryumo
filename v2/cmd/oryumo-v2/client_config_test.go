package main

import (
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// TestExportedClientProfile 检查公开主机推导、端口映射、自签名证书携带及远程 TLS 边界。
func TestExportedClientProfile(t *testing.T) {
	server := httptest.NewTLSServer(nil)
	defer server.Close()
	for _, test := range []struct{ origin, advertised, expected string }{
		{"https://edge.example:8443", "", "edge.example:8025"},
		{"https://edge.example", "agent.example:18025", "agent.example:18025"},
		{"https://[2001:db8::1]:8443", "", "[2001:db8::1]:8025"},
	} {
		profile, err := exportedClientProfile(test.origin, test.advertised, "0.0.0.0:8025", "", server.TLS, server.TLS)
		if err != nil || profile.Bridge != test.expected || profile.InsecureLoopback {
			t.Fatal("公开接入参数推导错误", err)
		}
		if strings.Count(profile.CA, "BEGIN CERTIFICATE") != 1 || strings.Contains(profile.CA, "PRIVATE KEY") {
			t.Fatal("公开证书缺失、重复或混入私钥")
		}
		config, err := desktopnet.TLSConfig(profile)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = server.Certificate().Verify(x509.VerifyOptions{Roots: config.RootCAs}); err != nil {
			t.Fatal("随附证书无法验证原始自签名服务", err)
		}
	}
	profile, err := exportedClientProfile("http://127.0.0.1:8090", "", "127.0.0.1:8025", "", nil, nil)
	if err != nil || !profile.InsecureLoopback {
		t.Fatal("本机开发配置无法导出", err)
	}
	if _, err := exportedClientProfile("http://edge.example", "", "127.0.0.1:8025", "", nil, nil); err == nil {
		t.Fatal("远程配置错误启用了明文 Agent")
	}
	// 即使公开证书有效，误混入私钥的文件也必须整体拒绝，避免输出敏感内容。
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	filename := filepath.Join(t.TempDir(), "client-ca.pem")
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("测试私钥")})
	if err = os.WriteFile(filename, append(certificate, private...), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := exportedClientProfile("https://edge.example", "", "0.0.0.0:8025", filename, server.TLS, nil); err == nil {
		t.Fatal("包含私钥的客户端证书文件被接受")
	}
}
