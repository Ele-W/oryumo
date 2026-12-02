//go:build windows

package desktop

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// SpawnAgent 创建与窗口作业独立的后台进程；调用者必须使用产品同目录的固定程序。
func SpawnAgent(path, dir string) (*os.Process, error) {
	if filepath.Base(path) != "oryumo-agent.exe" {
		return nil, errors.New("后台程序名称不符合产品约定")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("未找到同目录的 oryumo-agent.exe，请使用完整桌面包")
	}
	cmd := exec.Command(path, "-desktop-service", "-state-dir", dir)
	// DETACHED_PROCESS、CREATE_NEW_PROCESS_GROUP、CREATE_BREAKAWAY_FROM_JOB 防止窗口退出连带结束后台。
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x00000008 | 0x00000200 | 0x01000000}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}
