//go:build windows

package desktop

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// TestRefreshRestoresSignedInBackground 验证升级后已有身份但后台已退出时，登录用户刷新能够重新上线。
func TestRefreshRestoresSignedInBackground(t *testing.T) {
	profile, code, device, backend := keyServerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-refresh")
	launch := func() error { go localagent.Run(ctx, dir); return nil }
	initial := New(dir, launch)
	if _, err := initial.ConnectWithKey(profile, code); err != nil {
		t.Fatal(err)
	}
	if err := initial.StopAllServers(true); err != nil {
		t.Fatal(err)
	}
	// 等待旧管道真实退出，避免把尚未关闭的旧进程误认为本次恢复成功。
	until := time.Now().Add(3 * time.Second)
	for {
		probe, stop := context.WithTimeout(ctx, 100*time.Millisecond)
		_, err := localagent.Call(probe, dir, localagent.Request{Operation: "presence"})
		stop()
		if err != nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("旧后台未退出")
		}
		time.Sleep(30 * time.Millisecond)
	}
	reopened := New(dir, launch)
	defer reopened.StopAllServers(true)
	response, err := reopened.Login(profile, "server-owner", "Server-password-test-123")
	if err != nil || response.Status != 200 {
		t.Fatal("测试账号登录失败", err)
	}
	value, err := dispatchBridge(reopened, nil, bridgeRequest{Operation: "local_sources", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	sources := value.([]localSource)
	if len(sources) != 1 || sources[0].Error != "" || !sources[0].Workspace.Connected || !backend.Online(device) {
		t.Fatal("已登录刷新没有恢复后台", sources)
	}
	if _, err := reopened.DeviceAction("pause", false); err != nil {
		t.Fatal(err)
	}
	passive, err := reopened.localSources()
	if err != nil || len(passive) != 1 || passive[0].Workspace.Connected || !strings.Contains(passive[0].Error, "已暂停") {
		t.Fatal("自动读取未保留暂停状态或没有给出提示", err)
	}
	active, err := reopened.localSources(true)
	if err != nil || len(active) != 1 || !active[0].Workspace.Connected || active[0].Error != "" {
		t.Fatal("手动刷新未恢复暂停的连接", err)
	}
}

// TestRefreshReportsUnreachableAgent 验证管理入口正常但反向端口拒绝连接时，不把刷新误报为已上线。
func TestRefreshReportsUnreachableAgent(t *testing.T) {
	profile, code, _, _ := keyServerFixture(t)
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	profile.Bridge = probe.Addr().String()
	probe.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-unreachable")
	app := New(dir, func() error { go localagent.Run(ctx, dir); return nil })
	defer app.StopAllServers(true)
	if _, err = app.ConnectWithKey(profile, code); err != nil {
		t.Fatal(err)
	}
	sources, err := app.localSources(true)
	if err != nil || len(sources) != 1 {
		t.Fatal("未返回故障来源", err)
	}
	if sources[0].Workspace.Connected || !strings.Contains(sources[0].Error, "连接失败") {
		t.Fatal("反向端口不可达时没有明确错误提示", sources[0].Error)
	}
}
