package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Ele-W/oryumo/v2/internal/autostart"

	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// startupPreference 只记住未启用时的模式偏好，不包含服务器密钥、设备身份或账户信息。
type startupPreference struct {
	Mode string `json:"mode"`
}

// GetAutoStart 每次读取系统启动项，外部修改后重新打开设置即可看到实际登记状态。
func (a *App) GetAutoStart() (autostart.Status, error) {
	a.startupMu.Lock()
	defer a.startupMu.Unlock()
	return a.autoStartStatus()
}

func (a *App) autoStartStatus() (autostart.Status, error) {
	state, err := autostart.Query(autostart.Identity("connect", a.dir))
	if state.Enabled && state.Executable != "" {
		if current, executableErr := a.startupExecutable(); executableErr == nil {
			state.NeedsUpdate = !strings.EqualFold(filepath.Clean(current), filepath.Clean(state.Executable))
		}
	}
	if err != nil || state.Enabled {
		return state, err
	}
	if data, readErr := os.ReadFile(filepath.Join(a.dir, "startup.json")); readErr == nil {
		var preference startupPreference
		if json.Unmarshal(data, &preference) == nil && (preference.Mode == "background" || preference.Mode == "window") {
			state.Mode = preference.Mode
		}
	}
	return state, nil
}

// SetAutoStart 只登记当前程序与当前数据目录，前端不能指定任意程序、参数或注册表路径。
func (a *App) SetAutoStart(enabled bool, mode string) (autostart.Status, error) {
	a.startupMu.Lock()
	defer a.startupMu.Unlock()
	if mode != "background" && mode != "window" {
		return autostart.Status{}, errors.New("请选择有效的自启模式")
	}
	id := autostart.Identity("connect", a.dir)
	var err error
	if enabled {
		program, readErr := a.startupExecutable()
		if readErr != nil {
			return autostart.Status{}, readErr
		}
		directory, readErr := filepath.Abs(a.dir)
		if readErr != nil {
			return autostart.Status{}, readErr
		}
		// Rust 窗口与 Go 后台使用不同参数约定，启动项只登记窗口的公开目录和模式。
		arguments := []string{"-data-dir", directory, "-startup-mode", mode}
		if a.windowExecutable != "" {
			arguments = []string{"--state-dir", directory, "--startup-mode", mode}
		}
		_, err = autostart.Enable(autostart.Spec{ID: id, Executable: program, Arguments: arguments, Mode: mode})
	} else {
		_, err = autostart.Disable(id)
	}
	if err != nil {
		return autostart.Status{}, err
	}
	if err = os.MkdirAll(a.dir, 0700); err != nil {
		return autostart.Status{}, err
	}
	data, _ := json.Marshal(startupPreference{Mode: mode})
	if err = os.WriteFile(filepath.Join(a.dir, "startup.json"), data, 0600); err != nil {
		return autostart.Status{}, errors.New("自启项已更新，但模式偏好保存失败，请重新读取设置")
	}
	return a.autoStartStatus()
}

// startupExecutable 在 Rust 桥接中使用固定同目录窗口程序，保留旧测试与对照窗口入口的行为。
func (a *App) startupExecutable() (string, error) {
	if a.windowExecutable != "" {
		return a.windowExecutable, nil
	}
	return os.Executable()
}

// StartSavedServers 在登录自启时仅恢复已有密文身份的配置，不兑换密钥或启动空白待接入项。
func (a *App) StartSavedServers() error {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	records, err := a.readServers()
	if err != nil {
		return err
	}
	var wait sync.WaitGroup
	var failuresMu sync.Mutex
	var failures []error
	a.serversStopped.Store(false)
	for _, record := range records {
		if record.LoadError != nil {
			continue
		}
		directory, _ := a.serverDirectory(record.ID)
		if err := localagent.BindingStatus(directory); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				failuresMu.Lock()
				failures = append(failures, fmt.Errorf("%s：本机身份无法读取", record.Name))
				failuresMu.Unlock()
			}
			continue
		}
		wait.Go(func() {
			if _, err := a.serverApp(record).DeviceAction("status", false); err != nil {
				failuresMu.Lock()
				failures = append(failures, fmt.Errorf("%s：%w", record.Name, err))
				failuresMu.Unlock()
			}
		})
	}
	wait.Wait()
	return errors.Join(failures...)
}
