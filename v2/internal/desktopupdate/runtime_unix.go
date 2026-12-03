//go:build darwin || linux

package desktopupdate

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// startDetached 保留已有会话隔离方式，由调用者负责等待或释放返回的进程。
func startDetached(path string, arguments ...string) (*os.Process, error) {
	cmd := exec.Command(path, arguments...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}
func hidden(*exec.Cmd) {}

func processRunning(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func acquireLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New("另一个更新正在处理")
	}
	return file, nil
}

func cleanStage(dir string) { os.RemoveAll(dir) }

func (Install) CleanCompleted() {}
