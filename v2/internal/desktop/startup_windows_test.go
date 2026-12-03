//go:build windows

package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// TestStartupRestoresSavedServers 模拟登录启动器，只用保存的身份恢复真实反向连接，不打开窗口或写 Run 项。
func TestStartupRestoresSavedServers(t *testing.T) {
	profileA, codeA, deviceA, backendA := keyServerFixture(t)
	profileB, codeB, deviceB, backendB := keyServerFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-startup")
	initial := New(dir, nil)
	ConfigureServerLauncher(initial, func(directory string) error { go localagent.Run(ctx, directory); return nil })
	a, err := initial.AddServer("自启 A", profileA, codeA)
	if err != nil || a.Error != "" {
		t.Fatal("初始 A 登记失败", err, a.Error)
	}
	b, err := initial.AddServer("自启 B", profileB, codeB)
	if err != nil || b.Error != "" {
		t.Fatal("初始 B 登记失败", err, b.Error)
	}
	wait := func(description string, condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if condition() {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
		t.Fatal("等待超时：", description)
	}
	wait("初始两台设备上线", func() bool { return backendA.Online(deviceA) && backendB.Online(deviceB) })
	if err = initial.StopAllServers(true); err != nil {
		t.Fatal(err)
	}
	wait("两个旧后台管道退出", func() bool {
		for _, id := range []string{a.ID, b.ID} {
			directory, _ := initial.serverDirectory(id)
			probe, stop := context.WithTimeout(ctx, 200*time.Millisecond)
			_, err := localagent.Call(probe, directory, localagent.Request{Operation: "presence"})
			stop()
			if err == nil {
				return false
			}
		}
		return true
	})
	// 待接入公开记录没有设备身份，自启不得为其创建空闲后台或索要登记密钥。
	pending := serverRecord{ID: strings.Repeat("3", 16), Name: "待接入", Profile: profileA, CreatedAt: time.Now().Unix()}
	pendingDirectory, directoryErr := initial.serverDirectory(pending.ID)
	if directoryErr != nil {
		t.Fatal(directoryErr)
	}
	if err = os.MkdirAll(pendingDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(pending)
	if err = os.WriteFile(filepath.Join(pendingDirectory, "server.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	restored := New(dir, nil)
	var lock sync.Mutex
	launches := 0
	ConfigureServerLauncher(restored, func(directory string) error {
		lock.Lock()
		launches++
		lock.Unlock()
		go localagent.Run(ctx, directory)
		return nil
	})
	if err = restored.StartSavedServers(); err != nil {
		t.Fatal("无窗口恢复失败", err)
	}
	wait("保存身份恢复后两台同时在线", func() bool { return backendA.Online(deviceA) && backendB.Online(deviceB) })
	lock.Lock()
	count := launches
	lock.Unlock()
	if count != 2 {
		t.Fatalf("应只恢复两个已有身份，实际启动 %d 个后台", count)
	}
	restored.ShutdownWindow()
	if !backendA.Online(deviceA) || !backendB.Online(deviceB) {
		t.Fatal("窗口关闭流程中断了自启恢复的连接")
	}
	if err = restored.StopAllServers(true); err != nil {
		t.Fatal(err)
	}
}
