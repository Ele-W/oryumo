package desktop

import (
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestSSHUsernameBoundary 验证常见账户可用，空值保留系统默认，命令和选项不能混入参数。
func TestSSHUsernameBoundary(t *testing.T) {
	for _, user := range []string{"", "root", "ubuntu", "user-name", "_service"} {
		target := ConnectionTarget{Kind: "ssh"}
		if err := connectionUser(&target, user); err != nil || target.User != user {
			t.Fatal("合法 SSH 用户名被拒绝", user, err)
		}
	}
	for _, user := range []string{"-oProxyCommand=x", "user name", "root@host", "root;command", "root\ncommand"} {
		if err := connectionUser(&ConnectionTarget{Kind: "ssh"}, user); err == nil {
			t.Fatal("非法 SSH 参数被接受", user)
		}
	}
}

// TestShortcutBoundary 验证原生快捷入口只生成固定操作，并拒绝命令注入、错误协议和旧版本。
func TestShortcutBoundary(t *testing.T) {
	base := domain.Tunnel{Protocol: "tcp", PublicEndpoint: "edge.example:28010", Enabled: true, State: "running", Version: 2, AppliedVersion: 2}
	for _, kind := range []string{"web", "rdp", "ssh"} {
		value, err := connectionTarget(base, kind)
		if err != nil || value.Host != "edge.example" || value.Port != "28010" {
			t.Fatal("合法快捷入口被拒绝", kind, err)
		}
	}
	ipv6 := base
	ipv6.PublicEndpoint = "[::1]:28010"
	if value, err := connectionTarget(ipv6, "ssh"); err != nil || value.Host != "::1" {
		t.Fatal("IPv6 入口未正确拆分", err)
	}
	for _, endpoint := range []string{"-oProxyCommand=bad:22", "host & start bad:22", "host\r\ncommand:22", "user@host:22", "host:70000", "http://host:80", "host/path:22"} {
		invalid := base
		invalid.PublicEndpoint = endpoint
		if _, err := connectionTarget(invalid, "ssh"); err == nil {
			t.Fatal("非法连接参数被接受", endpoint)
		}
	}
	invalid := base
	invalid.AppliedVersion = 1
	if _, err := connectionTarget(invalid, "rdp"); err == nil {
		t.Fatal("旧版本隧道仍可打开")
	}
	if _, err := connectionTarget(base, "powershell"); err == nil {
		t.Fatal("允许启动任意工具")
	}
	web := base
	web.Protocol = "http"
	web.AccessURL = "http://app.example:28002"
	if value, err := connectionTarget(web, "web"); err != nil || value.Address != web.AccessURL {
		t.Fatal("HTTP 完整访问地址未保留", err)
	}
	for _, address := range []string{"file:///C:/Windows", "javascript:alert(1)", "http://user@host", "http://host/path?command=x"} {
		web.AccessURL = address
		if _, err := connectionTarget(web, "web"); err == nil {
			t.Fatal("接受了非固定网页入口", address)
		}
	}
}
