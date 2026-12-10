package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPrivateLocalEndpoints 验证真实 Windows 回环进程归属、网页 Host 隔离和退出时的本机入口回收。
func TestPrivateLocalEndpoints(t *testing.T) {
	id := strings.Repeat("a", 64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/access") {
			c, b, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			defer c.Close()
			io.WriteString(b, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: oryumo-stream\r\n\r\n")
			b.Flush()
			msg, err := b.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(msg, "GET ") {
				for {
					line, err := b.ReadString('\n')
					if err != nil {
						return
					}
					if line == "\r\n" {
						break
					}
				}
				io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok")
			} else {
				io.WriteString(c, msg)
			}
			return
		}
		json.NewEncoder(w).Encode(domain.Tunnel{ID: id, Private: true, Target: "127.0.0.1:80", Version: 1, AppliedVersion: 1, State: "running", Enabled: true})
	}))
	defer srv.Close()
	a := New(t.TempDir(), nil)
	client, err := desktopnet.New(desktopnet.Profile{Server: srv.URL, Bridge: "127.0.0.1:8000", InsecureLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	client.Account = "测试账号"
	a.client = client
	defer a.ShutdownWindow()
	endpoint, err := a.privateEndpoint(id, false)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	io.WriteString(c, "hello\n")
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != "hello\n" {
		t.Fatal("同一 Windows 用户的回环转发失败", err)
	}
	web, err := a.privateEndpoint(id, true)
	if err != nil {
		t.Fatal(err)
	}
	// 显式连到回环 IP，单独测试 HTTP Host 的限制，不依赖测试机器的 DNS。
	_, port, _ := net.SplitHostPort(web)
	request := func(host string) int {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+port, nil)
		req.Host = host
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode == 200 && string(body) != "ok" {
			t.Fatal("网页内容错误")
		}
		return res.StatusCode
	}
	if request("other.localhost") != 403 || request(web) != 200 {
		t.Fatal("网页入口域名校验失败")
	}
	a.ShutdownWindow()
	if after, err := net.DialTimeout("tcp", endpoint, time.Second); err == nil {
		after.Close()
		t.Fatal("退出后本机监听仍然存在")
	}
}
