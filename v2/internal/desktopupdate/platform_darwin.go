package desktopupdate

import (
	"debug/macho"
	"errors"
	"os"
	"os/exec"
	"runtime"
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

func verifyPackage(root, client, agent string) error {
	cpu := macho.CpuArm64
	if runtime.GOARCH == "amd64" {
		cpu = macho.CpuAmd64
	}
	for _, path := range []string{client, agent} {
		if err := os.Chmod(path, 0755); err != nil {
			return err
		}
		file, err := macho.Open(path)
		if err != nil {
			return errors.New("macOS 更新程序格式无效")
		}
		match := file.Cpu == cpu && file.Type == macho.TypeExec
		file.Close()
		if !match {
			return errors.New("macOS 更新包架构不匹配")
		}
	}
	if err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", root).Run(); err != nil {
		return errors.New("macOS 更新包签名无效")
	}
	return nil
}

func swapInstall(current, replacement, _ string) (func() error, error) {
	// RENAME_SWAP keeps a launchable bundle at the original pathname.
	swap := func() error { return unix.RenamexNp(current, replacement, unix.RENAME_SWAP) }
	return swap, swap()
}

func cleanStage(dir string) { os.RemoveAll(dir) }

func (Install) CleanCompleted() {}
