package desktopupdate

import (
	"debug/macho"
	"errors"
	"os"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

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
