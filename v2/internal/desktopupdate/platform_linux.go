package desktopupdate

import (
	"debug/elf"
	"errors"
	"os"
	"runtime"
)

// verifyPackage 确认窗口和后台均为本机架构的 ELF 程序，并恢复用户执行权限。
func verifyPackage(_ string, client, agent string) error {
	machine := elf.EM_X86_64
	if runtime.GOARCH == "arm64" {
		machine = elf.EM_AARCH64
	}
	for _, path := range []string{client, agent} {
		file, err := elf.Open(path)
		if err != nil {
			return errors.New("无法读取 Linux 更新包的可执行文件")
		}
		valid := file.Machine == machine && (file.Type == elf.ET_EXEC || file.Type == elf.ET_DYN)
		file.Close()
		if !valid {
			return errors.New("Linux 更新包架构或类型不匹配")
		}
		if err = os.Chmod(path, 0755); err != nil {
			return err
		}
	}
	return nil
}

// moveReplacing 使用同一文件系统内的原子重命名，避免启动中途写入的文件。
func moveReplacing(source, target string) error { return os.Rename(source, target) }
