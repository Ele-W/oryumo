//go:build windows

package desktop

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// TestMaintenanceConnectionSources 验证直接接入的根身份和独立导入配置共存时，维护页分别拿到正确的设备与地址。
func TestMaintenanceConnectionSources(t *testing.T) {
	profile, code, device, _ := keyServerFixture(t)
	otherProfile, otherCode, otherDevice, _ := keyServerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-maintenance")
	hub := New(dir, func() error { go localagent.Run(ctx, dir); return nil })
	ConfigureServerLauncher(hub, func(path string) error { go localagent.Run(ctx, path); return nil })
	if _, err := hub.ConnectWithKey(profile, code); err != nil {
		t.Fatal(err)
	}
	other, err := hub.AddServer("第二条连接", otherProfile, otherCode)
	if err != nil || other.Error != "" {
		t.Fatal("独立连接接入失败", err, other.Error)
	}
	records, err := hub.maintenanceConnections()
	if err != nil || len(records) != 2 {
		t.Fatal("维护连接清单不完整", err, len(records))
	}
	if records[0].ID != "@local" || records[0].Profile != profile || records[0].Status.DeviceID != device ||
		records[1].ID != other.ID || records[1].Profile != otherProfile || records[1].Status.DeviceID != otherDevice {
		t.Fatal("维护连接的身份或地址串用")
	}
}

// TestRustBridgeKeyWorkspace 验证 Rust 使用的 JSON 动作能连接两台真实服务，并按选中设备读取工作台。
func TestRustBridgeKeyWorkspace(t *testing.T) {
	profileA, codeA, deviceA, backendA := keyServerFixture(t)
	profileB, codeB, deviceB, backendB := keyServerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := New(filepath.Join(t.TempDir(), "OryumoConnect-rust-bridge"), nil)
	ConfigureServerLauncher(root, func(dir string) error { go localagent.Run(ctx, dir); return nil })
	value, err := dispatchBridge(root, nil, bridgeRequest{Operation: "connect_server", Profile: profileA, Key: codeA})
	if err != nil {
		t.Fatal(err)
	}
	a := value.(ServerConnection)
	value, err = dispatchBridge(root, nil, bridgeRequest{Operation: "connect_server", Profile: profileB, Key: codeB})
	if err != nil {
		t.Fatal(err)
	}
	b := value.(ServerConnection)
	deadline := time.Now().Add(8 * time.Second)
	for !(backendA.Online(deviceA) && backendB.Online(deviceB)) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	for id, device := range map[string]string{a.ID: deviceA, b.ID: deviceB} {
		value, err := dispatchBridge(root, nil, bridgeRequest{Operation: "workspace", ServerID: id})
		if err != nil || value.(domain.DeviceWorkspace).DeviceID != device {
			t.Fatal("Rust 桥接混用了服务器身份", err)
		}
	}
	// 更新前暂停 B，交接后 A 恢复在线，B 必须仍然暂停。
	if _, err := root.ServerAction(b.ID, "pause"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := root.stopForUpdate(); err != nil {
		t.Fatal("多服务器更新交接失败", err)
	}
	reopened := New(root.dir, nil)
	ConfigureServerLauncher(reopened, func(dir string) error { go localagent.Run(ctx, dir); return nil })
	if err := reopened.StartSavedServers(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(8 * time.Second)
	for !backendA.Online(deviceA) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	states, err := reopened.ListServers()
	if err != nil || len(states) != 2 {
		t.Fatal("重开后未恢复两个配置", err)
	}
	for _, state := range states {
		if state.ID == a.ID && !state.Status.Connected {
			t.Fatal("原运行项未恢复")
		}
		if state.ID == b.ID && (!state.Status.Bound || state.Status.Running || state.Status.Connected) {
			t.Fatal("更新后意外恢复了原暂停项")
		}
	}
}
