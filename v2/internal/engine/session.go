package engine

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// session 每台设备只保留一个控制连接；新连接接管时旧数据通道全部关闭。
type session struct {
	conn    net.Conn
	device  string
	token   string
	writeMu sync.Mutex
	mu      sync.Mutex
	waiters map[string]chan wire.Message
	done    chan struct{}
	once    sync.Once
	// 只保留本次控制连接的建立时间，用于区分长连接断线与新进程接管。
	started time.Time
}

// close 不在持有引擎资源锁时等待网络，避免断线与暂停形成死锁。
func (s *session) close() { s.closeWithReason("服务端关闭", nil) }

// connectionFailureClass 只输出固定分类，不记录设备回执正文、令牌或未经检查的底层错误文本。
func connectionFailureClass(err error) string {
	var network net.Error
	switch {
	case err == nil:
		return "主动关闭"
	case errors.Is(err, io.EOF):
		return "对端结束连接"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "对端中途结束连接"
	case errors.Is(err, syscall.ECONNRESET):
		return "连接被重置"
	case errors.Is(err, syscall.EPIPE):
		return "对端已关闭写入"
	case errors.Is(err, net.ErrClosed):
		return "连接已被本端关闭"
	case errors.As(err, &network) && network.Timeout():
		return "网络等待超时"
	default:
		return "控制通道读写异常"
	}
}

// closeWithReason 在第一次关闭时记录真正原因，后续清理不会把对端重置覆盖为普通服务端关闭。
func (s *session) closeWithReason(reason string, err error) {
	s.once.Do(func() {
		if !s.started.IsZero() {
			log.Printf("设备控制连接结束：device=%s，peer=%s，持续秒数=%.1f，阶段=%s，原因=%s", s.device, s.conn.RemoteAddr(), time.Since(s.started).Seconds(), reason, connectionFailureClass(err))
		}
		close(s.done)
		s.conn.Close()
	})
}

// call 通过随机请求标识匹配回执，超时和旧回执都不会覆盖其他版本。
func (s *session) call(ctx context.Context, m wire.Message) (wire.Message, error) {
	id, err := auth.Secret()
	if err != nil {
		return wire.Message{}, err
	}
	m.ID = id
	ch := make(chan wire.Message, 1)
	s.mu.Lock()
	s.waiters[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.waiters, id); s.mu.Unlock() }()
	s.writeMu.Lock()
	s.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err = wire.Write(s.conn, m)
	s.writeMu.Unlock()
	if err != nil {
		s.closeWithReason("写入控制通道", err)
		return wire.Message{}, err
	}
	select {
	case reply := <-ch:
		if !reply.OK {
			return reply, errors.New(reply.Error)
		}
		return reply, nil
	case <-ctx.Done():
		return wire.Message{}, ctx.Err()
	case <-s.done:
		return wire.Message{}, errors.New("设备控制连接已断开")
	}
}

// readLoop 只接收回执；Agent 不能借控制连接主动创建服务端监听。
func (s *session) readLoop() {
	defer s.close()
	for {
		s.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		m, err := wire.Read(s.conn)
		if err != nil {
			s.closeWithReason("读取控制通道", err)
			return
		}
		s.mu.Lock()
		ch := s.waiters[m.ID]
		s.mu.Unlock()
		if ch != nil {
			select {
			case ch <- m:
			default:
			}
		}
	}
}
