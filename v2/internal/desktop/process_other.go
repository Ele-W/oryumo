//go:build !darwin && !windows && !linux

package desktop

import (
	"errors"
	"os"
)

func SpawnAgent(string, string) (*os.Process, error) {
	return nil, errors.New("当前系统未实现桌面后台")
}
