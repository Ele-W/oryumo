package desktopnet

import "testing"

// TestNativeRequestBoundary 保证原生绑定不能被当作任意 URL、旧 API 或路径穿越代理。
func TestNativeRequestBoundary(t *testing.T) {
	for _, path := range []string{"https://example.com", "/../auth/login", "/tunnels?owner=other", "/tunnels/%2e%2e", "/admin/users", "/devices/other/revoke"} {
		if Allowed("GET", path) || Allowed("POST", path) {
			t.Fatal("原生请求错误接受路径", path)
		}
	}
	if !Allowed("GET", "/session") || !Allowed("POST", "/tunnels") || Allowed("DELETE", "/tunnels") {
		t.Fatal("固定契约校验错误")
	}
	for _, p := range []Profile{{Server: "http://example.com", Bridge: "example.com:8025", InsecureLoopback: true}, {Server: "http://127.0.0.1:8090", Bridge: "0.0.0.0:8025", InsecureLoopback: true}, {Server: "https://example.com/path", Bridge: "example.com:8025"}} {
		if _, err := Normalize(p); err == nil {
			t.Fatal("错误接受不安全来源", p.Server)
		}
	}
}
