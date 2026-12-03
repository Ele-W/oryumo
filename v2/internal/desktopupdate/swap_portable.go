//go:build windows || linux

package desktopupdate

import (
	"errors"
	"os"
	"path/filepath"
)

// swapInstall 逐个替换发行清单内的文件，保留用户目录和回退程序的执行权限。
func swapInstall(current, replacement, stage string) (func() error, error) {
	backup := filepath.Join(stage, "backup")
	if err := os.Mkdir(backup, 0700); err != nil {
		return nil, err
	}
	names := []string{clientName(), agentName(), "COPYING", manifestName}
	for _, name := range names {
		source := filepath.Join(current, name)
		if !regular(source) {
			return nil, errors.New("客户端目录缺少发行包文件")
		}
		mode := os.FileMode(0600)
		if name == clientName() || name == agentName() {
			mode = 0700
		}
		if err := copyFile(source, filepath.Join(backup, name), mode); err != nil {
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
