package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/agent"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
)

// waitFor 对实际异步回执轮询，而不是用固定睡眠推断应用已经完成。
func waitFor(t *testing.T, description string, condition func() bool) {
	t.Helper()
	until := time.Now().Add(15 * time.Second)
	for time.Now().Before(until) {
		if condition() {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("等待超时：", description)
}

// freePort 只用于测试申请临时公开端口，生产入口始终来自管理员端口池。
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port
}

// echoTarget 提供真实设备侧 TCP 服务，数据包含二进制内容，不能由模拟回执替代。
func echoTarget(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	t.Cleanup(func() { l.Close() })
	return l
}

// assertEcho 验证数据确实通过 Agent 往返，而非服务端本地拨号得到的假成功。
func assertEcho(t *testing.T, address string) {
	t.Helper()
	c, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	payload := bytes.Repeat([]byte{0, 1, 2, 3, 128, 255, 'N', 'P', 'S'}, 8192)
	writeDone := make(chan error, 1)
	go func() {
		_, err := c.Write(payload)
		if err == nil {
			err = c.(*net.TCPConn).CloseWrite()
		}
		writeDone <- err
	}()
	result, err := io.ReadAll(c)
	if err != nil {
		t.Fatal(err)
	}
	if err = <-writeDone; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(result, payload) {
		t.Fatal("TCP 穿透数据不一致")
	}
}

// TestTCPHTTPRealEngine 覆盖真实 TLS Agent、API 创建、回执、访问、暂停、失败保留和恢复。
func TestTCPHTTPRealEngine(t *testing.T) {
	f := newFixture(t)
	f.login()
	tlsFixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer tlsFixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(tlsFixture.Certificate())
	clientTLS := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", HTTPListen: "127.0.0.1:0", TLS: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: tlsFixture.TLS.Certificates}, Authenticate: f.store.DeviceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { backend.Close() })
	f.service.Engine = backend
	f.service.Policy.PortMin = 1024
	f.service.Policy.PortMax = 65535
	_, httpPort, _ := net.SplitHostPort(backend.HTTPAddress())
	f.service.Policy.HTTPPort, _ = strconv.Atoi(httpPort)
	worker, err := reconcile.Start(context.Background(), f.store, backend)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { worker.Close() })
	f.service.Notify = worker.Wake
	device, code := f.device(f.a, "真实 Agent 设备")
	credential := f.expect(&http.Client{}, "POST", "/devices/enroll", map[string]string{"code": code}, 200)["device_token"].(string)
	echo := echoTarget(t)
	port := freePort(t)
	tcpIn := input(device, port)
	tcpIn["target"] = echo.Addr().String()
	created := f.expect(f.a, "POST", "/tunnels", tcpIn, 201)
	tcpID := created["id"].(string)
	state := func(id, want string, version int64) bool {
		current := f.expect(f.a, "GET", "/tunnels/"+id, nil, 200)
		return current["state"] == want && (version == 0 || current["applied_version"] == float64(version))
	}
	waitFor(t, "离线设备不虚报运行", func() bool { return state(tcpID, "waiting_device", 0) })
	// 错误根证书不能建立控制通道。
	if bad, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", backend.AgentAddress(), &tls.Config{MinVersion: tls.VersionTLS13}); err == nil {
		bad.Close()
		t.Fatal("接受了不受信任的 TLS 证书")
	}
	startAgent := func() context.CancelFunc {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- agent.Run(ctx, agent.Config{Bridge: backend.AgentAddress(), Token: credential, TLS: clientTLS, RetryInterval: 50 * time.Millisecond})
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Error("Agent 退出后残留任务")
			}
		})
		return cancel
	}
	stopAgent := startAgent()
	waitFor(t, "TCP 应用并收到版本回执", func() bool { return state(tcpID, "running", 1) })
	assertEcho(t, fmt.Sprintf("127.0.0.1:%d", port))
	// HTTP 的 Host 和请求体经过真实反向数据连接到设备侧服务。
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream" {
			w.WriteHeader(200)
			w.Write([]byte("start"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "设备响应:%s:%s:%s", r.URL.Path, string(b), r.Header.Get("X-Forwarded-Host"))
	}))
	defer httpTarget.Close()
	httpIn := map[string]any{"device_id": device, "name": "真实网站", "protocol": "http", "target": strings.TrimPrefix(httpTarget.URL, "http://"), "public_port": 0, "subdomain": "dev", "enabled": true}
	httpTunnel := f.expect(f.a, "POST", "/tunnels", httpIn, 201)
	httpID := httpTunnel["id"].(string)
	domain := httpTunnel["public_endpoint"].(string)
	waitFor(t, "HTTP 应用", func() bool { return state(httpID, "running", 1) })
	requestHTTP := func(host string, want int) string {
		t.Helper()
		r, _ := http.NewRequest("POST", "http://"+backend.HTTPAddress()+"/hello", strings.NewReader("穿透内容"))
		r.Host = host
		r.Header.Set("X-Forwarded-Host", "伪造来源")
		client := &http.Client{Timeout: 5 * time.Second}
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		b, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("HTTP 期望 %d，实际 %d：%s", want, response.StatusCode, b)
		}
		return string(b)
	}
	if body := requestHTTP(domain, 200); !strings.Contains(body, "设备响应:/hello:穿透内容:"+domain) || strings.Contains(body, "伪造来源") {
		t.Fatal("HTTP 数据或代理来源头不正确：", body)
	}
	requestHTTP("other.example.com", 404)
	f.expect(f.b, "GET", "/tunnels/"+httpID, nil, 404)
	// 暂停时不仅关闭监听，还要结束已经建立的连接。
	active, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer active.Close()
	active.SetDeadline(time.Now().Add(5 * time.Second))
	active.Write([]byte("A"))
	b := make([]byte, 1)
	if _, err = io.ReadFull(active, b); err != nil {
		t.Fatal(err)
	}
	update := func(id string, enabled bool, version int, target string) {
		f.expect(f.a, "PATCH", "/tunnels/"+id, map[string]any{"name": "真实隧道", "target": target, "enabled": enabled, "version": version}, 200)
	}
	update(tcpID, false, 1, echo.Addr().String())
	waitFor(t, "TCP 暂停回执", func() bool { return state(tcpID, "paused", 2) })
	active.SetReadDeadline(time.Now().Add(time.Second))
	if _, err = active.Read(b); err == nil {
		t.Fatal("暂停后既有连接仍可读取")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("暂停只停止监听，没有关闭既有连接")
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
		c.Close()
		t.Fatal("暂停后端口仍接受连接")
	}
	streamRequest, _ := http.NewRequest("GET", "http://"+backend.HTTPAddress()+"/stream", nil)
	streamRequest.Host = domain
	stream, err := (&http.Client{Timeout: 3 * time.Second}).Do(streamRequest)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if _, err = io.ReadFull(stream.Body, make([]byte, 5)); err != nil {
		t.Fatal(err)
	}
	update(httpID, false, 1, strings.TrimPrefix(httpTarget.URL, "http://"))
	waitFor(t, "HTTP 暂停回执", func() bool { return state(httpID, "paused", 2) })
	if _, err = io.ReadAll(stream.Body); err == nil {
		t.Fatal("被暂停的 HTTP 流不应继续完整传输")
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("HTTP 暂停后活动流仍未关闭")
	}
	requestHTTP(domain, 404)
	update(tcpID, true, 2, echo.Addr().String())
	update(httpID, true, 2, strings.TrimPrefix(httpTarget.URL, "http://"))
	waitFor(t, "TCP 恢复", func() bool { return state(tcpID, "running", 3) })
	waitFor(t, "HTTP 恢复", func() bool { return state(httpID, "running", 3) })
	assertEcho(t, fmt.Sprintf("127.0.0.1:%d", port))
	requestHTTP(domain, 200)
	// 无效目标的失败版本不能抢先破坏上一条正常配置。
	closedTarget := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	update(tcpID, true, 3, closedTarget)
	waitFor(t, "目标失败保留原生效版本", func() bool { return state(tcpID, "apply_failed", 3) })
	assertEcho(t, fmt.Sprintf("127.0.0.1:%d", port))
	update(tcpID, true, 4, echo.Addr().String())
	waitFor(t, "修改目标后恢复", func() bool { return state(tcpID, "running", 5) })
	// 外部进程占用预留端口时不能误报已应用，释放后无需另建版本即可恢复。
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	busyPort := occupied.Addr().(*net.TCPAddr).Port
	busyInput := input(device, busyPort)
	busyInput["target"] = echo.Addr().String()
	busyTunnel := f.expect(f.a, "POST", "/tunnels", busyInput, 201)
	busyID := busyTunnel["id"].(string)
	waitFor(t, "端口冲突不报成功", func() bool { return state(busyID, "apply_failed", 0) })
	occupied.Close()
	waitFor(t, "释放端口自动重试", func() bool { return state(busyID, "running", 1) })
	// Agent 退出后关闭入口，重连按相同版本重建，不能依赖重新保存。
	stopAgent()
	waitFor(t, "断线关闭 TCP", func() bool { return state(tcpID, "waiting_device", 0) })
	requestHTTP(domain, 404)
	startAgent()
	waitFor(t, "重连恢复版本", func() bool { return state(tcpID, "running", 5) })
	waitFor(t, "重连恢复 HTTP", func() bool { return state(httpID, "running", 3) })
	assertEcho(t, fmt.Sprintf("127.0.0.1:%d", port))
	// 服务端引擎重启，数据库中的运行状态必须重新经过目标验证和实际监听。
	address := backend.AgentAddress()
	worker.Close()
	backend.Close()
	backend, err = engine.Start(engine.Config{AgentListen: address, PublicIP: "127.0.0.1", HTTPListen: "127.0.0.1:0", TLS: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: tlsFixture.TLS.Certificates}, Authenticate: f.store.DeviceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	f.service.Engine = backend
	worker, err = reconcile.Start(context.Background(), f.store, backend)
	if err != nil {
		t.Fatal(err)
	}
	f.service.Notify = worker.Wake
	waitFor(t, "服务重启恢复 TCP", func() bool { return state(tcpID, "running", 5) })
	waitFor(t, "服务重启恢复 HTTP", func() bool { return state(httpID, "running", 3) })
	assertEcho(t, fmt.Sprintf("127.0.0.1:%d", port))
	requestHTTP(domain, 200)
	f.expect(f.a, "POST", "/devices/"+device+"/revoke", nil, 204)
	waitFor(t, "撤销实际断开", func() bool { return !backend.Online(device) && state(tcpID, "device_revoked", 6) })
	requestHTTP(domain, 404)
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), time.Second); err == nil {
		c.Close()
		t.Fatal("撤销后公开监听仍存在")
	}
}
