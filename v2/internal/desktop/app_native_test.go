//go:build windows || (darwin && cgo)

package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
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

// TestDesktopNativeLifecycle verifies the platform IPC, account boundaries and live transfer.
func TestDesktopNativeLifecycle(t *testing.T) {
	binary := os.Getenv("ORYUMO_DESKTOP_AGENT_TEST_BINARY")
	if runtime.GOOS == "darwin" && binary == "" {
		t.Skip("set ORYUMO_DESKTOP_AGENT_TEST_BINARY in a logged-in macOS session to test Keychain")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, err := repository.Open(filepath.Join(t.TempDir(), "desktop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, name := range []string{"alice", "bravo"} {
		if _, err = store.CreateUser(ctx, name, "Desktop-integration-123"); err != nil {
			t.Fatal(err)
		}
	}
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", HTTPListen: "127.0.0.1:0", AuthorizePublic: store.AuthorizePublic, Authenticate: store.DeviceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	_, httpPort, _ := net.SplitHostPort(backend.HTTPAddress())
	publicHTTP, _ := strconv.Atoi(httpPort)
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", DomainSuffix: "demo.localhost", PortMin: 1024, PortMax: 65535, DeviceLimit: 10, TunnelLimit: 10, HTTPPort: publicHTTP})
	if err != nil {
		t.Fatal(err)
	}
	service.Engine = backend
	worker, err := reconcile.Start(ctx, store, backend)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	service.Notify = worker.Wake
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := api.New(service, api.Config{Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	server.Start()
	defer server.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, "真实桌面数据:%s", r.URL.Path) }))
	defer target.Close()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-desktop")
	managerCtx, stopManager := context.WithCancel(context.Background())
	defer stopManager()
	managerDone := make(chan error, 1)
	launched := false
	var external *os.Process
	launch := func() error {
		if binary != "" {
			if external == nil {
				var err error
				external, err = SpawnAgent(binary, dir)
				return err
			}
			return nil
		}
		if !launched {
			launched = true
			go func() { managerDone <- localagent.Run(managerCtx, dir) }()
		}
		return nil
	}
	defer func() {
		if external != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer stop()
			localagent.Call(cleanup, dir, localagent.Request{Operation: "reset", ConfirmReset: true})
			external.Kill()
		}
	}()
	app := New(dir, launch)
	profile := desktopnet.Profile{Server: origin, Bridge: backend.AgentAddress(), InsecureLoopback: true}
	if res, err := app.Login(profile, "alice", "Desktop-integration-123"); err != nil || res.Status != 200 {
		t.Fatal("桌面登录失败", res.Status, err)
	}
	local, err := app.BindDevice("A 的私有本机名称")
	if err != nil {
		t.Fatal(err)
	}
	id := local.DeviceID
	wait := func(label string, condition func() bool) {
		t.Helper()
		until := time.Now().Add(10 * time.Second)
		for time.Now().Before(until) {
			if condition() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("等待超时：", label)
	}
	wait("真实后台连接", func() bool { s, err := app.Local("status"); return err == nil && s.Connected })
	// 原有生命周期场景显式允许测试来源，继续验证窗口退出不影响授权的公开转发。
	account, _, err := store.PasswordRecord(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetDeviceAccess(ctx, account.ID, id, domain.DeviceAccess{Version: 1, Rules: []domain.AccessRule{{Kind: "ip", Value: "127.0.0.1"}}}, nil); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	targetAddress := strings.TrimPrefix(target.URL, "http://")
	create := func(protocol string, port int, subdomain string) domain.Tunnel {
		t.Helper()
		b, _ := json.Marshal(domain.TunnelInput{DeviceID: id, Name: "桌面" + protocol, Protocol: protocol, Target: targetAddress, PublicPort: port, Subdomain: subdomain, Enabled: true})
		res, err := app.Request("POST", "/tunnels", string(b))
		if err != nil || res.Status != 201 {
			t.Fatal("桌面创建隧道失败", res.Status, err)
		}
		var tunnel domain.Tunnel
		if err = json.Unmarshal([]byte(res.Body), &tunnel); err != nil {
			t.Fatal(err)
		}
		return tunnel
	}
	tcp, httpTunnel := create("tcp", port, ""), create("http", 0, "desktop")
	isRunning := func(id string) bool {
		res, err := app.Request("GET", "/tunnels/"+id, "")
		if err != nil {
			return false
		}
		var tunnel domain.Tunnel
		json.Unmarshal([]byte(res.Body), &tunnel)
		return tunnel.State == "running" && tunnel.AppliedVersion == tunnel.Version
	}
	wait("桌面 TCP 和 HTTP 应用", func() bool { return isRunning(tcp.ID) && isRunning(httpTunnel.ID) })
	visitTCP := func() error {
		client := &http.Client{Timeout: 2 * time.Second}
		r, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/test", port))
		if err != nil {
			return err
		}
		defer r.Body.Close()
		body, _ := io.ReadAll(r.Body)
		if string(body) != "真实桌面数据:/test" {
			return fmt.Errorf("返回数据不匹配")
		}
		return nil
	}
	visitHTTP := func(want int) {
		t.Helper()
		r, _ := http.NewRequest("GET", "http://"+backend.HTTPAddress()+"/http", nil)
		r.Host = httpTunnel.PublicEndpoint
		res, err := (&http.Client{Timeout: 2 * time.Second}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("HTTP 期望 %d，实际 %d", want, res.StatusCode)
		}
	}
	if err = visitTCP(); err != nil {
		t.Fatal(err)
	}
	visitHTTP(200)
	// 窗口关闭只销毁内存会话，后台服务和实际转发继续运行。
	app.ShutdownWindow()
	if res, _ := app.Request("GET", "/session", ""); res.Status != 401 {
		t.Fatal("窗口退出后保留了网页登录权限")
	}
	// 旧版账号登记的设备退出登录后，仍以本设备凭据发布，不借用原账号会话。
	workspace, workspaceErr := app.GetTunnelWorkspace("")
	if workspaceErr != nil || workspace.DeviceID != id || !workspace.Management {
		t.Fatal("旧绑定退出登录后无法读取本设备工作台", workspaceErr)
	}
	draft, _ := json.Marshal(localDraft{TunnelInput: domain.TunnelInput{DeviceID: id, Name: "旧绑定免登录发布", Protocol: "tcp", Target: targetAddress, Enabled: true, Private: false}})
	if err = app.saveDraft(bridgeRequest{Method: "POST", Body: draft}); err != nil {
		t.Fatal(err)
	}
	draftDB, err := app.draftStore(false)
	if err != nil {
		t.Fatal(err)
	}
	localDrafts, err := readDrafts(draftDB)
	draftDB.Close()
	if err != nil || len(localDrafts) != 1 {
		t.Fatal("没有保存本机草稿", err)
	}
	edited := localDrafts[0]
	edited.Name = "编辑后发布"
	edited.Private = true
	editedBody, _ := json.Marshal(edited)
	if err = app.publishDraft(localDrafts[0].RequestID, editedBody); err != nil {
		t.Fatal("旧绑定的立即发布失败", err)
	}
	workspace, err = app.GetTunnelWorkspace("")
	if err != nil {
		t.Fatal(err)
	}
	var publishedID string
	for _, item := range workspace.Items {
		if item.Name == "编辑后发布" && item.DeviceID == id && item.Private {
			publishedID = item.ID
		}
	}
	if publishedID == "" {
		t.Fatal("立即发布未创建真实隧道")
	}
	if reply, e := app.deviceRequest("", "DELETE", "/agent/tunnels/"+publishedID, `{"version":1}`); e != nil || reply.Status != 204 {
		t.Fatal("本设备资源清理失败", e)
	}
	if reply, e := app.Request("GET", "/devices", ""); e != nil || reply.Status != 401 {
		t.Fatal("设备发布意外取得账号权限")
	}
	if err = visitTCP(); err != nil {
		t.Fatal("窗口退出导致 TCP 断开", err)
	}
	visitHTTP(200)
	second := New(dir, launch)
	app = second
	boot, _ := json.Marshal(second.Boot())
	if strings.Contains(string(boot), id) || strings.Contains(string(boot), "A 的私有") {
		t.Fatal("未登录的启动快照暴露本机私有资源")
	}
	if res, err := second.Login(profile, "bravo", "Desktop-integration-123"); err != nil || res.Status != 200 {
		t.Fatal("B 登录失败", err)
	}
	for _, op := range []string{"status", "pause", "start", "detach"} {
		s, err := second.Local(op)
		if err != nil || !s.DifferentAccount || s.DeviceID != "" || len(s.Logs) != 0 {
			t.Fatal("B 可读取或控制 A 的资源", op, err)
		}
	}
	if _, err = second.BindDevice("B 试图接管"); err == nil {
		t.Fatal("B 重新绑定覆盖 A")
	}
	if err = visitTCP(); err != nil {
		t.Fatal("B 的操作中断了 A", err)
	}
	visitHTTP(200)
	if err = second.Logout(); err != nil {
		t.Fatal(err)
	}
	if res, err := second.Login(profile, "alice", "Desktop-integration-123"); err != nil || res.Status != 200 {
		t.Fatal("A 重新登录失败", err)
	}
	if _, err = second.Local("pause"); err != nil {
		t.Fatal(err)
	}
	wait("本机暂停回收入口", func() bool {
		res, err := app.Request("GET", "/tunnels/"+tcp.ID, "")
		if err != nil {
			return false
		}
		var snapshot domain.Tunnel
		json.Unmarshal([]byte(res.Body), &snapshot)
		return snapshot.State == "waiting_device" && visitTCP() != nil
	})
	visitHTTP(404)
	// 旧版账号登记同样使用受限本机刷新恢复，不能要求用户重新登记或输入账号密码。
	sources, err := second.localSources(true)
	if err != nil || len(sources) != 1 || !sources[0].Workspace.Connected || sources[0].Error != "" {
		t.Fatal("旧账号绑定无法通过刷新恢复连接", err)
	}
	wait("重新连接恢复 TCP/HTTP", func() bool { return isRunning(tcp.ID) && isRunning(httpTunnel.ID) })
	if err = visitTCP(); err != nil {
		t.Fatal(err)
	}
	visitHTTP(200)
	if err = second.ResetLocal(false); err == nil {
		t.Fatal("未确认就重置本机")
	}
	if _, err = second.Local("detach"); err != nil {
		t.Fatal(err)
	}
	wait("正常解除断开隧道", func() bool { return visitTCP() != nil })
	visitHTTP(404)
	if s, err := second.Local("status"); err != nil || s.Bound {
		t.Fatal("解除后仍保留本机绑定", err)
	}
	if _, err = second.Local("shutdown"); err != nil {
		t.Fatal(err)
	}
	if external != nil {
		finished := make(chan error, 1)
		go func() { _, err := external.Wait(); finished <- err }()
		select {
		case err = <-finished:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("独立 Agent 进程停止后未退出")
		}
	} else {
		select {
		case err = <-managerDone:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("停止后台后 IPC 服务仍残留")
		}
	}
}
