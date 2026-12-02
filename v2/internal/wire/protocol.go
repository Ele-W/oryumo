// Package wire 定义独立 V2 反向通道协议，不接受旧 vkey 或客户端任意指定的账户归属。
package wire

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// Message 使用有界长度帧，避免 JSON 解码器预读后面的原始业务数据。
type Message struct {
	Kind     string `json:"kind,omitempty"`
	ID       string `json:"id,omitempty"`
	Token    string `json:"token,omitempty"`
	Ticket   string `json:"ticket,omitempty"`
	TunnelID string `json:"tunnel_id,omitempty"`
	Version  int64  `json:"version,omitempty"`
	Target   string `json:"target,omitempty"`
	Enabled  bool   `json:"enabled,omitempty"`
	OK       bool   `json:"ok,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Read 严格限制控制消息大小；一帧后剩余字节由转发层原样接收。
func Read(r io.Reader) (Message, error) {
	var size uint32
	var m Message
	if err := binary.Read(r, binary.BigEndian, &size); err != nil {
		return m, err
	}
	if size == 0 || size > 16<<10 {
		return m, errors.New("控制消息长度无效")
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return m, err
	}
	err := json.Unmarshal(b, &m)
	return m, err
}

// Write 将长度与正文合并为一次完整写入；调用方负责同一连接的写锁。
func Write(w io.Writer, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if len(b) > 16<<10 {
		return errors.New("控制消息过大")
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

// Relay 保留 TCP 半关闭语义；取消、暂停或任一方向出错会释放两端连接。
func Relay(ctx context.Context, a, b net.Conn) {
	defer a.Close()
	defer b.Close()
	stop := context.AfterFunc(ctx, func() { a.Close(); b.Close() })
	defer stop()
	var wg sync.WaitGroup
	wg.Add(2)
	copyOne := func(dst, src net.Conn) {
		defer wg.Done()
		_, err := io.Copy(dst, src)
		if err != nil {
			a.Close()
			b.Close()
			return
		}
		if half, ok := dst.(interface{ CloseWrite() error }); ok {
			half.CloseWrite()
		} else {
			dst.Close()
		}
	}
	go copyOne(a, b)
	go copyOne(b, a)
	wg.Wait()
}

// Deadline 将控制阶段限制在有限时间内，进入业务转发后调用 ClearDeadline。
func Deadline(c net.Conn)      { c.SetDeadline(time.Now().Add(8 * time.Second)) }
func ClearDeadline(c net.Conn) { c.SetDeadline(time.Time{}) }

// LoopbackAddress 仅接受显式回环 IP，不能通过 DNS 重绑定把开发明文模式带到公网。
func LoopbackAddress(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
