//go:build windows

// Package desktopprocess 统一 Windows 后台启动方式，不修改宿主的作业限制或安全策略。
package desktopprocess

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// StartDetached 优先创建独立后台；宿主禁止脱离作业时，仅撤回脱离请求并重新启动。
// 每次尝试都创建新的命令对象，避免复用失败启动时已关闭的标准输入输出句柄。
// 回退进程仍受宿主作业约束，不会绕过运行器或企业启动器的进程管理策略。
func StartDetached(path string, arguments ...string) (*os.Process, error) {
	flags := uint32(windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB)
	for attempt := 0; attempt < 2; attempt++ {
		command := exec.Command(path, arguments...)
		command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		if err := command.Start(); err != nil {
			if attempt == 0 && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				flags &^= windows.CREATE_BREAKAWAY_FROM_JOB
				continue
			}
			return nil, err
		}
		return command.Process, nil
	}
	return nil, errors.New("后台进程启动失败")
}
