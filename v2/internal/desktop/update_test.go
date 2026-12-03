package desktop

import (
	"errors"
	"sync/atomic"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
)

// TestUpdateIndicator 验证自动轮询不阻塞、重复请求会合并，且失败不会清除已确认的新版本。
func TestUpdateIndicator(t *testing.T) {
	type answer struct {
		release *desktopupdate.Release
		err     error
	}
	answers := make(chan answer, 1)
	var calls atomic.Int32
	u := updateSession{lookup: func() (*desktopupdate.Release, error) {
		calls.Add(1)
		result := <-answers
		return result.release, result.err
	}}
	if u.poll() != nil {
		t.Fatal("首次自动查询完成前应显示普通图标")
	}
	pending := u.requestCheck(true)
	if pending == nil || u.requestCheck(false) != pending {
		t.Fatal("手动与自动检查应合并为同一请求")
	}
	newer := &desktopupdate.Release{Version: "1.2.3"}
	answers <- answer{release: newer}
	<-pending.done
	if u.poll() != newer || calls.Load() != 1 {
		t.Fatal("发现新版本后应持续提示，普通轮询不能重复访问网络")
	}
	answers <- answer{err: errors.New("模拟网络断开")}
	if _, err := u.check(); err == nil || u.poll() != newer {
		t.Fatal("手动查询失败应提示错误并保留最近查证的版本")
	}
	answers <- answer{}
	if release, err := u.check(); err != nil || release != nil || u.poll() != nil {
		t.Fatal("确认当前已是最新后应恢复普通图标")
	}
}

// TestRepositoryShortcut 验证仓库按钮走系统浏览器，外部输入不会替换项目地址。
func TestRepositoryShortcut(t *testing.T) {
	app := New(t.TempDir(), nil)
	var opened ConnectionTarget
	ConfigureConnectionLauncher(app, func(target ConnectionTarget) error {
		opened = target
		return nil
	})
	_, err := dispatchBridge(app, nil, bridgeRequest{Operation: "open_repository", Argument: "https://invalid.example"})
	if err != nil || opened.Kind != "web" || opened.Address != "https://github.com/Ele-W/oryumo" {
		t.Fatal("仓库入口未打开指定项目", err)
	}
}
