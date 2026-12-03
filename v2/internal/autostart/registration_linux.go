//go:build linux

package autostart

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// servicePath 仅处理当前用户的本产品单元，不写入 /etc 或管理其他系统服务。
func servicePath(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", errors.New("自启项标识无效")
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "systemd", "user", id+".service"), nil
}

// systemctl 使用独立参数和超时，不经过 shell，也不添加 --now 停止或重启当前连接。
func systemctl(arguments ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, arguments...)...).Run()
}

// Query 同时检查定义和启用状态，文件存在并不代表 systemd 已经启用此单元。
func Query(id string) (Status, error) {
	if desktopID(id) {
		return desktopRegistration(id, nil, false)
	}
	path, err := servicePath(id)
	state := Status{Supported: true, Mode: "background", Location: path}
	if err != nil {
		return state, err
	}
	if _, err = exec.LookPath("systemctl"); err != nil {
		state.Supported = false
		return state, errors.New("当前 Linux 没有 systemd，无法配置用户级自启")
	}
	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	err = systemctl("is-enabled", "--quiet", id+".service")
	state.Enabled = err == nil
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return state, err
		}
	}
	return state, nil
}

// Enable 先确认当前用户会话可访问 systemd，再原子更新单元；失败时恢复原有文件。
func Enable(spec Spec) (Status, error) {
	if err := validateExecutable(spec); err != nil {
		return Status{}, err
	}
	if desktopID(spec.ID) {
		return desktopRegistration(spec.ID, &spec, false)
	}
	if spec.Mode != "background" {
		return Status{}, errors.New("Linux 命令行客户端仅支持后台自启")
	}
	path, err := servicePath(spec.ID)
	if err != nil {
		return Status{}, err
	}
	if err = systemctl("daemon-reload"); err != nil {
		return Status{}, fmt.Errorf("无法访问当前用户 systemd，请在有效登录会话中配置：%w", err)
	}
	previous, readErr := os.ReadFile(path)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return Status{}, readErr
	}
	if err = writePrivate(path, userService(spec)); err != nil {
		return Status{}, err
	}
	if err = systemctl("daemon-reload"); err == nil {
		err = systemctl("enable", spec.ID+".service")
	}
	if err != nil {
		if readErr == nil {
			_ = writePrivate(path, previous)
		} else {
			_ = os.Remove(path)
		}
		_ = systemctl("daemon-reload")
		return Status{}, fmt.Errorf("启用当前用户自启失败：%w", err)
	}
	return Query(spec.ID)
}

// Disable 取消下次用户会话启动，不停止当前正在运行的设备连接。
func Disable(id string) (Status, error) {
	if desktopID(id) {
		return desktopRegistration(id, nil, true)
	}
	path, err := servicePath(id)
	if err != nil {
		return Status{}, err
	}
	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return Query(id)
	}
	if err != nil {
		return Status{}, err
	}
	if err = systemctl("disable", id+".service"); err != nil {
		return Status{}, err
	}
	if err = os.Remove(path); err != nil {
		return Status{}, err
	}
	if err = systemctl("daemon-reload"); err != nil {
		return Status{}, err
	}
	return Query(id)
}
