package desktop

import (
	"encoding/binary"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"unsafe"
)

// Windows 按已建立套接字的四元组查找发起进程，再核对用户 SID 和交互会话。
const localAccessSupported = true

var tcpOwners = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// sameDesktopUser 只接受当前交互用户创建的 IPv4 回环连接，无法识别的连接直接拒绝。
func sameDesktopUser(c net.Conn) bool {
	peer := c.RemoteAddr().(*net.TCPAddr)
	local := c.LocalAddr().(*net.TCPAddr)
	var size uint32
	// 5 为带 PID 的全部 TCP 项，IPv4 行由状态、两组地址端口和 PID 六个 DWORD 组成。
	tcpOwners.Call(0, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 5, 0)
	for attempt := 0; attempt < 3 && size >= 4 && size <= 16<<20; attempt++ {
		buf := make([]byte, size)
		code, _, _ := tcpOwners.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, 5, 0)
		if code == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if code != 0 {
			return false
		}
		count := int(binary.LittleEndian.Uint32(buf))
		if count > (len(buf)-4)/24 {
			return false
		}
		for i := 0; i < count; i++ {
			r := buf[4+i*24:] // 半关闭的客户端仍可能在等待目标响应，按同一连接四元组校验。
			state := binary.LittleEndian.Uint32(r)
			if (state < 5 || state > 7) || !net.IP(r[4:8]).Equal(peer.IP) || int(binary.BigEndian.Uint16(r[8:10])) != peer.Port || !net.IP(r[12:16]).Equal(local.IP) || int(binary.BigEndian.Uint16(r[16:18])) != local.Port {
				continue
			}
			return sameProcessUser(binary.LittleEndian.Uint32(r[20:24]))
		}
		return false
	}
	return false
}

// sameProcessUser 核对操作系统提供的身份，避免仅凭可预测的临时端口授权。
func sameProcessUser(pid uint32) bool {
	var theirs, mine uint32
	if windows.ProcessIdToSessionId(pid, &theirs) != nil || windows.ProcessIdToSessionId(uint32(os.Getpid()), &mine) != nil || theirs != mine {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && self.User.Sid.Equals(user.User.Sid)
}
