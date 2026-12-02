// Package localagent 管理单 OS 用户的后台 Agent；命名管道与账户证明共同构成本机权限边界。
package localagent

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// Request 不接受可信所有者字段，绑定账户只能通过服务器验证的会话推导。
type Request struct {
	Operation      string             `json:"operation"`
	Profile        desktopnet.Profile `json:"profile"`
	Proof          desktopnet.Proof   `json:"proof"`
	EnrollmentCode string             `json:"enrollment_code,omitempty"`
	ConfirmReset   bool               `json:"confirm_reset,omitempty"`
}

// Status 只在账户证明通过后返回；不匹配时响应中没有旧账户的设备和日志。
type Status struct {
	Bound            bool       `json:"bound"`
	DifferentAccount bool       `json:"different_account"`
	DeviceID         string     `json:"device_id,omitempty"`
	Running          bool       `json:"running"`
	Connected        bool       `json:"connected"`
	Logs             []LogEntry `json:"logs,omitempty"`
	Error            string     `json:"error,omitempty"`
}
type LogEntry struct {
	Time    int64  `json:"time"`
	Message string `json:"message"`
}
type Response struct {
	Status Status `json:"status"`
	Error  string `json:"error,omitempty"`
}

// writePacket 和 readPacket 用有界长度封装 IPC，原始会话证明不会进入日志。
func writePacket(w io.Writer, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(b) > 128<<10 {
		return errors.New("本机请求过大")
	}
	packet := make([]byte, 4+len(b))
	binary.BigEndian.PutUint32(packet, uint32(len(b)))
	copy(packet[4:], b)
	for len(packet) > 0 {
		n, err := w.Write(packet)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		packet = packet[n:]
	}
	return nil
}
func readPacket(r io.Reader, value any) error {
	var n uint32
	if err := binary.Read(r, binary.BigEndian, &n); err != nil {
		return err
	}
	if n == 0 || n > 128<<10 {
		return errors.New("本机请求长度无效")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, value)
}
