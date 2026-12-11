package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/agent"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
)

// allowFixturePublic 为已有公开转发测试显式授权回环地址，保留其版本及重连验收场景。
func allowFixturePublic(t *testing.T, f *fixture, id string) {
	t.Helper()
	owner := f.expect(f.a, "GET", "/session", nil, 200)["user"].(map[string]any)["id"].(string)
	if err := f.store.SetDeviceAccess(context.Background(), owner, id, domain.DeviceAccess{Version: 1, Rules: []domain.AccessRule{{Kind: "ip", Value: "127.0.0.1"}}}, nil); err != nil {
		t.Fatal(err)
	}
}

// bearerTransport 仅在测试中模拟独立设备的凭据；不会向生产客户端暴露令牌。
type bearerTransport struct{ token string }

// RoundTrip 在独立客户端注入测试设备凭据，账号 Cookie 不参与这次身份验证。
func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// TestDeviceSelfManagement 验证免账号发布、幂等重试、同账号跨设备隔离及撤销后的写入拒绝。
func TestDeviceSelfManagement(t *testing.T) {
	f := newFixture(t)
	f.login()
	a, code := f.device(f.a, "免登录设备")
	b, otherCode := f.device(f.a, "同账号另一台设备")
	token := f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": code}, 200)["device_token"].(string)
	f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": otherCode}, 200)
	device := &http.Client{Transport: bearerTransport{token}}
	w := f.expect(device, "GET", "/agent/tunnels", nil, 200)
	if w["management"] != true {
		t.Fatal("设备管理能力未协商")
	}
	in := input(a, 0)
	in["request_id"] = strings.Repeat("a", 64)
	created := f.expect(device, "POST", "/agent/tunnels", in, 201)
	id := created["id"].(string)
	if f.expect(device, "POST", "/agent/tunnels", in, 201)["id"] != id {
		t.Fatal("重试重复创建")
	}
	f.expect(device, "POST", "/agent/tunnels", input(b, 0), 404)
	other := f.expect(f.a, "POST", "/tunnels", input(b, 0), 201)["id"].(string)
	patch := map[string]any{"name": "已修改", "target": "127.0.0.1:3389", "enabled": true, "version": 1}
	f.expect(device, "PATCH", "/agent/tunnels/"+other, patch, 404)
	f.expect(device, "DELETE", "/agent/tunnels/"+other, map[string]int{"version": 1}, 404)
	f.expect(device, "PATCH", "/agent/tunnels/"+id, patch, 200)
	f.expect(device, "PATCH", "/agent/tunnels/"+id, patch, 409)
	f.expect(device, "DELETE", "/agent/tunnels/"+id, map[string]int{"version": 2}, 204)
	f.expect(device, "POST", "/agent/tunnels", in, 410)
	f.expect(f.a, "POST", "/devices/"+a+"/revoke", nil, 204)
	f.expect(device, "POST", "/agent/tunnels", input(a, 0), 401)
}

