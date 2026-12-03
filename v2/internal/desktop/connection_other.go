//go:build !windows && !darwin && !linux

package desktop

import "errors"

// OpenSystemConnection 本期只交付 Windows 快捷入口，其他平台不执行未经验证的系统命令。
func OpenSystemConnection(ConnectionTarget) error {
	return errors.New("当前版本的快捷连接只支持 Windows")
}
