//go:build !(darwin && cgo)

package localagent

import (
	"errors"
	"io"
)

func ReadUpdateBinding(string) ([]byte, error) {
	return nil, nil
}

func ApplyUpdateBinding(string, string, io.Reader) error {
	return errors.New("当前系统未启用设备凭据交接")
}

func FinishUpdateBinding(string) error {
	return nil
}
