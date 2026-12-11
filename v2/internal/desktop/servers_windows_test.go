//go:build windows

package desktop

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// keyServerFixture 建立真实的独立数据库、管理 API 和反向引擎，两台服务器共用 IP 但端口不同。
func keyServerFixture(t *testing.T) (desktopnet.Profile, string, string, *engine.Reverse) {
	t.Helper()
	ctx := context.Background()
	store, err := repository.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	user, err := store.CreateUser(ctx, "server-owner", "Server-password-test-123")
	if err != nil {
		t.Fatal(err)
	}
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", PortMin: 20000, PortMax: 20020, DeviceLimit: 10, TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", Authenticate: store.DeviceIdentity})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { backend.Close() })
	// 工作台的在线回执必须读取同一个真实引擎，才能验证刷新是否完成两端确认。
	service.Engine = backend
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := api.New(service, api.Config{Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	server.Start()
	t.Cleanup(server.Close)
	device, code, err := service.CreateDevice(ctx, user.ID, "密钥设备", "windows")
	if err != nil {
		t.Fatal(err)
	}
	return desktopnet.Profile{Server: origin, Bridge: backend.AgentAddress(), InsecureLoopback: true}, code, device.ID, backend
}

// TestSimultaneousServers 验证同时在线、同 IP 不同端口隔离、单台暂停移除和窗口重开。
func TestSimultaneousServers(t *testing.T) {
	profileA, codeA, deviceA, backendA := keyServerFixture(t)
	profileB, codeB, deviceB, backendB := keyServerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mutex sync.Mutex
	started := map[string]bool{}
	launches := 0
	launch := func(dir string) error {
		mutex.Lock()
		defer mutex.Unlock()
		launches++
		if !started[dir] {
			started[dir] = true
			go localagent.Run(ctx, dir)
		}
		return nil
	}
	dir := filepath.Join(t.TempDir(), "OryumoConnect-multiple")
	hub := New(dir, nil)
	ConfigureServerLauncher(hub, launch)
	a, err := hub.AddServer("服务器 A", profileA, codeA)
	if err != nil || a.Error != "" || !a.Status.Bound {
		t.Fatal("服务器 A 接入失败", err, a.Error)
	}
	b, err := hub.AddServer("服务器 B", profileB, codeB)
	if err != nil || b.Error != "" || !b.Status.Bound {
		t.Fatal("服务器 B 接入失败", err, b.Error)
	}
	if a.ID == b.ID {
		t.Fatal("不同服务器共用了配置标识")
	}
	if _, err = hub.AddServer("重复 A", profileA, codeB); err == nil {
		t.Fatal("重复服务器配置未拒绝")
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
	wait("两台服务器同时在线", func() bool { return backendA.Online(deviceA) && backendB.Online(deviceB) })
	// 两个工作台按各自加密身份查询，即使共用 IP，也不能混用另一台服务器的设备。
	workspaceA, err := hub.GetTunnelWorkspace(a.ID)
	if err != nil || workspaceA.DeviceID != deviceA {
		t.Fatal("服务器 A 工作台身份错误", err)
	}
	workspaceB, err := hub.GetTunnelWorkspace(b.ID)
	if err != nil || workspaceB.DeviceID != deviceB || workspaceA.DeviceID == workspaceB.DeviceID {
		t.Fatal("多服务器工作台身份串用", err)
	}
	states, err := hub.ListServers()
	if err != nil || len(states) != 2 || !states[0].Status.Connected || !states[1].Status.Connected {
		t.Fatal("多服务器状态未汇总", err)
	}
	if _, err = hub.ServerAction(a.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	wait("仅 A 离线", func() bool { return !backendA.Online(deviceA) && backendB.Online(deviceB) })
	// 升级快照必须只标记已暂停的 A，不能把仍在线的 B 变成暂停，也不触发额外断线。
	clearPaused, pauseErr := desktopipc.PreservePaused(dir)
	if pauseErr != nil {
		t.Fatal(pauseErr)
	}
	dirA, _ := hub.serverDirectory(a.ID)
	dirB, _ := hub.serverDirectory(b.ID)
	if _, err = os.Stat(filepath.Join(dirA, localagent.UpgradePauseFile)); err != nil {
		t.Fatal("暂停项未记录", err)
	}
	if _, err = os.Stat(filepath.Join(dirB, localagent.UpgradePauseFile)); !os.IsNotExist(err) {
		t.Fatal("升级快照误标记了在线连接")
	}
	clearPaused()
	if _, err = hub.ServerAction(a.ID, "start"); err != nil {
		t.Fatal(err)
	}
	wait("A 恢复且 B 保持在线", func() bool { return backendA.Online(deviceA) && backendB.Online(deviceB) })
	if err = hub.RemoveServer(a.ID, false); err == nil {
		t.Fatal("未确认就移除服务器")
	}
	if err = hub.RemoveServer(a.ID, true); err != nil {
		t.Fatal(err)
	}
	wait("移除 A 不影响 B", func() bool { return !backendA.Online(deviceA) && backendB.Online(deviceB) })
	reopened := New(dir, nil)
	ConfigureServerLauncher(reopened, launch)
	states, err = reopened.ListServers()
	if err != nil || len(states) != 1 || states[0].ID != b.ID || !states[0].Status.Connected {
		t.Fatal("重开窗口未恢复独立连接", err)
	}
	if _, err = reopened.ServerAction("../../other", "pause"); err == nil {
		t.Fatal("接受了非法服务器标识")
	}
	if err = reopened.StopAllServers(false); err == nil {
		t.Fatal("未确认就停止全部后台")
	}
	if err = reopened.StopAllServers(true); err != nil {
		t.Fatal(err)
	}
	wait("全部后台停止", func() bool { return !backendB.Online(deviceB) })
	// 退出后列表轮询不能为了读取状态而把后台再次拉起。
	serverDir, _ := reopened.serverDirectory(b.ID)
	wait("后台管道关闭", func() bool {
		probe, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		_, err := localagent.Call(probe, serverDir, localagent.Request{Operation: "presence"})
		return err != nil
	})
	mutex.Lock()
	before := launches
	mutex.Unlock()
	for range 3 {
		if states, err = reopened.ListServers(); err != nil || len(states) != 1 || states[0].Status.Running {
			t.Fatal("退出后的列表状态无效", err)
		}
	}
	mutex.Lock()
	after := launches
	mutex.Unlock()
	if before != after {
		t.Fatal("退出后状态轮询重启了后台")
	}
}
