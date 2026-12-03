package localagent

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// BindingStatus 仅判断是否存在身份，调用方不会获得设备凭据。兼容旧版 Windows 绑定记录。
func BindingStatus(dir string) error {
	_, err := os.Stat(filepath.Join(dir, "device-binding.bin"))
	if err == nil || !errors.Is(err, os.ErrNotExist) || runtime.GOOS == "windows" {
		return err
	}
	if _, err = os.Stat(dir); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		_, err = os.Stat(filepath.Join(dir, "device-keyring.ref"))
		return err
	}
	payload, err := readBinding(dir)
	clear(payload)
	return err
}
