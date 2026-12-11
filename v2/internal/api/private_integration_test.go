package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/Ele-W/oryumo/v2/internal/agent"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPrivateAccessAcrossLogins 使用真实反向通道和两个账号检查公开转私密、继承和定向撤销。
func TestPrivateAccessAcrossLogins(t *testing.T) {
	f := newFixture(t)
	f.login()
	port := freePort(t)
	f.service.Policy.PortMin = port
	f.service.Policy.PortMax = port
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", HTTPListen: "127.0.0.1:0", PublicIP: "127.0.0.1", AuthorizePublic: f.store.AuthorizePublic, Authenticate: f.store.DeviceIdentity, RecordTraffic: f.store.RecordTraffic})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	f.service.Engine = backend
	worker, err := reconcile.Start(context.Background(), f.store, backend)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	f.service.Notify = worker.Wake
	device, code := f.device(f.a, "现场设备")
	token := f.expect(f.a, "POST", "/devices/enroll", map[string]string{"code": code}, 200)["device_token"].(string)
	allowFixturePublic(t, f, device)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go agent.Run(ctx, agent.Config{Bridge: backend.AgentAddress(), Token: token, RetryInterval: 20 * time.Millisecond})
	target := echoTarget(t)
	in := input(device, port)
	in["target"] = target.Addr().String()
	tid := f.expect(f.a, "POST", "/tunnels", in, 201)["id"].(string)
	base := "/tunnels/" + tid
	running := func(id string) {
		waitFor(t, "隧道生效", func() bool {
			r := f.expect(f.a, "GET", "/tunnels/"+id, nil, 200)
			return r["state"] == "running" && r["applied_version"] == r["version"]
		})
	}
	running(tid)
	address := fmt.Sprintf("127.0.0.1:%d", port)
	old, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	echo := func(c net.Conn) {
		t.Helper()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write([]byte("test")); err != nil {
			t.Fatal(err)
		}
		buf := make([]byte, 4)
		if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "test" {
			t.Fatal("未收到真实转发响应", err)
		}
		c.SetDeadline(time.Time{})
	}
	closed := func(c net.Conn) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err := c.Read(make([]byte, 1))
		if err == nil {
			t.Fatal("旧连接仍可读")
		}
		if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
			t.Fatal("连接未及时断开")
		}
	}
	// 从公开入口发送可精确计数的数据，同时验证其他账户没有看到这些字节。
	checkTraffic := func(client *http.Client, bytes float64) {
		t.Helper()
		report := f.expect(client, "GET", "/traffic", nil, 200)
		for _, key := range []string{"today", "total"} {
			count := report[key].(map[string]any)
			if count["upload"] != bytes || count["download"] != bytes {
				t.Fatalf("流量不符 %s：%v，期望 %.0f", key, count, bytes)
			}
		}
	}
	echo(old)
	checkTraffic(f.a, 4)
	checkTraffic(f.b, 0)
	f.expect(f.b, "PUT", base+"/privacy", map[string]any{"private": true, "version": 1}, 404)
	f.expect(f.a, "PUT", base+"/privacy", map[string]any{"private": true, "version": 1}, 204)
	closed(old)
	if leak, err := net.DialTimeout("tcp", address, time.Second); err == nil {
		leak.Close()
		t.Fatal("旧公网地址仍开放")
	}
	running(tid)
	login := func(name string) *desktopnet.Client {
		client, err := desktopnet.New(desktopnet.Profile{Server: f.server.URL, Bridge: backend.AgentAddress(), InsecureLoopback: true})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]string{"username": name, "password": f.password})
		var identity struct{ User struct{ ID string } }
		res, err := desktopnet.Call(client.HTTP, client.Profile, desktopnet.Proof{}, "POST", "/auth/login", string(body), "")
		if err != nil || res.Status != 200 || json.Unmarshal([]byte(res.Body), &identity) != nil {
			t.Fatal("登录失败", err)
		}
		client.Account = identity.User.ID
		return client
	}
	a, b, other := login("alice"), login("alice"), login("bravo")
	if c, err := other.PrivateStream(ctx, tid); err == nil {
		c.Close()
		t.Fatal("跨账号建立了数据流")
	}
	anonymous, _ := desktopnet.New(a.Profile)
	if c, err := anonymous.PrivateStream(ctx, tid); err == nil {
		c.Close()
		t.Fatal("访客建立了数据流")
	}
	open := func(c *desktopnet.Client, id string) net.Conn {
		t.Helper()
		stream, err := c.PrivateStream(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { stream.Close() })
		return stream
	}
	first, second := open(a, tid), open(b, tid)
	echo(first)
	echo(second)
	// 第二个管理入口使用真实 TLS 和测试 CA，和第一个入口共用账号及撤销状态。
	secure := httptest.NewUnstartedServer(nil)
	origin := "https://" + secure.Listener.Addr().String()
	handler, err := New(f.service, Config{Origin: origin, SecureCookie: true})
	if err != nil {
		t.Fatal(err)
	}
	secure.Config.Handler = handler
	secure.StartTLS()
	defer secure.Close()
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: secure.Certificate().Raw})
	tlsClient, err := desktopnet.New(desktopnet.Profile{Server: origin, Bridge: backend.AgentAddress(), CA: string(ca)})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"username": "alice", "password": f.password})
	res, err := desktopnet.Call(tlsClient.HTTP, tlsClient.Profile, desktopnet.Proof{}, "POST", "/auth/login", string(body), "")
	if err != nil || res.Status != 200 {
		t.Fatal("TLS 登录失败", err)
	}
	tlsClient.Account = a.Account
	encrypted := open(tlsClient, tid)
	echo(encrypted)
	// 两个私密桌面入口及可信加密入口都计入同一隧道。
	checkTraffic(f.a, 16)
	// 查询本机会话的独立标识，先验证其他账号不能撤销，再从同账号的另一台电脑执行撤销。
	sessions := f.expect(b.HTTP, "GET", "/logins", nil, 200)
	var handle string
	for _, raw := range sessions["items"].([]any) {
		row := raw.(map[string]any)
		if row["current"] == true {
			handle = row["id"].(string)
		}
	}
	if handle == "" {
		t.Fatal("未找到当前登录")
	}
	f.expect(other.HTTP, "DELETE", "/logins/"+handle, nil, 404)
	f.expect(a.HTTP, "DELETE", "/logins/"+handle, nil, 204)
	closed(second)
	echo(first)
	echo(encrypted)
	if c, err := b.PrivateStream(ctx, tid); err == nil {
		c.Close()
		t.Fatal("被撤销登录可以重连")
	}
	// 新私密服务不占用已满端口池，整机私密约束旧客户端创建，并禁止单隧道降低权限。
	devicePath := "/devices/" + device + "/privacy"
	f.expect(a.HTTP, "PUT", devicePath, map[string]bool{"private": true}, 204)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "仅本人可见") }))
	defer page.Close()
	httpIn := map[string]any{"device_id": device, "name": "设备网页", "protocol": "http", "target": page.Listener.Addr().String(), "enabled": true}
	created := f.expect(a.HTTP, "POST", "/tunnels", httpIn, 201)
	hid := created["id"].(string)
	if created["private"] != true || created["public_endpoint"] != "" {
		t.Fatal("设备私密没有被继承")
	}
	running(hid)
	h := open(a, hid)
	h.SetDeadline(time.Now().Add(3 * time.Second))
	fmt.Fprint(h, "GET / HTTP/1.0\r\nHost: private\r\n\r\n")
	payload, err := io.ReadAll(h)
	if err != nil || !strings.Contains(string(payload), "仅本人可见") {
		t.Fatal("私密网页没有返回目标内容", err)
	}
	f.expect(a.HTTP, "PUT", "/tunnels/"+hid+"/privacy", map[string]any{"private": false, "version": 1}, 409)
	f.expect(a.HTTP, "PUT", devicePath, map[string]bool{"private": false}, 204)
	if f.expect(a.HTTP, "GET", "/tunnels/"+hid, nil, 200)["private"] != true {
		t.Fatal("取消整机私密意外公开旧服务")
	}
	f.expect(a.HTTP, "PUT", base+"/privacy", map[string]any{"private": false, "version": 2}, 204)
	running(tid)
	assertEcho(t, address)
	f.expect(a.HTTP, "POST", "/auth/logout", nil, 204)
	assertEcho(t, address)
	// 平台停用必须同时断开已建立的公开与私密流，恢复时使用原设备与端口。
	if err := f.store.InitAdmin(ctx, "bravo"); err != nil {
		t.Fatal(err)
	}
	operator := login("bravo")
	privateInput := input(device, 0)
	privateInput["name"], privateInput["private"], privateInput["target"] = "停用验收", true, target.Addr().String()
	privateID := f.expect(f.a, "POST", "/tunnels", privateInput, 201)["id"].(string)
	running(privateID)
	privateConn := open(tlsClient, privateID)
	publicConn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer publicConn.Close()
	echo(publicConn)
	echo(privateConn)
	statusPath := "/admin/users/" + a.Account + "/status"
	f.expect(operator.HTTP, "PUT", statusPath, map[string]bool{"active": false}, 204)
	closed(privateConn)
	closed(publicConn)
	// 等待至少一次被拒绝的重连；若错误地把临时停用报告为撤销，旧 Agent 会永久退出。
	time.Sleep(150 * time.Millisecond)
	f.expect(f.a, "GET", "/session", nil, 401)
	f.expect(operator.HTTP, "PUT", statusPath, map[string]bool{"active": true}, 204)
	f.expect(f.a, "GET", "/session", nil, 401)
	waitFor(t, "恢复原设备及公开端口", func() bool {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err != nil {
			return false
		}
		conn.Close()
		return true
	})
	assertEcho(t, address)
}
