package application

import (
	"context"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"sync"
	"time"
)

// visitorSessions 将一个登录下的数据流随登出、远程撤销或到期一并结束。
type visitorSessions struct {
	sync.Mutex
	streams map[string]map[*visitorStream]struct{}
}

// owner 使停用账号和改密能够一次性关闭这个人跨设备的私密连接。
type visitorStream struct {
	owner  string
	cancel context.CancelFunc
}

// VisitorContext 在注册前复查会话。访问端须通过桌面登录，并使用本次账号的真实会话。
func (s *Service) VisitorContext(parent context.Context, owner, token string) (context.Context, func(), error) {
	v := &s.visitors
	v.Lock()
	defer v.Unlock()
	session, err := s.Store.CurrentLogin(parent, owner, token)
	if err != nil {
		return nil, nil, err
	}
	if session.Name == "" {
		return nil, nil, domain.ErrUnauthorized
	}
	if len(v.streams[session.ID]) >= 128 {
		return nil, nil, domain.ErrQuota
	}
	ctx, cancel := context.WithDeadline(parent, time.Unix(session.Expires, 0))
	stream := &visitorStream{owner: owner, cancel: cancel}
	if v.streams == nil {
		v.streams = make(map[string]map[*visitorStream]struct{})
	}
	if v.streams[session.ID] == nil {
		v.streams[session.ID] = make(map[*visitorStream]struct{})
	}
	v.streams[session.ID][stream] = struct{}{}
	return ctx, func() {
		cancel()
		v.Lock()
		defer v.Unlock()
		delete(v.streams[session.ID], stream)
		if len(v.streams[session.ID]) == 0 {
			delete(v.streams, session.ID)
		}
	}, nil
}

// RevokeLogin 与登记访问流共用锁，成功返回后不能再用这次登录建立新连接。
func (s *Service) RevokeLogin(ctx context.Context, owner, id string) error {
	v := &s.visitors
	v.Lock()
	defer v.Unlock()
	if err := s.Store.RevokeLogin(ctx, owner, id); err != nil {
		return err
	}
	for stream := range v.streams[id] {
		stream.cancel()
	}
	return nil
}

// EndLogin 同时结束当前会话的私密连接，现场 Agent 凭据不受影响。
func (s *Service) EndLogin(ctx context.Context, owner, token string) error {
	info, err := s.Store.CurrentLogin(ctx, owner, token)
	if err != nil {
		return err
	}
	return s.RevokeLogin(ctx, owner, info.ID)
}
