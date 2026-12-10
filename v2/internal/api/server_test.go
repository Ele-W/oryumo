package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// fixture 使用真实临时数据库与真实 HTTP 会话，验证整条授权路径而非单独模拟处理器。
type fixture struct {
	t        *testing.T
	server   *httptest.Server
	a, b     *http.Client
	store    *repository.Store
	password string
	service  *application.Service
}

// newFixture 每次创建两个独立账户，不加载仓库中的真实旧数据。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	store, err := repository.Open(filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	service, err := application.New(store, domain.Policy{PublicHost: "edge.example.com", DomainSuffix: "example.com", PortMin: 20000, PortMax: 20010, DeviceLimit: 3, TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(nil)
	handler, err := New(service, Config{Origin: "http://" + srv.Listener.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = handler
	srv.Start()
	f := &fixture{t: t, server: srv, store: store, service: service, password: "Integration-password-123"}
	for _, name := range []string{"alice", "bravo"} {
		if _, err = store.CreateUser(context.Background(), name, f.password); err != nil {
			t.Fatal(err)
		}
	}
	jarA, _ := cookiejar.New(nil)
	jarB, _ := cookiejar.New(nil)
	f.a = &http.Client{Jar: jarA}
	f.b = &http.Client{Jar: jarB}
	t.Cleanup(func() { srv.Close(); store.Close() })
	return f
}

// call 自动携带对应浏览器的 CSRF Cookie，并返回响应供状态、Cookie 与正文断言。
func (f *fixture) call(client *http.Client, method, path string, body any, csrf bool) (int, map[string]any) {
	f.t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			f.t.Fatal(err)
		}
		reader = bytes.NewReader(b)
	}
	r, err := http.NewRequest(method, f.server.URL+"/api/v2"+path, reader)
	if err != nil {
		f.t.Fatal(err)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if csrf && client.Jar != nil {
		for _, cookie := range client.Jar.Cookies(r.URL) {
			if cookie.Name == "oryumo_v2_csrf" {
				r.Header.Set("X-CSRF-Token", cookie.Value)
			}
		}
	}
	response, err := client.Do(r)
	if err != nil {
		f.t.Fatal(err)
	}
	defer response.Body.Close()
	data := map[string]any{}
	if response.StatusCode != 204 {
		if err = json.NewDecoder(response.Body).Decode(&data); err != nil {
			f.t.Fatalf("%s %s 无效响应：%v", method, path, err)
		}
	}
	return response.StatusCode, data
}

// expect 在失败时打印有限的业务响应，测试数据不包含真实凭据。
func (f *fixture) expect(client *http.Client, method, path string, body any, want int) map[string]any {
	f.t.Helper()
	status, data := f.call(client, method, path, body, true)
	if status != want {
		f.t.Fatalf("%s %s：期望 %d，实际 %d，响应 %v", method, path, want, status, data)
	}
	return data
}

// login 建立两个互不共享 Cookie 的浏览器会话。
func (f *fixture) login() {
	f.expect(f.a, "POST", "/auth/login", map[string]string{"username": "alice", "password": f.password}, 200)
	f.expect(f.b, "POST", "/auth/login", map[string]string{"username": "bravo", "password": f.password}, 200)
}

// device 返回设备 ID 和首次登记码，便于检查归属和一次性兑换。
func (f *fixture) device(client *http.Client, name string) (string, string) {
	data := f.expect(client, "POST", "/devices", map[string]string{"name": name, "platform": "windows"}, 201)
	return data["device"].(map[string]any)["id"].(string), data["enrollment_code"].(string)
}

// input 为每个测试显式指定已登记归属的设备和端口。
func input(device string, port int) map[string]any {
	return map[string]any{"device_id": device, "name": "测试隧道", "protocol": "tcp", "target": "127.0.0.1:3000", "public_port": port, "subdomain": "", "enabled": true}
}

// TestAccountIsolation 覆盖列表、详情、修改、历史、登记码、撤销及所有者字段注入。
func TestAccountIsolation(t *testing.T) {
	f := newFixture(t)
	f.login()
	device, _ := f.device(f.a, "A 的设备")
	if items := f.expect(f.b, "GET", "/devices", nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatal("B 看到了 A 的设备")
	}
	f.expect(f.b, "POST", "/devices/"+device+"/revoke", nil, 404)
	f.expect(f.b, "POST", "/devices/"+device+"/enrollment", nil, 404)
	f.expect(f.b, "POST", "/tunnels", input(device, 20000), 404)
	created := f.expect(f.a, "POST", "/tunnels", input(device, 20000), 201)
	id := created["id"].(string)
	if created["state"] != "pending_engine" || created["version"] != float64(1) {
		t.Fatal("保存配置被误报为已运行")
	}
	for _, path := range []string{"/tunnels/" + id, "/tunnels/" + id + "/revisions"} {
		f.expect(f.b, "GET", path, nil, 404)
	}
	f.expect(f.b, "PATCH", "/tunnels/"+id, map[string]any{"name": "越权修改", "target": "127.0.0.1:22", "enabled": false, "version": 1}, 404)
	if items := f.expect(f.b, "GET", "/tunnels", nil, 200)["items"].([]any); len(items) != 0 {
		t.Fatal("B 看到了 A 的隧道")
	}
	if items := f.expect(f.b, "GET", "/activity", nil, 200)["items"].([]any); len(items) != 1 {
		t.Fatal("B 的审计范围不正确")
	}
	injected := input(device, 20001)
	injected["owner_user_id"] = "伪造所有者"
	f.expect(f.a, "POST", "/tunnels", injected, 400)
	f.expect(f.a, "POST", "/tunnels", input(device, 80), 400)
	if items := f.expect(f.a, "GET", "/tunnels", nil, 200)["items"].([]any); len(items) != 1 {
		t.Fatal("越权或无效创建产生了副作用")
	}
	// 未实现的资源接口必须拒绝请求，不能回落到无范围的旧版 API。
	f.expect(f.b, "GET", "/admin/users", nil, 403)
	for _, path := range []string{"/tunnels/export", "/logs", "/events"} {
		f.expect(f.b, "GET", path, nil, 404)
	}
}

