package main

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// TestOptionalHTTPManagement 验证额外明文页面的真实登录、Cookie 属性和独立来源校验。
func TestOptionalHTTPManagement(t *testing.T) {
	store, err := repository.Open(filepath.Join(t.TempDir(), "oryumo-v2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.CreateUser(context.Background(), "http-check", "temporary-test-password"); err != nil {
		t.Fatal(err)
	}
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", PortMin: 28010, PortMax: 28030, DeviceLimit: 10, TunnelLimit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if server, listener, err := plainManagement(service, "", "", api.Config{}); server != nil || listener != nil || err != nil {
		t.Fatal("未启用时不得创建额外监听")
	}
	for _, pair := range [][2]string{{"127.0.0.1:0", ""}, {"", "http://console.example.com"}, {"127.0.0.1:0", "https://console.example.com"}, {"127.0.0.1:0", "http://console.example.com/path"}} {
		if _, _, err = plainManagement(service, pair[0], pair[1], api.Config{}); err == nil {
			t.Fatal("无效 HTTP 配置未拒绝")
		}
	}
	origin := "http://console.example.com:28000"
	server, listener, err := plainManagement(service, "127.0.0.1:0", origin, api.Config{WebDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	go server.Serve(listener)
	client := &http.Client{Timeout: 3 * time.Second}
	request, _ := http.NewRequest(http.MethodPost, "http://"+listener.Addr().String()+"/api/v2/auth/login", strings.NewReader(`{"username":"http-check","password":"temporary-test-password"}`))
	request.Host = "console.example.com:28000"
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK || len(response.Cookies()) != 2 {
		t.Fatalf("HTTP 登录失败：%d", response.StatusCode)
	}
	for _, cookie := range response.Cookies() {
		if cookie.Secure || cookie.SameSite != http.SameSiteStrictMode {
			t.Fatal("HTTP Cookie 属性与入口协议不符")
		}
	}
	for _, host := range []string{"console.example.com:28000", "untrusted.example.com"} {
		request, _ = http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/healthz", nil)
		request.Host = host
		response, err = client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		want := http.StatusOK
		if host != "console.example.com:28000" {
			want = http.StatusForbidden
		}
		if response.StatusCode != want {
			t.Fatalf("HTTP 来源校验错误：%s，%d", host, response.StatusCode)
		}
	}
}
