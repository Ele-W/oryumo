package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

type updateSession struct {
	executable string
	release    *desktopupdate.Release
}

func (u *updateSession) check() (*desktopupdate.Release, error) {
	u.release = nil
	release, err := desktopupdate.Check()
	if err == nil {
		u.release = release
	}
	return release, err
}

func (u *updateSession) install(a *App, want string) error {
	if u.release == nil || u.release.Version != want {
		return errors.New("请先检查可用更新")
	}
	installed, err := desktopupdate.Locate(u.executable, a.dir)
	if err != nil {
		return err
	}
	stage, err := installed.Prepare(*u.release)
	if err != nil {
		return err
	}
	restart, paused, err := a.stopForUpdate()
	if err != nil {
		stage.Clean()
		return err
	}
	if err = stage.Launch(restart, paused); err != nil {
		stage.Clean()
		// 多服务器由窗口启动时逐项恢复，交接失败则在旧窗口恢复各自的暂停或运行状态。
		if records, readErr := a.readServers(); readErr == nil && len(records) > 0 {
			a.serversStopped.Store(false)
			_ = a.StartSavedServers()
		}
		if restart {
			installed.Resume(paused)
		}
		return err
	}
	u.release = nil
	return nil
}

// Updating a running service uses the same bound-account proof as the
// explicit "stop background" action.
func (a *App) stopForUpdate() (restart, paused bool, err error) {
	// 密钥多服务器模式不需要账户登录；逐项记录暂停状态，并等实际进程退出以释放 EXE。
	if records, readErr := a.readServers(); readErr != nil {
		return false, false, readErr
	} else if len(records) > 0 {
		cleanup, err := desktopipc.PreservePaused(a.dir)
		if err != nil {
			return false, false, err
		}
		if err = a.StopAllServers(true); err == nil {
			err = desktopipc.StopAgents(a.dir)
		}
		if err != nil {
			a.serversStopped.Store(false)
			_ = a.StartSavedServers()
			cleanup()
			return false, false, err
		}
		// 新版窗口启动后通过列表恢复各服务器，不启动空的根目录 Agent。
		return false, false, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	_, presenceErr := localagent.Call(ctx, a.dir, localagent.Request{Operation: "presence"})
	if presenceErr != nil {
		return false, false, nil
	}
	if a.client == nil {
		return false, false, errors.New("后台正在运行，请登录当前绑定账户后更新")
	}
	current, err := a.call("status", "")
	if err != nil {
		return false, false, err
	}
	if current.DifferentAccount {
		return false, false, errors.New("请由当前绑定账户安装更新")
	}
	_, err = a.call("shutdown", "")
	return err == nil, !current.Running, err
}
