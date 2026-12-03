//go:build darwin || linux

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// SpawnAgent 在独立会话启动同目录 Agent，窗口关闭后仍保持连接。
func SpawnAgent(path, dir string) (*os.Process, error) {
	if filepath.Base(path) != "oryumo-agent" {
		return nil, errors.New("后台程序名称不符合产品约定")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("未找到同目录的 oryumo-agent，请使用完整桌面包")
	}
	cmd := exec.Command(path, "-desktop-service", "-state-dir", dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}
