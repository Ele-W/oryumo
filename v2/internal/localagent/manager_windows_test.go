//go:build windows

package localagent

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// TestManagerAccountBoundary 使用真实数据库与服务器会话，校验同一 OS 用户下的 A/B 账户边界。
func TestManagerAccountBoundary(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := repository.Open(filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", PortMin: 20000, PortMax: 20099, DeviceLimit: 10, TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := api.New(service, api.Config{Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	server.Start()
	defer server.Close()
	profile := desktopnet.Profile{Server: origin, Bridge: "127.0.0.1:1", InsecureLoopback: true}
	makeClient := func(name string) *desktopnet.Client {
		t.Helper()
		if _, err := store.CreateUser(ctx, name, "Desktop-test-password-123"); err != nil {
			t.Fatal(err)
		}
		client, err := desktopnet.New(profile)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.HTTP.CloseIdleConnections)
		payload, _ := json.Marshal(map[string]string{"username": name, "password": "Desktop-test-password-123"})
		res, err := desktopnet.Call(client.HTTP, profile, desktopnet.Proof{}, "POST", "/auth/login", string(payload), "")
		if err != nil || res.Status != 200 {
			t.Fatal("登录失败", res.Status, err)
		}
		res, err = desktopnet.Call(client.HTTP, profile, client.SessionProof(), "GET", "/session", "", "")
		if err != nil {
			t.Fatal(err)
		}
		var session struct {
			User domain.User `json:"user"`
		}
		if json.Unmarshal([]byte(res.Body), &session) != nil {
			t.Fatal("会话无效")
		}
		client.Account = session.User.ID
		return client
	}
	a, b := makeClient("alice"), makeClient("bravo")
	device := func(c *desktopnet.Client) (string, string) {
		t.Helper()
		res, err := c.Request("POST", "/devices", `{"name":"本机设备","platform":"windows"}`)
		if err != nil || res.Status != 201 {
			t.Fatal("创建设备失败", err)
		}
		var created struct {
			Device domain.Device `json:"device"`
			Code   string        `json:"enrollment_code"`
		}
		if json.Unmarshal([]byte(res.Body), &created) != nil {
			t.Fatal("设备响应无效")
		}
		return created.Device.ID, created.Code
	}
	id, code := device(a)
	dir := filepath.Join(t.TempDir(), "OryumoConnect-test")
	m, err := NewManager(ctx, dir, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer m.stop()
	res := m.Handle(Request{Operation: "bind", Profile: profile, Proof: a.SessionProof(), EnrollmentCode: code})
	if res.Error != "" || !res.Status.Bound || res.Status.DeviceID != id {
		t.Fatal("绑定失败", res.Error)
	}
	// 磁盘密文不能包含设备令牌、网页登录 Cookie 或密码。
	cipher, err := os.ReadFile(filepath.Join(dir, "device-binding.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(cipher, []byte(m.bound.Token)) || bytes.Contains(cipher, []byte(a.SessionProof().Cookie)) || bytes.Contains(cipher, []byte("Desktop-test-password")) {
		t.Fatal("本机凭据明文写盘")
	}
	plain, err := unprotect(cipher)
	if err != nil || !bytes.Contains(plain, []byte(a.Account)) {
		t.Fatal("DPAPI 凭据不能恢复")
	}
	presence := m.Handle(Request{Operation: "presence"})
	data, _ := json.Marshal(presence)
	if strings.Contains(string(data), id) || strings.Contains(string(data), a.Account) || len(presence.Status.Logs) != 0 {
		t.Fatal("公开存在性检查泄露资源")
	}
	for _, op := range []string{"status", "start", "pause", "detach", "shutdown"} {
		other := m.Handle(Request{Operation: op, Profile: profile, Proof: b.SessionProof()})
		if !other.Status.DifferentAccount || other.Status.DeviceID != "" || len(other.Status.Logs) != 0 || other.Status.Running {
			t.Fatalf("%s 跨账户泄露或控制资源", op)
		}
	}
	// 攻击者来源即使能返回相同账户 ID，也不能替换已有绑定的验证服务器。
	var hits atomic.Int32
	attacker := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer attacker.Close()
	wrongProfile := profile
	wrongProfile.Server = attacker.URL
	other := m.Handle(Request{Operation: "status", Profile: wrongProfile, Proof: a.SessionProof()})
	if !other.Status.DifferentAccount || hits.Load() != 0 {
		t.Fatal("已有绑定信任了调用者指定的服务器")
	}
	invalid := m.Handle(Request{Operation: "status", Profile: profile})
	if invalid.Error == "" || invalid.Status.DeviceID != "" {
		t.Fatal("无会话证明仍读取了本机状态")
	}
	// 注销不撤销设备凭据，但注销后的旧证明不能读取本机资源。
	oldProof := a.SessionProof()
	if res, err := a.Request("POST", "/auth/logout", ""); err != nil || res.Status != 204 {
		t.Fatal("注销失败", err)
	}
	if m.Handle(Request{Operation: "status", Profile: profile, Proof: oldProof}).Error == "" {
		t.Fatal("注销后的会话仍可读取后台")
	}
	if m.Handle(Request{Operation: "reset"}).Error == "" {
		t.Fatal("未确认就执行了本地重置")
	}
	if reset := m.Handle(Request{Operation: "reset", ConfirmReset: true}); reset.Error != "" {
		t.Fatal(reset.Error)
	}
	if _, err = os.Stat(filepath.Join(dir, "device-binding.bin")); !os.IsNotExist(err) {
		t.Fatal("重置未删除密文凭据")
	}
	d, err := store.Devices(ctx, a.Account)
	if err != nil || len(d) != 1 || d[0].Status != "registered" {
		t.Fatal("本地重置错误撤销或转移了远程记录")
	}
	// 拿另一账户的登记码不能在本机把其设备标为当前账户。
	_, otherCode := device(b)
	loginPayload, _ := json.Marshal(map[string]string{"username": "alice", "password": "Desktop-test-password-123"})
	if res, err := desktopnet.Call(a.HTTP, profile, desktopnet.Proof{}, "POST", "/auth/login", string(loginPayload), ""); err != nil || res.Status != 200 {
		t.Fatal("A 重新登录失败", err)
	}
	if wrong := m.Handle(Request{Operation: "bind", Profile: profile, Proof: a.SessionProof(), EnrollmentCode: otherCode}); wrong.Error == "" {
		t.Fatal("A 使用 B 的登记码错误绑定了设备")
	}
	if m.bound != nil {
		t.Fatal("错误归属的登记在本机留下了绑定")
	}
	_, goodCode := device(b)
	if correct := m.Handle(Request{Operation: "bind", Profile: profile, Proof: b.SessionProof(), EnrollmentCode: goodCode}); correct.Error != "" {
		t.Fatal("B 重新登记失败", correct.Error)
	}
}

// TestCorruptBindingRecovery 保证密文损坏后仍可明确重置，不能静默覆盖原有绑定。
func TestCorruptBindingRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OryumoConnect-corrupt")
	if err := secureDirectory(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "device-binding.bin"), []byte("损坏的密文"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, err := NewManager(ctx, dir, cancel)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Handle(Request{Operation: "presence"}).Status.Bound {
		t.Fatal("损坏绑定被静默当作未绑定")
	}
	if res := m.Handle(Request{Operation: "reset", ConfirmReset: true}); res.Error != "" {
		t.Fatal("明确重置不能恢复", res.Error)
	}
	if m.Handle(Request{Operation: "presence"}).Status.Bound {
		t.Fatal("重置后仍有损坏绑定")
	}
}
