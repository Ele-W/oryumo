package engine

import (
	"context"
	"errors"
	"net"
	"sync"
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
}

// close 不在持有引擎资源锁时等待网络，避免断线与暂停形成死锁。
func (s *session) close() { s.once.Do(func() { close(s.done); s.conn.Close() }) }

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
		s.close()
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
