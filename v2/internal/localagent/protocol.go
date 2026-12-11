// Package localagent 管理单 OS 用户的后台 Agent；本机 IPC 与账户证明共同构成本机权限边界。
package localagent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// Request 不接受可信所有者字段，绑定账户只能通过服务器验证的会话推导。
type Request struct {
	Operation      string             `json:"operation"`
	Profile        desktopnet.Profile `json:"profile"`
	Proof          desktopnet.Proof   `json:"proof"`
	EnrollmentCode string             `json:"enrollment_code,omitempty"`
	ConfirmReset   bool               `json:"confirm_reset,omitempty"`
	TunnelID       string             `json:"tunnel_id,omitempty"`
	// API 请求只在固定白名单路径中执行，不能指定服务器或携带设备凭据。
	Method string `json:"method,omitempty"`
	Path   string `json:"path,omitempty"`
	Body   string `json:"body,omitempty"`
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
	Time        int64  `json:"time"`
	DisplayTime string `json:"display_time,omitempty"`
	Message     string `json:"message"`
}
type Response struct {
	Status      Status                  `json:"status"`
	Error       string                  `json:"error,omitempty"`
	Workspace   *domain.DeviceWorkspace `json:"workspace,omitempty"`
	Diagnostics *DiagnosticReport       `json:"diagnostics,omitempty"`
	Reply       *desktopnet.Response    `json:"reply,omitempty"`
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

// serve limits concurrent IPC connections and waits for an in-flight response on shutdown.
func serve(ctx context.Context, listener net.Listener, manager *Manager) error {
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	var pending sync.WaitGroup
	defer pending.Wait()
	slots := make(chan struct{}, 16)
	// 业务流有独立配额，不能耗尽状态查询和暂停操作使用的控制槽位。
	streams := make(chan struct{}, 128)
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			pending.Go(func() {
				released := false
				defer func() {
					if !released {
						<-slots
					}
				}()
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(30 * time.Second))
				var req Request
				if readPacket(conn, &req) == nil {
					if req.Operation == "key-access-stream" {
						select {
						case streams <- struct{}{}:
							defer func() { <-streams }()
						default:
							writePacket(conn, Response{Error: "设备访问连接数已达上限"})
							return
						}
						<-slots
						released = true
						manager.serveAccessStream(ctx, conn, req.TunnelID)
						return
					}
					writePacket(conn, manager.Handle(req))
				}
			})
		default:
			conn.Close()
		}
	}
}

// PrepareDirectory applies the same per-user directory protection before the window writes its public profile.
func PrepareDirectory(dir string) error { return secureDirectory(dir) }
