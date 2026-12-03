//go:build darwin

package autostart

import (
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
)

// agentPath 固定到当前用户 LaunchAgents，文件名只能来自产品命名空间。
func agentPath(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", errors.New("自启项标识无效")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", id+".plist"), nil
}

// Query 以将被下次登录加载的 plist 文件为准，不假设当前会话已经运行该任务。
func Query(id string) (Status, error) {
	path, err := agentPath(id)
	state := Status{Supported: true, Mode: "background", Location: path}
	if err != nil {
		return state, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	// 本产品的 plist 仅包含一组程序参数，从系统实际登记值回读窗口路径和模式。
	var definition struct {
		Arguments []string `xml:"dict>array>string"`
	}
	if err = xml.Unmarshal(data, &definition); err != nil || len(definition.Arguments) == 0 {
		return state, errors.New("无法读取登录启动项")
	}
	state.Enabled = true
	state.Executable = definition.Arguments[0]
	state.Mode = commandMode(definition.Arguments)
	return state, nil
}

// Enable 只登记下一次登录所需的定义，不 bootstrap 新进程，避免替换当前正在使用的设备连接。
func Enable(spec Spec) (Status, error) {
	if err := validateExecutable(spec); err != nil {
		return Status{}, err
	}
	if spec.Mode != "background" && !desktopID(spec.ID) {
		return Status{}, errors.New("macOS 命令行客户端仅支持后台自启")
	}
	path, err := agentPath(spec.ID)
	if err != nil {
		return Status{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Status{}, err
	}
	logs := filepath.Join(home, "Library", "Logs", "Oryumo")
	if err = os.MkdirAll(logs, 0700); err != nil {
		return Status{}, err
	}
	if err = writePrivate(path, launchAgent(spec, logs)); err != nil {
		return Status{}, err
	}
	return Query(spec.ID)
}

// Disable 不执行 bootout，当前连接保持原状；移除文件后，下次登录不再加载此项。
func Disable(id string) (Status, error) {
	path, err := agentPath(id)
	if err != nil {
		return Status{}, err
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Status{}, err
	}
	return Query(id)
}