// TestDeviceConnectionPermissions 验证设备暂停不能越权、重复提交只记一次活动，
// 并覆盖暂停期间换发和兑换密钥后仍需显式恢复的场景。
func TestDeviceConnectionPermissions(t *testing.T) {
	f := newFixture(t)
	f.login()
	id, old := f.device(f.a, "暂停测试")
	base := "/devices/" + id
	pause := map[string]bool{"paused": true}
	resume := map[string]bool{"paused": false}
	f.expect(f.b, "PUT", base+"/connection", pause, 404)
	if status, _ := f.call(f.a, "PUT", base+"/connection", pause, false); status != 403 {
		t.Fatalf("缺少页面授权时应拒绝暂停，实际 %d", status)
	}
	f.expect(f.a, "PUT", base+"/connection", map[string]bool{}, 400)
	f.expect(f.a, "PUT", base+"/connection", pause, 204)
	f.expect(f.a, "PUT", base+"/connection", pause, 204)
	code := f.expect(f.a, "POST", base+"/enrollment", nil, 200)["enrollment_code"].(string)
	bare := &http.Client{}
	f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": old}, 401)
	data := f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": code}, 200)
	if data["device_id"] != id {
		t.Fatal("换发密钥应保留原设备标识")
	}
	device := f.expect(f.a, "GET", "/devices", nil, 200)["items"].([]any)[0].(map[string]any)
	if device["connection_paused"] != true || device["status"] != "registered" || device["online"] != false {
		t.Fatal("换钥或登记覆盖了暂停设置")
	}
	f.expect(f.b, "PUT", base+"/connection", resume, 404)
	f.expect(f.a, "PUT", base+"/connection", resume, 204)
	f.expect(f.a, "PUT", base+"/connection", resume, 204)
	events := f.expect(f.a, "GET", "/activity", nil, 200)["items"].([]any)
	counts := map[string]int{}
	for _, event := range events {
		counts[event.(map[string]any)["action"].(string)]++
	}
	if counts["device.pause"] != 1 || counts["device.resume"] != 1 {
		t.Fatal("重复设置连接许可产生了多余的活动记录")
	}
	f.expect(f.a, "POST", base+"/revoke", nil, 204)
	f.expect(f.a, "PUT", base+"/connection", resume, 409)
	f.expect(f.a, "POST", base+"/enrollment", nil, 409)
}

// TestEnrollmentRevocationAndLogout 覆盖登记码轮换、重放、设备凭据与用户会话分离。
func TestEnrollmentRevocationAndLogout(t *testing.T) {
	f := newFixture(t)
	f.login()
	id, old := f.device(f.a, "电脑")
	renewed := f.expect(f.a, "POST", "/devices/"+id+"/enrollment", nil, 200)["enrollment_code"].(string)
	bare := &http.Client{}
	f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": old}, 401)
	data := f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": renewed}, 200)
	token := data["device_token"].(string)
	f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": renewed}, 401)
	identity := func(want int) {
		t.Helper()
		r, _ := http.NewRequest("GET", f.server.URL+"/api/v2/agent/identity", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		response, err := bare.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("设备凭据状态：期望 %d，实际 %d", want, response.StatusCode)
		}
	}
	identity(200)
	created := f.expect(f.a, "POST", "/tunnels", input(id, 20000), 201)
	f.expect(f.a, "POST", "/auth/logout", nil, 204)
	f.expect(f.a, "GET", "/devices", nil, 401)
	identity(200)
	f.expect(f.a, "POST", "/auth/login", map[string]string{"username": "alice", "password": f.password}, 200)
	f.expect(f.a, "POST", "/devices/"+id+"/revoke", nil, 204)
	identity(401)
	f.expect(f.a, "POST", "/devices/"+id+"/revoke", nil, 204)
	updated := f.expect(f.a, "GET", "/tunnels/"+created["id"].(string), nil, 200)
	if updated["state"] != "device_revoked" || updated["enabled"] != false || updated["version"] != float64(2) {
		t.Fatal("撤销没有同步更新隧道版本")
	}
	deviceB, _ := f.device(f.b, "B 电脑")
	f.expect(f.b, "POST", "/tunnels", input(deviceB, 20000), 409)
}

