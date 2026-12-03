//go:build !windows && !darwin && !linux

package autostart

import "errors"

// 其他平台明确返回不支持，不生成不会生效的自启文件。
func Query(string) (Status, error) { return Status{Mode: "background"}, nil }
func Enable(Spec) (Status, error)  { return Status{}, errors.New("当前平台不支持自启配置") }
func Disable(string) (Status, error) {
	return Status{}, errors.New("当前平台不支持自启配置")
}
