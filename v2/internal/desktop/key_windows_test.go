//go:build windows

package desktop

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// TestKeyClientLifecycle 验证 HTTP/HTTPS 管理入口均能使用密钥接入，并通过真实反向通道转发。
func TestKeyClientLifecycle(t *testing.T) {
	for _, mode := range []struct {
		name             string
		secureManagement bool
		secureAgent      bool
	}{
		{name: "本机HTTP明文Agent"},
		{name: "HTTP加密Agent", secureAgent: true},
		{name: "HTTPS加密Agent", secureManagement: true, secureAgent: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			runKeyClientLifecycle(t, mode.secureManagement, mode.secureAgent)
		})
	}
}

// runKeyClientLifecycle 共用生命周期断言，让管理协议变化接受同一套登记、转发、恢复和撤销检查。
func runKeyClientLifecycle(t *testing.T, secureManagement, secureAgent bool) {
	t.Helper()
	// 测试证书仅在内存使用，HTTP 管理入口也保留私有 CA，验证 Agent TLS 的独立性。
	var agentTLS *tls.Config
	var certificate string
	if secureAgent {
		fixture := httptest.NewTLSServer(nil)
		agentTLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: fixture.TLS.Certificates}
		certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw}))
		fixture.Close()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := repository.Open(filepath.Join(t.TempDir(), "key-client.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	user, err := store.CreateUser(ctx, "key-owner", "Server-admin-password-123")
	if err != nil {
		t.Fatal(err)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", DomainSuffix: "example.test", PortMin: port, PortMax: port, DeviceLimit: 10, TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", HTTPListen: "127.0.0.1:0", TLS: agentTLS, AuthorizePublic: store.AuthorizePublic, Authenticate: store.DeviceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	worker, err := reconcile.Start(ctx, store, backend)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	service.Engine, service.Notify = backend, worker.Wake
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	if secureManagement {
		origin = "https://" + server.Listener.Addr().String()
	}
	handler, err := api.New(service, api.Config{Origin: origin, SecureCookie: secureManagement})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	if secureManagement {
		server.TLS = agentTLS.Clone()
		server.StartTLS()
	} else {
		server.Start()
	}
	defer server.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "key-client-real-target") }))
	defer target.Close()
	device, code, err := service.CreateDevice(ctx, user.ID, "仅密钥客户端", "windows")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetDeviceAccess(ctx, user.ID, device.ID, domain.DeviceAccess{Version: 1, Rules: []domain.AccessRule{{Kind: "ip", Value: "127.0.0.1"}}}, nil); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "OryumoConnect-key-test")
	background, stop := context.WithCancel(context.Background())
	defer stop()
	started := false
	launch := func() error {
		if !started {
			started = true
			go localagent.Run(background, dir)
		}
		return nil
	}
	app := New(dir, launch)
	profile := desktopnet.Profile{Server: origin, Bridge: backend.AgentAddress(), CA: certificate, InsecureLoopback: !secureAgent}
	if _, err = app.ConnectWithKey(profile, "错误密钥"); err == nil {
		t.Fatal("无效密钥未拒绝")
	}
	state, err := app.ConnectWithKey(profile, code)
	if err != nil || !state.Bound || state.DeviceID != device.ID {
		t.Fatal("密钥接入失败", state, err)
	}
	// 账户管理入口始终没有会话，持有设备密钥不能读取账户或创建其他设备。
	if response, err := app.Request("GET", "/devices", ""); err != nil || response.Status != 401 {
		t.Fatal("设备密钥意外获得账户权限")
	}
	wait := func(label string, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if condition() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("等待超时：", label)
	}
	wait("真实连接建立", func() bool { status, err := app.DeviceAction("status", false); return err == nil && status.Connected })
	// 模拟关闭并重开窗口，新的桌面实例通过本机受限管道恢复状态，无需密码或原始密钥。
	app.ShutdownWindow()
	reopened := New(dir, launch)
	defer reopened.ShutdownWindow()
	if status, err := reopened.DeviceAction("status", false); err != nil || !status.Connected {
		t.Fatal("重新打开窗口需要重新登录", err)
	}
	// 免账号公开草稿经过真实本机 IPC 自动发布；删除同样使用设备身份且不能取得账号会话。
	draftBody, _ := json.Marshal(localDraft{TunnelInput: domain.TunnelInput{DeviceID: device.ID, Name: "免登录自动发布", Protocol: "tcp", Target: strings.TrimPrefix(target.URL, "http://"), Enabled: true}})
	if err = reopened.saveDraft(bridgeRequest{Method: "POST", Body: draftBody}); err != nil {
		t.Fatal(err)
	}
	if pending, e := reopened.workspaceDrafts(false, false); e != nil || len(pending) != 0 {
		t.Fatal("已接入设备的公开草稿没有发布", pending, e)
	}
	published, e := reopened.GetTunnelWorkspace("")
	if e != nil || len(published.Items) != 1 {
		t.Fatal("发布后没有真实资源", e)
	}
	publishedID := published.Items[0].ID
	if reply, e := reopened.deviceRequest("", "DELETE", "/agent/tunnels/"+publishedID, `{"version":1}`); e != nil || reply.Status != 204 {
		t.Fatal("免登录删除失败", reply.Status, e)
	}
	if reply, e := reopened.Request("GET", "/devices", ""); e != nil || reply.Status != 401 {
		t.Fatal("设备管理意外建立账号会话")
	}
	for _, protocol := range []string{"tcp", "http"} {
		input := domain.TunnelInput{DeviceID: device.ID, Name: "密钥客户端" + protocol, Protocol: protocol, Target: strings.TrimPrefix(target.URL, "http://"), Enabled: true}
		if protocol == "tcp" {
			input.PublicPort = port
		} else {
			input.Subdomain = "key-check"
		}
		tunnel, err := service.CreateTunnel(ctx, user.ID, input)
		if err != nil {
			t.Fatal(err)
		}
		wait(protocol+"真实应用", func() bool {
			value, err := store.Tunnel(ctx, user.ID, tunnel.ID)
			return err == nil && value.State == "running" && value.AppliedVersion == value.Version
		})
		url := "http://" + tunnel.PublicEndpoint
		if protocol == "http" {
			url = "http://" + backend.HTTPAddress()
		}
		request, _ := http.NewRequest("GET", url, nil)
		if protocol == "http" {
			request.Host = tunnel.PublicEndpoint
		}
		response, err := (&http.Client{Timeout: time.Second}).Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(body) != "key-client-real-target" {
			t.Fatal("密钥客户端未返回真实目标数据")
		}
		// 新功能走真实后台管道和受设备身份保护的 API，不使用前端伪造的隧道列表。
		workspace, err := reopened.GetTunnelWorkspace("")
		if err != nil || workspace.DeviceID != device.ID || len(workspace.Items) == 0 {
			t.Fatal("真实工作台读取失败", err)
		}
		var launched ConnectionTarget
		ConfigureConnectionLauncher(reopened, func(target ConnectionTarget) error { launched = target; return nil })
		if err := reopened.OpenTunnel("", tunnel.ID, "web"); err != nil || launched.Kind != "web" || launched.Address == "" {
			t.Fatal("快捷入口未生成真实隧道地址", err)
		}
		// 此请求穿过本用户回环入口、命名管道认证流、服务器与真实目标，不依赖公网 IP 白名单。
		// 浏览器会把随机 .localhost 来源解析到回环；Go 测试显式拨回环并保留相同 Host。
		webHost := strings.TrimPrefix(launched.Address, "http://")
		_, webPort, _ := net.SplitHostPort(webHost)
		webRequest, _ := http.NewRequest("GET", "http://127.0.0.1:"+webPort, nil)
		webRequest.Host = webHost
		response, e := (&http.Client{Timeout: 5 * time.Second}).Do(webRequest)
		if e != nil {
			t.Fatal("设备认证快捷入口不可访问", e)
		}
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if string(data) != "key-client-real-target" {
			t.Fatal("设备认证流未转发真实目标")
		}
		if err := reopened.OpenTunnel("", strings.Repeat("f", 64), "ssh"); err == nil {
			t.Fatal("允许打开不属于当前设备的隧道")
		}
		report, err := reopened.RunDiagnostics("", tunnel.ID)
		if err != nil || len(report.Items) != 5 {
			t.Fatal("真实诊断未完成", err)
		}
		for _, check := range report.Items {
			if check.Status == "failed" {
				t.Fatal("可用环境诊断失败", check.Title, check.Message)
			}
		}
		if report.Items[4].TunnelID != tunnel.ID || report.Items[4].Status != "passed" {
			t.Fatal("目标端口未进行真实检查")
		}
	}
	if state, err = reopened.DeviceAction("pause", false); err != nil || state.Running || state.Connected {
		t.Fatal("暂停未生效", err)
	}
	wait("设备实际离线", func() bool { return !backend.Online(device.ID) })
	workspace, err := reopened.GetTunnelWorkspace("")
	if err != nil || len(workspace.Items) != 2 {
		t.Fatal("暂停后无法读取只读工作台", err)
	}
	if err := reopened.OpenTunnel("", workspace.Items[0].ID, "web"); err == nil {
		t.Fatal("暂停设备仍能执行快捷连接")
	}
	if _, err = reopened.DeviceAction("start", false); err != nil {
		t.Fatal(err)
	}
	wait("恢复实际连接", func() bool {
		status, err := reopened.DeviceAction("status", false)
		return err == nil && status.Connected
	})
	cipher, err := os.ReadFile(filepath.Join(dir, "device-binding.bin"))
	if err != nil || bytes.Contains(cipher, []byte(code)) || bytes.Contains(cipher, []byte("Server-admin-password")) {
		t.Fatal("密钥或管理口令泄露到本机文件")
	}
	// 关闭真实目标后，诊断必须发现端口不可达，不能继续复用先前的成功结果。
	target.Close()
	report, err := reopened.RunDiagnostics("", "")
	if err != nil {
		t.Fatal(err)
	}
	failedTargets := 0
	for _, check := range report.Items {
		if check.TunnelID != "" && check.Status == "failed" {
			failedTargets++
		}
	}
	if failedTargets != 2 {
		t.Fatal("关闭目标服务后未发现两条隧道目标故障")
	}
	// 服务端撤销后，后台应停止认证重试并让界面显示连接失效。
	if err = service.RevokeDevice(ctx, user.ID, device.ID); err != nil {
		t.Fatal(err)
	}
	wait("已撤销密钥停止连接", func() bool {
		status, err := reopened.DeviceAction("status", false)
		return err == nil && !status.Running && !status.Connected && status.Error != ""
	})
	if _, err := reopened.GetTunnelWorkspace(""); err == nil {
		t.Fatal("已撤销设备仍能读取工作台")
	}
	// 设备身份失效后仍须保留可解码的本机上下文，不能把空共享清单写为 null。
	sources, sourceErr := reopened.localSources()
	if sourceErr != nil || len(sources) != 1 || sources[0].Error == "" || sources[0].Workspace.DeviceID != device.ID || sources[0].Catalog.Devices == nil || sources[0].Catalog.Items == nil {
		t.Fatal("失效设备的离线来源无法安全展示", sourceErr)
	}
	if _, err = reopened.DeviceAction("forget", false); err == nil {
		t.Fatal("未确认就移除了身份")
	}
	if state, err = reopened.DeviceAction("forget", true); err != nil || state.Bound {
		t.Fatal("移除本机身份失败", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "device-binding.bin")); !os.IsNotExist(err) {
		t.Fatal("密文身份未移除")
	}
	if _, err = reopened.ConnectWithKey(profile, code); err == nil {
		t.Fatal("已消费的密钥仍能再次接入")
	}
}
