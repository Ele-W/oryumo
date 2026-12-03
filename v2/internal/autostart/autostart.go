// Package autostart 管理当前用户的产品自启项，不创建系统级服务或改变当前连接。
package autostart

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Spec 只保存公开程序路径与参数，不允许把设备密钥或账户密码放入自启命令。
type Spec struct {
	ID         string
	Executable string
	Arguments  []string
	Mode       string
}

// Status 从系统自启项读取实际启用状态，界面不以本地勾选值代替系统结果。
type Status struct {
	Enabled     bool   `json:"enabled"`
	Mode        string `json:"mode"`
	Supported   bool   `json:"supported"`
	Location    string `json:"location,omitempty"`
	Executable  string `json:"executable,omitempty"`
	NeedsUpdate bool   `json:"needs_update,omitempty"`
}

var validID = regexp.MustCompile(`^com\.oryumo\.(connect|agent)\.[a-f0-9]{16}$`)

// Identity 按产品与独立数据目录区分启动项，避免不同配置互相覆盖。
func Identity(kind, directory string) string {
	path, _ := filepath.Abs(directory)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	digest := sha256.Sum256([]byte(filepath.Clean(path)))
	return fmt.Sprintf("com.oryumo.%s.%x", kind, digest[:8])
}

// Validate 限制产品命名空间、绝对路径与控制字符，格式化器不接收任意系统启动项。
func Validate(spec Spec) error {
	if !validID.MatchString(spec.ID) {
		return errors.New("自启项标识无效")
	}
	if !filepath.IsAbs(spec.Executable) {
		return errors.New("自启程序必须使用绝对路径")
	}
	if spec.Mode != "background" && spec.Mode != "window" {
		return errors.New("自启模式无效")
	}
	for _, value := range append([]string{spec.Executable}, spec.Arguments...) {
		if strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("自启参数不能包含换行或空字符")
		}
	}
	return nil
}

// validateExecutable 在写入前验证程序仍存在，不注册已经移动或不存在的客户端。
func validateExecutable(spec Spec) error {
	if err := Validate(spec); err != nil {
		return err
	}
	info, err := os.Stat(spec.Executable)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("自启程序不存在，请重新选择完整客户端目录")
	}
	return nil
}

// desktopID 区分登录时启动的窗口与需要守护运行的命令行后台。
func desktopID(id string) bool { return strings.HasPrefix(id, "com.oryumo.connect.") }

// commandMode 仅识别本产品的窗口启动参数，其余命令行 Agent 都属于后台模式。
func commandMode(arguments []string) string {
	for index, value := range arguments {
		if (value == "-startup-mode" || value == "--startup-mode") && index+1 < len(arguments) && arguments[index+1] == "window" {
			return "window"
		}
	}
	return "background"
}

// writePrivate 通过同目录临时文件原子替换配置，避免进程中断留下半份服务定义。
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".oryumo-autostart-*")
	if err != nil {
		return err
	}
	name := file.Name()
	defer os.Remove(name)
	if err = file.Chmod(0600); err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}
