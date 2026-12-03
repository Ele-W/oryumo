package desktop

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// selectClientConfig 调用 macOS 系统文件面板，文件内容仍由共享导入流程解析并验证。
func selectClientConfig() (string, error) {
	return chooseFile("/usr/bin/osascript", "-e", `POSIX path of (choose file with prompt "导入 Oryumo 接入配置" of type {"public.json"})`)
}

// openMacTarget 等待系统确认已找到关联应用并接收请求，应用本身独立运行。
func openMacTarget(target string) error {
	if err := exec.Command("/usr/bin/open", target).Run(); err != nil {
		return errors.New("系统未能打开此连接，请检查关联的浏览器、终端或远程桌面应用")
	}
	return nil
}

// OpenSystemConnection 将网页、SSH 或远程桌面交给已注册的系统应用，不通过 shell 拼接命令。
func OpenSystemConnection(t ConnectionTarget) error {
	switch t.Kind {
	case "web":
		return openMacTarget(t.Address)
	case "ssh":
		u := url.URL{Scheme: "ssh", Host: t.Address}
		if t.User != "" {
			u.User = url.User(t.User)
		}
		return openMacTarget(u.String())
	case "rdp":
		// Windows App 通过标准 .rdp 文件打开带非默认端口的目标；文件不包含口令。
		dir, err := os.MkdirTemp("", "oryumo-rdp-")
		if err != nil {
			return err
		}
		path := filepath.Join(dir, "连接.rdp")
		if err = os.WriteFile(path, []byte("full address:s:"+t.Address+"\r\nprompt for credentials:i:1\r\n"), 0600); err == nil {
			err = openMacTarget(path)
		}
		if err != nil {
			os.RemoveAll(dir)
			return err
		}
		time.AfterFunc(time.Minute, func() { os.RemoveAll(dir) })
		return nil
	}
	return errors.New("未知连接工具")
}

// SystemDark 读取当前登录用户的 macOS 外观设置。
func SystemDark() bool {
	return desktopSetting("/usr/bin/defaults", "read", "-g", "AppleInterfaceStyle") == "dark"
}
