//go:build darwin && cgo

package localagent

import (
	"net"
	"os"
	"strconv"

	"golang.org/x/sys/unix"
)

// socketDirectory 沿用旧版 macOS 短路径，确保能联系升级前的独立后台。
func socketDirectory() string { return "/private/tmp/oryumo-" + strconv.Itoa(os.Geteuid()) }

// prepareCredentialSession 避免无人值守的后台弹出钥匙串解锁提示。
func prepareCredentialSession() { disableKeychainPrompts() }

// sameUser 通过内核取得对端身份，拒绝其他本机用户请求。
func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var credential *unix.Xucred
	var socketErr error
	err = raw.Control(func(fd uintptr) {
		credential, socketErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	})
	return err == nil && socketErr == nil && credential != nil && int(credential.Uid) == os.Geteuid()
}
