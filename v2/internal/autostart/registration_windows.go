//go:build windows

package autostart

import (
	"errors"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// readWindows 只读取一个产品启动项；可注入独立注册表路径供测试，测试不触碰真实 Run 项。
func readWindows(path, id string) (Status, error) {
	state := Status{Supported: true, Mode: "background", Location: `HKCU\` + path + `\` + id}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	defer key.Close()
	command, _, err := key.GetStringValue(id)
	if errors.Is(err, registry.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	arguments, err := windows.DecomposeCommandLine(command)
	if err != nil || len(arguments) == 0 {
		return state, errors.New("当前自启命令无法读取，请检查 Windows 启动应用设置")
	}
	state.Enabled, state.Mode = true, commandMode(arguments)
	state.Executable = arguments[0]
	return state, nil
}

// setWindows 对参数进行 Windows 标准引用，当前用户 Run 命令最多使用 260 个 UTF-16 字符。
func setWindows(path string, spec Spec) error {
	command := windows.ComposeCommandLine(append([]string{spec.Executable}, spec.Arguments...))
	if len(utf16.Encode([]rune(command))) > 260 {
		return errors.New("自启路径过长，请将客户端放到更短的固定目录后重试")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(spec.ID, command)
}

// Query 不创建注册表键，单纯打开客户端不会自动安装启动项。
func Query(id string) (Status, error) {
	if !validID.MatchString(id) {
		return Status{}, errors.New("自启项标识无效")
	}
	return readWindows(runKey, id)
}

// Enable 只为当前系统用户登记固定客户端，不请求管理员权限。
func Enable(spec Spec) (Status, error) {
	if err := validateExecutable(spec); err != nil {
		return Status{}, err
	}
	if err := setWindows(runKey, spec); err != nil {
		return Status{}, err
	}
	return Query(spec.ID)
}

// Disable 仅删除本产品的一个命名值，不删除 Run 键或更改其他应用的自启项。
func removeWindows(path, id string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.DeleteValue(id)
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

// Disable 仅移除经过验证的产品标识，测试使用独立路径调用下层操作。
func Disable(id string) (Status, error) {
	if !validID.MatchString(id) {
		return Status{}, errors.New("自启项标识无效")
	}
	if err := removeWindows(runKey, id); err != nil {
		return Status{}, err
	}
	return Query(id)
}
