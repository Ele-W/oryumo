package desktopnet

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestManagementAddressProtocols 覆盖远程域名、局域网 IP 和回环地址，管理协议不依赖开发开关。
func TestManagementAddressProtocols(t *testing.T) {
	for _, server := range []string{"http://remote.example:28000", "https://remote.example:28003", "http://192.168.1.10:28000", "http://127.0.0.1:8090", "https://[::1]:28003"} {
		t.Run(server, func(t *testing.T) {
			profile, err := Normalize(Profile{Server: server, Bridge: "remote.example:28001"})
			if err != nil || profile.Server != server || profile.InsecureLoopback {
				t.Fatal("合法管理地址被拒绝或意外启用回环模式", err)
			}
			// HTTP 管理地址仍构造可校验证书的 TLS 配置，供独立 Agent 通道使用。
			config, err := TLSConfig(profile)
			if err != nil || config == nil || config.InsecureSkipVerify {
				t.Fatal("管理协议改变了 Agent 证书校验", err)
			}
		})
	}
	for _, server := range []string{"ftp://remote.example", "remote.example:28000", "http://user:password@remote.example", "http://remote.example/path", "https://remote.example?query=1", "http://remote.example#fragment"} {
		if _, err := Normalize(Profile{Server: server, Bridge: "remote.example:28001"}); err == nil {
			t.Fatal("无效管理来源未拒绝", server)
		}
	}
}

// TestManagementRequests 验证实际 HTTP/HTTPS 请求，并保证 HTTPS 仍要求可信证书。
func TestManagementRequests(t *testing.T) {
	for _, secure := range []bool{false, true} {
		name := "HTTP"
		if secure {
			name = "HTTPS"
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v2/devices/enroll" || r.Method != http.MethodPost {
					t.Error("管理请求没有使用既定登记接口")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"device_id":"test-device"}`))
			}))
			if secure {
				server.StartTLS()
			} else {
				server.Start()
			}
			defer server.Close()
			profile := Profile{Server: server.URL, Bridge: "remote.example:28001"}
			client, err := New(profile)
			if err != nil {
				t.Fatal("非开发模式无法创建管理客户端", err)
			}
			defer client.HTTP.CloseIdleConnections()
			if secure {
				if _, err := Call(client.HTTP, profile, Proof{}, "POST", "/devices/enroll", `{}`, ""); err == nil {
					t.Fatal("HTTPS 意外接受了不可信证书")
				}
				profile.CA = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
				client, err = New(profile)
				if err != nil {
					t.Fatal("无法加载私有 CA", err)
				}
				defer client.HTTP.CloseIdleConnections()
			}
			response, err := Call(client.HTTP, profile, Proof{}, "POST", "/devices/enroll", `{}`, "")
			if err != nil || response.Status != http.StatusOK || !strings.Contains(response.Body, "test-device") {
				t.Fatal("管理请求未取得真实响应", response, err)
			}
		})
	}
}

// TestHTTPRedirectBlocked 保证新增 HTTP 支持后仍不会跟随重定向发送登记密钥。
func TestHTTPRedirectBlocked(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	profile := Profile{Server: server.URL, Bridge: "remote.example:28001"}
	client, err := New(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer client.HTTP.CloseIdleConnections()
	if _, err := Call(client.HTTP, profile, Proof{}, "POST", "/devices/enroll", `{}`, ""); err == nil {
		t.Fatal("HTTP 登记意外跟随了重定向")
	}
}
