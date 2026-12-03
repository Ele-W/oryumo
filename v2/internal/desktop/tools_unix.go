//go:build darwin || linux

package desktop

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// launchTool 只接受平台适配层给出的程序和独立参数，不经过命令解释器。
func launchTool(binary string, args ...string) error {
	cmd := exec.Command(binary, args...)
	if err := cmd.Start(); err != nil {
		return errors.New("无法启动连接工具，请检查对应桌面应用是否已安装")
	}
	go cmd.Wait()
	return nil
}

// chooseFile 取消对话框时返回空路径；其余启动错误与真实选择结果分别处理。
func chooseFile(binary string, args ...string) (string, error) {
	output, err := exec.Command(binary, args...).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && (len(exit.Stderr) == 0 || bytes.Contains(exit.Stderr, []byte("(-128)"))) {
			return "", nil
		}
		return "", errors.New("无法打开系统文件选择器，请检查图形会话和桌面组件")
	}
	return strings.TrimSuffix(string(output), "\n"), nil
}

// desktopSetting 读取系统外观时限制等待时间，桌面环境缺少对应服务时保留浅色回退。
func desktopSetting(binary string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, binary, args...).Output()
	return strings.ToLower(strings.TrimSpace(string(out)))
}

// installedTool 在固定系统位置查找可执行文件，不读取用户提供的命令文本。
func installedTool(paths ...string) string {
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0 {
			return path
		}
	}
	return ""
}