// TestConcurrentPortAndVersion 使用并发请求验证入口唯一约束与乐观锁。
func TestConcurrentPortAndVersion(t *testing.T) {
	f := newFixture(t)
	f.login()
	a, _ := f.device(f.a, "A 电脑")
	b, _ := f.device(f.b, "B 电脑")
	statuses := make(chan int, 2)
	var wg sync.WaitGroup
	for i, client := range []*http.Client{f.a, f.b} {
		wg.Add(1)
		go func(client *http.Client, id string) {
			defer wg.Done()
			code, _ := f.call(client, "POST", "/tunnels", input(id, 20000), true)
			statuses <- code
		}(client, []string{a, b}[i])
	}
	wg.Wait()
	close(statuses)
	counts := map[int]int{}
	for status := range statuses {
		counts[status]++
	}
	if counts[201] != 1 || counts[409] != 1 {
		t.Fatalf("公开入口并发占用失效：%v", counts)
	}
	created := f.expect(f.a, "POST", "/tunnels", input(a, 20001), 201)
	id := created["id"].(string)
	updates := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			code, _ := f.call(f.a, "PATCH", "/tunnels/"+id, map[string]any{"name": fmt.Sprintf("版本 %d", n), "target": "127.0.0.1:22", "enabled": false, "version": 1}, true)
			updates <- code
		}(i)
	}
	wg.Wait()
	close(updates)
	counts = map[int]int{}
	for code := range updates {
		counts[code]++
	}
	if counts[200] != 1 || counts[409] != 1 {
		t.Fatalf("版本并发检查失效：%v", counts)
	}
	history := f.expect(f.a, "GET", "/tunnels/"+id+"/revisions", nil, 200)["items"].([]any)
	if len(history) != 2 {
		t.Fatal("冲突请求产生了多余配置版本")
	}
}

// TestSessionSecurity 覆盖 CSRF、来源绑定、Cookie 安全属性和登出后旧令牌撤销。
func TestSessionSecurity(t *testing.T) {
	f := newFixture(t)
	f.login()
	// 绑定头只能约束既有身份，不能把当前会话伪装为另一个账户。
	wrongAccount, _ := http.NewRequest("GET", f.server.URL+"/api/v2/session", nil)
	wrongAccount.Header.Set("X-ORYUMO-Account", strings.Repeat("a", 64))
	wrongResponse, wrongErr := f.a.Do(wrongAccount)
	if wrongErr != nil {
		t.Fatal(wrongErr)
	}
	wrongResponse.Body.Close()
	if wrongResponse.StatusCode != 401 {
		t.Fatal("账户绑定头不匹配仍继续返回资源")
	}
	code, _ := f.call(f.a, "POST", "/devices", map[string]string{"name": "无 CSRF", "platform": "linux"}, false)
	if code != 403 {
		t.Fatal("缺少 CSRF 的写入未被阻止")
	}
	r, _ := http.NewRequest("POST", f.server.URL+"/api/v2/auth/login", strings.NewReader(`{"username":"alice","password":"wrong"}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://attacker.example")
	response, err := f.a.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("跨来源登录未被阻止")
	}
	r, _ = http.NewRequest("GET", f.server.URL+"/api/v2/session", nil)
	r.Host = "attacker.example"
	response, err = f.a.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("未校验 Host")
	}
	var old string
	u := f.server.URL + "/api/v2/session"
	r, _ = http.NewRequest("GET", u, nil)
	for _, c := range f.a.Jar.Cookies(r.URL) {
		if c.Name == "oryumo_v2_session" {
			old = c.Value
		}
	}
	f.expect(f.a, "POST", "/auth/logout", nil, 204)
	r, _ = http.NewRequest("GET", u, nil)
	r.AddCookie(&http.Cookie{Name: "oryumo_v2_session", Value: old})
	response, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("已退出的会话令牌仍可使用")
	}
	r, _ = http.NewRequest("POST", f.server.URL+"/api/v2/auth/login", strings.NewReader(fmt.Sprintf(`{"username":"alice","password":%q}`, f.password)))
	r.Header.Set("Content-Type", "application/json")
	response, err = http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	for _, cookie := range response.Cookies() {
		if cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
			t.Fatal("Cookie 隔离属性错误")
		}
		if cookie.Name == "oryumo_v2_session" && !cookie.HttpOnly {
			t.Fatal("会话 Cookie 可被脚本读取")
		}
	}
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("个人响应允许缓存")
	}
}

// TestRateLimit 确认登录失败不会无限触发密码哈希计算。
func TestRateLimit(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 10; i++ {
		f.expect(f.a, "POST", "/auth/login", map[string]string{"username": "missing", "password": "wrong"}, 401)
	}
	f.expect(f.a, "POST", "/auth/login", map[string]string{"username": "alice", "password": f.password}, 429)
}
