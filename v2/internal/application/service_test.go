package application

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// TestEndpointPolicy 验证 HTTP 账户命名空间、DNS 长度和目标格式，防止入口校验只停留在前端。
func TestEndpointPolicy(t *testing.T) {
	store, err := repository.Open(filepath.Join(t.TempDir(), "policy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	s, err := New(store, domain.Policy{PublicHost: "::1", DomainSuffix: "example.com", PortMin: 20000, PortMax: 20010, DeviceLimit: 10, TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	owner, err := store.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := s.CreateDevice(ctx, owner.ID, "我的设备", "linux")
	if err != nil {
		t.Fatal(err)
	}
	in := domain.TunnelInput{DeviceID: d.ID, Name: "站点", Protocol: "http", Target: "[::1]:3000", Subdomain: "dev", Enabled: true}
	tunnel, err := s.CreateTunnel(ctx, owner.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(tunnel.PublicEndpoint) > 253 || !strings.HasSuffix(tunnel.PublicEndpoint, ".example.com") {
		t.Fatal("域名不符合策略")
	}
	for _, label := range strings.Split(tunnel.PublicEndpoint, ".") {
		if len(label) > 63 {
			t.Fatal("账户命名空间超出 DNS 标签长度")
		}
	}
	for _, subdomain := range []string{"other.example.com", "-dev", "UPPER", "a/b"} {
		in.Subdomain = subdomain
		if _, err = s.CreateTunnel(ctx, owner.ID, in); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("接受了无效域名标签 %s", subdomain)
		}
	}
	in.Subdomain = "dev"
	in.Protocol = "tcp"
	in.PublicPort = 20001
	if _, err = s.CreateTunnel(ctx, owner.ID, in); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("TCP 接受了额外域名参数")
	}
	in.Subdomain = ""
	for _, value := range []string{"https://localhost:3000", "localhost:0", "localhost:65536", "127.0.0.1:22,127.0.0.1:23", "localhost"} {
		in.Target = value
		if _, err = s.CreateTunnel(ctx, owner.ID, in); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("接受了无效本地目标 %s", value)
		}
	}
	in.Target = "[::1]:3000"
	tunnel, err = s.CreateTunnel(ctx, owner.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if tunnel.PublicEndpoint != "[::1]:20001" {
		t.Fatal("IPv6 公开入口格式错误")
	}
}
