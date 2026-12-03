package desktop

import (
	"context"
	"errors"
	"time"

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