// TestAccessRulesAndCatalog 验证三类白名单、私密优先、管理隔离、地址规范化、来源头伪造及规则并发冲突。
func TestAccessRulesAndCatalog(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.store.InitAdmin(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	f.login()
	device, code := f.device(f.a, "公开设备")
	viewer, viewerCode := f.device(f.b, "授权设备")
	ownerToken := f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": code}, 200)["device_token"].(string)
	viewerToken := f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": viewerCode}, 200)["device_token"].(string)
	created := f.expect(f.a, "POST", "/tunnels", input(device, 0), 201)
	id := created["id"].(string)
	account := f.expect(f.b, "GET", "/session", nil, 200)["user"].(map[string]any)["id"].(string)
	deviceClient := &http.Client{Transport: bearerTransport{viewerToken}}
	count := func(c *http.Client) int { return len(f.expect(c, "GET", "/shared/catalog", nil, 200)["items"].([]any)) }
	if count(http.DefaultClient) != 0 || count(f.b) != 0 || count(deviceClient) != 0 {
		t.Fatal("空白名单暴露资源")
	}
	self := &http.Client{Transport: bearerTransport{ownerToken}}
	if count(self) != 1 || count(f.a) != 1 {
		t.Fatal("所属账号或本设备无法访问")
	}
	base := "/admin/access/devices/" + device
	f.expect(f.b, "GET", base, nil, 403)
	f.expect(f.b, "PUT", base, domain.DeviceAccess{Version: 1}, 403)
	version := 1
	set := func(rules []domain.AccessRule) {
		t.Helper()
		f.expect(f.a, "PUT", base, domain.DeviceAccess{Version: int64(version), Rules: rules}, 200)
		version++
	}
	set([]domain.AccessRule{{Kind: "account", Value: account}})
	// 总览返回数据库已保存版本与规则，重新进入页面不需要依赖编辑器的本地状态。
	inventory := f.expect(f.a, "GET", "/admin/access/devices", nil, 200)["items"].([]any)
	var found bool
	for _, raw := range inventory {
		d := raw.(map[string]any)
		if d["id"] == device {
			a := d["access"].(map[string]any)
			rs := a["rules"].([]any)
			found = d["owner_active"] == true && a["version"] == float64(2) && len(rs) == 1 && rs[0].(map[string]any)["value"] == account
		}
	}
	if !found {
		t.Fatal("管理员总览没有返回真实已保存规则")
	}
	if count(f.b) != 1 || count(deviceClient) != 0 {
		t.Fatal("账号授权错误地赋予设备身份")
	}
	item := f.expect(f.b, "GET", "/shared/catalog", nil, 200)["items"].([]any)[0].(map[string]any)
	if item["target"] != "" || item["shared"] != true || item["service_kind"] != "WEB" {
		t.Fatal("共享条目未脱敏或权限标记错误")
	}
	f.expect(f.b, "PATCH", "/tunnels/"+id, map[string]any{"name": "越权", "target": "127.0.0.1:22", "enabled": false, "version": 2}, 404)
	set([]domain.AccessRule{{Kind: "device", Value: viewer}})
	if count(deviceClient) != 1 || count(f.b) != 0 {
		t.Fatal("设备授权错误地赋予所属账号")
	}
	set([]domain.AccessRule{{Kind: "ip", Value: "192.0.2.129/24"}})
	rules := f.expect(f.a, "GET", base, nil, 200)["rules"].([]any)
	if rules[0].(map[string]any)["value"] != "192.0.2.0/24" {
		t.Fatal("CIDR 未规范化")
	}
	req, _ := http.NewRequest("GET", f.server.URL+"/api/v2/shared/catalog", nil)
	req.Header.Set("X-Forwarded-For", "192.0.2.1")
	req.Header.Set("X-ORYUMO-Account", account)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var forged domain.SharedCatalog
	json.NewDecoder(res.Body).Decode(&forged)
	res.Body.Close()
	if len(forged.Items) != 0 {
		t.Fatal("伪造转发或身份头绕过授权")
	}
	set([]domain.AccessRule{{Kind: "ip", Value: "127.0.0.1"}})
	if count(http.DefaultClient) != 1 {
		t.Fatal("来源 IP 授权无效")
	}
	f.expect(f.a, "PUT", base, domain.DeviceAccess{Version: 1}, 409)
	f.expect(f.a, "PUT", base, domain.DeviceAccess{Version: int64(version), Rules: []domain.AccessRule{{Kind: "ip", Value: "example.com"}}}, 400)
	tunnel := f.expect(f.a, "GET", "/tunnels/"+id, nil, 200)
	f.expect(f.a, "PUT", "/tunnels/"+id+"/privacy", map[string]any{"private": true, "version": tunnel["version"]}, 204)
	if count(http.DefaultClient) != 0 || count(deviceClient) != 0 {
		t.Fatal("白名单越过私密限制")
	}
}

// TestAccessEnforcedOnRealStreams 使用真实 Agent 验证端口直连拒绝、账号和设备认证流、撤权断流与 IP 放行。
func TestAccessEnforcedOnRealStreams(t *testing.T) {
	f := newFixture(t)
	f.login()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	port := freePort(t)
	f.service.Policy.PortMin = port
	f.service.Policy.PortMax = port
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", HTTPListen: "127.0.0.1:0", PublicIP: "127.0.0.1", Authenticate: f.store.DeviceIdentity, AuthorizePublic: f.store.AuthorizePublic})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	f.service.Engine = backend
	worker, err := reconcile.Start(ctx, f.store, backend)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	f.service.Notify = worker.Wake
	device, code := f.device(f.a, "转发设备")
	token := f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": code}, 200)["device_token"].(string)
	viewer, viewerCode := f.device(f.b, "访问设备")
	viewerToken := f.expect(http.DefaultClient, "POST", "/devices/enroll", map[string]string{"code": viewerCode}, 200)["device_token"].(string)
	go agent.Run(ctx, agent.Config{Bridge: backend.AgentAddress(), Token: token, RetryInterval: 20 * time.Millisecond})
	target := echoTarget(t)
	in := input(device, port)
	in["target"] = target.Addr().String()
	id := f.expect(f.a, "POST", "/tunnels", in, 201)["id"].(string)
	// 同一设备的 HTTP 入口必须执行相同白名单，代理身份头不能替代底层来源地址。
	webTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "白名单网页") }))
	defer webTarget.Close()
	web := f.expect(f.a, "POST", "/tunnels", map[string]any{"device_id": device, "name": "授权网页", "protocol": "http", "target": strings.TrimPrefix(webTarget.URL, "http://"), "subdomain": "acl", "enabled": true}, 201)
	webID := web["id"].(string)
	visitWeb := func(want int) {
		t.Helper()
		req, _ := http.NewRequest("GET", "http://"+backend.HTTPAddress(), nil)
		req.Host = web["public_endpoint"].(string)
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		req.Header.Set("X-ORYUMO-Account", strings.Repeat("a", 64))
		res, e := (&http.Client{Timeout: 3 * time.Second}).Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("HTTP 白名单期望 %d，实际 %d", want, res.StatusCode)
		}
		if want == 200 {
			data, _ := io.ReadAll(res.Body)
			if string(data) != "白名单网页" {
				t.Fatal("HTTP 未到达真实目标")
			}
		}
	}
	running := func() {
		waitFor(t, "白名单路由生效", func() bool {
			r := f.expect(f.a, "GET", "/tunnels/"+id, nil, 200)
			w := f.expect(f.a, "GET", "/tunnels/"+webID, nil, 200)
			return r["state"] == "running" && r["version"] == r["applied_version"] && w["state"] == "running" && w["version"] == w["applied_version"]
		})
	}
	running()
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	denied := func() {
		t.Helper()
		c, e := net.DialTimeout("tcp", address, time.Second)
		if e != nil {
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(time.Second))
		c.Write([]byte("deny"))
		if _, e = io.ReadFull(c, make([]byte, 4)); e == nil {
			t.Fatal("未授权公网端口仍可转发")
		}
	}
	denied()
	visitWeb(404)
	login := func(name string) *desktopnet.Client {
		c, e := desktopnet.New(desktopnet.Profile{Server: f.server.URL, Bridge: backend.AgentAddress(), InsecureLoopback: true})
		if e != nil {
			t.Fatal(e)
		}
		body, _ := json.Marshal(map[string]string{"username": name, "password": f.password})
		res, e := desktopnet.Call(c.HTTP, c.Profile, desktopnet.Proof{}, "POST", "/auth/login", string(body), "")
		var identity struct{ User domain.User }
		if e != nil || res.Status != 200 || json.Unmarshal([]byte(res.Body), &identity) != nil {
			t.Fatal("桌面登录失败", e)
		}
		c.Account = identity.User.ID
		return c
	}
	client := login("bravo")
	if c, e := client.AccessStream(ctx, id); e == nil {
		c.Close()
		t.Fatal("未授权账号建立流")
	}
	owner := f.expect(f.a, "GET", "/session", nil, 200)["user"].(map[string]any)["id"].(string)
	version := int64(1)
	set := func(rules []domain.AccessRule) {
		t.Helper()
		generation := f.store.RuntimeGeneration()
		if e := f.store.SetDeviceAccess(ctx, owner, device, domain.DeviceAccess{Version: version, Rules: rules}, backend.StopTunnel); e != nil {
			t.Fatal(e)
		}
		version++
		if f.store.ApplySnapshot(generation, func() {}) {
			t.Fatal("白名单修改后旧运行快照仍有效")
		}
		worker.Wake()
		running()
	}
	set([]domain.AccessRule{{Kind: "account", Value: client.Account}, {Kind: "device", Value: viewer}})
	echo := func(c net.Conn) {
		t.Helper()
		c.SetDeadline(time.Now().Add(3 * time.Second))
		payload := []byte("授权回传")
		if _, e := c.Write(payload); e != nil {
			t.Fatal(e)
		}
		data := make([]byte, len(payload))
		if _, e := io.ReadFull(c, data); e != nil || !bytes.Equal(payload, data) {
			t.Fatal("认证流没有真实回传", e)
		}
		c.SetDeadline(time.Time{})
	}
	accountStream, err := client.AccessStream(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer accountStream.Close()
	echo(accountStream)
	deviceStream, err := desktopnet.DeviceAccessStream(ctx, client.Profile, viewerToken, id)
	if err != nil {
		t.Fatal(err)
	}
	defer deviceStream.Close()
	echo(deviceStream)
	denied()
	set(nil)
	for _, c := range []net.Conn{accountStream, deviceStream} {
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, e := c.Read(make([]byte, 1))
		if e == nil {
			t.Fatal("撤权后旧连接仍有效")
		}
		if n, ok := e.(net.Error); ok && n.Timeout() {
			t.Fatal("撤权未及时断流")
		}
	}
	if c, e := desktopnet.DeviceAccessStream(ctx, client.Profile, viewerToken, id); e == nil {
		c.Close()
		t.Fatal("撤权后仍能新建流")
	}
	set([]domain.AccessRule{{Kind: "ip", Value: "127.0.0.1/32"}})
	assertEcho(t, address)
	visitWeb(200)
	set(nil)
	visitWeb(404)
}
