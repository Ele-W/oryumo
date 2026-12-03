package desktop

import (
	"errors"
	"os"
	"strings"
)

// selectClientConfig 按桌面环境选择 GTK 或 KDE 文件对话框，允许取消而不改变接入状态。
func selectClientConfig() (string, error) {
	if installedTool("/usr/bin/zenity") != "" {
		return chooseFile("/usr/bin/zenity", "--file-selection", "--title=导入 Oryumo 接入配置", "--file-filter=接入配置 | *.json")
	}
	if installedTool("/usr/bin/kdialog") != "" {
		return chooseFile("/usr/bin/kdialog", "--getopenfilename", ".", "*.json")
	}
	return "", errors.New("请安装 zenity 或 kdialog 以选择接入配置")
}

// OpenSystemConnection 使用本机默认浏览器、远程桌面客户端或系统终端；口令仅在目标应用输入。
func OpenSystemConnection(t ConnectionTarget) error {
	switch t.Kind {
	case "web":
		return launchTool("/usr/bin/xdg-open", t.Address)
	case "rdp":
		if app := installedTool("/usr/bin/xfreerdp3", "/usr/bin/xfreerdp"); app != "" {
			return launchTool(app, "/v:"+t.Address)
		}
		if app := installedTool("/usr/bin/remmina"); app != "" {
			return launchTool(app, "-c", "rdp://"+t.Address)
		}
		return errors.New("请安装 FreeRDP 或 Remmina 以打开远程桌面")
	case "ssh":
		if installedTool("/usr/bin/ssh") == "" {
			return errors.New("请安装 OpenSSH 客户端")
		}
		args := []string{"/usr/bin/ssh", "-p", t.Port}
		if t.User != "" {
			args = append(args, "-l", t.User)
		}
		args = append(args, "--", t.Host)
		if app := installedTool("/usr/bin/gnome-terminal"); app != "" {
			return launchTool(app, append([]string{"--"}, args...)...)
		}
		if app := installedTool("/usr/bin/x-terminal-emulator", "/usr/bin/konsole", "/usr/bin/xterm"); app != "" {
			return launchTool(app, append([]string{"-e"}, args...)...)
		}
		return errors.New("请安装桌面终端以打开 SSH")
	}
	return errors.New("未知连接工具")
}

// SystemDark 优先读取桌面门户共享的颜色偏好，其次读取 GTK 的已选主题。
func SystemDark() bool {
	if installedTool("/usr/bin/gdbus") != "" {
		s := desktopSetting("/usr/bin/gdbus", "call", "--session", "--dest", "org.freedesktop.portal.Desktop", "--object-path", "/org/freedesktop/portal/desktop", "--method", "org.freedesktop.portal.Settings.Read", "org.freedesktop.appearance", "color-scheme")
		if strings.Contains(s, "uint32 1") {
			return true
		}
		if strings.Contains(s, "uint32 2") {
			return false
		}
	}
	if strings.Contains(strings.ToLower(os.Getenv("GTK_THEME")), "dark") {
		return true
	}
	return strings.Contains(desktopSetting("/usr/bin/gsettings", "get", "org.gnome.desktop.interface", "color-scheme"), "dark")
}
