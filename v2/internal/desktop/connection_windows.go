//go:build windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// OpenSystemConnection 启动系统自带远程桌面或 OpenSSH，路径固定，参数不经过命令解释器。
// 只有用户明确点击快捷入口时才显示交互窗口；密码由目标应用自行处理。
func OpenSystemConnection(target ConnectionTarget) error {
	root := os.Getenv("SystemRoot")
	var executable, arguments string
	switch target.Kind {
	case "web":
		// 网页地址已经由连接描述校验，只交给默认浏览器，不启动命令解释器。
		address, err := windows.UTF16PtrFromString(target.Address)
		if err != nil {
			return errors.New("网页地址无效")
		}
		if err := windows.ShellExecute(0, nil, address, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			return errors.New("无法打开默认浏览器，请复制地址手动访问")
		}
		return nil
	case "rdp":
		executable = filepath.Join(root, "System32", "mstsc.exe")
		arguments = "/v:" + target.Address
	case "ssh":
		executable = filepath.Join(root, "System32", "OpenSSH", "ssh.exe")
		// 用户名和主机均经过有限字符校验，不经过 shell，也不接收任意命令选项。
		host := target.Host
		if target.User != "" {
			host = target.User + "@" + host
		}
		arguments = "-p " + target.Port + " " + host
	default:
		return errors.New("当前系统不支持此连接类型")
	}
	if _, err := os.Stat(executable); err != nil {
		if target.Kind == "ssh" {
			return errors.New("系统未安装 OpenSSH 客户端，请在 Windows 可选功能中安装，或复制地址使用自己的 SSH 工具")
		}
		return errors.New("系统远程桌面程序不可用，请复制地址使用其他连接工具")
	}
	file, _ := windows.UTF16PtrFromString(executable)
	args, _ := windows.UTF16PtrFromString(arguments)
	if err := windows.ShellExecute(0, nil, file, args, nil, windows.SW_SHOWNORMAL); err != nil {
		return errors.New("无法启动连接工具，请检查系统组件或复制地址手动连接")
	}
	return nil
}
