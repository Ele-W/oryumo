//go:build !windows

package desktop

import "net"

// 非 Windows 平台在接入系统用户校验之前，关闭新的私密入口能力。
const localAccessSupported = false

func sameDesktopUser(net.Conn) bool { return false }
