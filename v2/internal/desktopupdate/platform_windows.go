package desktopupdate

import (
	"debug/pe"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopprocess"
	"golang.org/x/sys/windows"
)

// startDetached 与普通 Agent 共用宿主兼容逻辑，受限作业中也能启动更新辅助程序。
func startDetached(path string, arguments ...string) (*os.Process, error) {
	return desktopprocess.StartDetached(path, arguments...)
}

func hidden(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func processRunning(pid int) bool {
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(process)
	state, err := windows.WaitForSingleObject(process, 0)
	return err != nil || state != windows.WAIT_OBJECT_0
}

func acquireLock(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err = windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{}); err != nil {
		file.Close()
		return nil, errors.New("另一个更新正在处理")
	}
	return file, nil
}

func verifyPackage(_ string, client, agent string) error {
	machine := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
	if runtime.GOARCH == "arm64" {
		machine = pe.IMAGE_FILE_MACHINE_ARM64
	}
	for _, path := range []string{client, agent} {
		file, err := pe.Open(path)
		if err != nil {
			return errors.New("Windows 更新程序格式无效")
		}
		match := file.Machine == machine && file.Characteristics&pe.IMAGE_FILE_DLL == 0 &&
			file.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE != 0
		file.Close()
		if !match {
			return errors.New("Windows 更新包架构不匹配")
		}
	}
	return nil
}

func moveReplacing(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	waitFor(6*time.Second, func() bool {
		err = windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		return !errors.Is(err, windows.ERROR_ACCESS_DENIED) &&
			!errors.Is(err, windows.ERROR_SHARING_VIOLATION) &&
			!errors.Is(err, windows.ERROR_LOCK_VIOLATION)
	})
	return err
}

func swapInstall(current, replacement, stage string) (func() error, error) {
	backup := filepath.Join(stage, "backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		return nil, err
	}
	names := []string{"oryumo-connect.exe", "oryumo-agent.exe", "COPYING", manifestName}
	for _, name := range names {
		source := filepath.Join(current, name)
		if !regular(source) {
			return nil, errors.New("客户端目录缺少发行包文件")
		}
		if err := copyFile(source, filepath.Join(backup, name), 0600); err != nil {
			return nil, err
		}
	}
	var changed []string
	restore := func() error {
		var restoreErr error
		for i := len(changed) - 1; i >= 0; i-- {
			name := changed[i]
			restoreErr = errors.Join(restoreErr, moveReplacing(filepath.Join(backup, name), filepath.Join(current, name)))
		}
		return restoreErr
	}
	for _, name := range names {
		if err := moveReplacing(filepath.Join(replacement, name), filepath.Join(current, name)); err != nil {
			if rollbackErr := restore(); rollbackErr != nil {
				return nil, restoreFailure{errors.Join(err, rollbackErr)}
			}
			return nil, err
		}
		changed = append(changed, name)
	}
	return restore, nil
}

func cleanStage(dir string) {
	// The helper's own .exe can remain locked until its process exits.
	if os.RemoveAll(dir) != nil {
		os.WriteFile(filepath.Join(dir, "cleanup"), []byte("oryumo"), 0600)
	}
}

func (i Install) CleanCompleted() {
	entries, err := os.ReadDir(i.Dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), stagePrefix) {
			continue
		}
		stage := filepath.Join(i.Dir, entry.Name())
		marker := filepath.Join(stage, "cleanup")
		if info, err := os.Lstat(marker); err == nil && info.Mode().IsRegular() && info.Size() == 6 {
			if receipt, err := os.ReadFile(marker); err == nil && string(receipt) == "oryumo" {
				cleanStage(stage)
			}
		}
	}
}
