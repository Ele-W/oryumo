package desktop

import (
	"errors"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

type updateSession struct {
	executable string
	lookup     func() (*desktopupdate.Release, error)
	mu         sync.Mutex
	release    *desktopupdate.Release
	pending    *updateCheck
	nextCheck  time.Time
}

// updateCheck 允许手动检查等待正在执行的同一次请求，自动检查不会阻塞界面轮询。
type updateCheck struct {
	done    chan struct{}
	release *desktopupdate.Release
	err     error
}

// requestCheck 合并并发查询，每小时自动检查一次；网络故障后十分钟重试，保留上次成功结果。
func (u *updateSession) requestCheck(manual bool) *updateCheck {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending != nil || (!manual && time.Now().Before(u.nextCheck)) {
		return u.pending
	}
	check := &updateCheck{done: make(chan struct{})}
	u.pending = check
	go func() {
		result, err := u.lookup()
		u.mu.Lock()
		defer u.mu.Unlock()
		check.release, check.err = result, err
		if err == nil {
			u.release = result
			u.nextCheck = time.Now().Add(time.Hour)
		} else {
			u.nextCheck = time.Now().Add(10 * time.Minute)
		}
		u.pending = nil
		close(check.done)
	}()
	return check
}

// poll 启动到期的后台查询，立即返回最近查证的版本，弱网下仍可正常切换服务器。
func (u *updateSession) poll() *desktopupdate.Release {
	u.requestCheck(false)
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.release
}

// check 为偏好设置和顶栏的显式检查提供查询结果以及实际网络错误。
func (u *updateSession) check() (*desktopupdate.Release, error) {
	check := u.requestCheck(true)
	<-check.done
	return check.release, check.err
}

func (u *updateSession) install(a *App, want string) error {
	// 固定用户已确认的发行包，后台检查可以独立继续。
	u.mu.Lock()
	release := u.release
	u.mu.Unlock()
	if release == nil || release.Version != want {
		return errors.New("请先检查可用更新")
	}
	installed, err := desktopupdate.Locate(u.executable, a.dir)
	if err != nil {
		return err
	}
	stage, err := installed.Prepare(*release)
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
		a.serversStopped.Store(false)
		_ = a.StartSavedServers()
		if restart {
			installed.Resume(paused)
		}
		return err
	}
	u.mu.Lock()
	if u.release == release {
		u.release = nil
	}
	u.mu.Unlock()
	return nil
}

// stopForUpdate operates on existing local agents after the user confirms
// installation. It does not require a management login or revoke any identity.
func (a *App) stopForUpdate() (restart, paused bool, err error) {
	a.serverLifecycle.Lock()
	cleanup, err := desktopipc.PreservePaused(a.dir)
	if err != nil {
		a.serverLifecycle.Unlock()
		return false, false, err
	}

	a.serversStopped.Store(true)
	var root localagent.Status
	if err = desktopipc.StopChildAgents(a.dir); err == nil {
		root, err = desktopipc.StopRootForUpdate(a.dir)
	}
	a.serverLifecycle.Unlock()

	if err != nil {
		a.serversStopped.Store(false)
		_ = a.StartSavedServers()
		cleanup()
		return false, false, err
	}
	return root.Bound, root.Bound && !root.Running, nil
}
