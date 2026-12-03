//go:build !windows && !darwin && !linux

package desktop

import "errors"

// selectClientConfig 当前交付 Windows 原生导入入口，其他平台明确提示支持范围。
func selectClientConfig() (string, error) {
	return "", errors.New("当前平台暂不支持原生文件选择，请使用 Windows 客户端导入配置")
}
