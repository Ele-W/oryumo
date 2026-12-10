package application

import (
	"context"
	"fmt"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// invalidateAccount 将持久状态变更和在线私密流撤销串行执行，新会话登记遵守同一把锁。
func (s *Service) invalidateAccount(id string, update func() error) error {
	v := &s.visitors
	v.Lock()
	defer v.Unlock()
	if err := update(); err != nil {
		return err
	}
	for _, streams := range v.streams {
		for stream := range streams {
			if stream.owner == id {
				stream.cancel()
			}
		}
	}
	return nil
}

// ChangePassword 验证当前密码。全部会话失效后，用户必须用新密码重新登录。
func (s *Service) ChangePassword(ctx context.Context, u domain.User, current, next string) error {
	if err := Credentials(u.Username, next); err != nil {
		return err
	}
	if current == next {
		return fmt.Errorf("%w：新密码须与当前密码不同", domain.ErrInvalid)
	}
	_, verified, err := s.Store.PasswordRecord(ctx, u.Username)
	if err != nil {
		return err
	}
	if !auth.PasswordMatches(verified, current) {
		return fmt.Errorf("%w：当前密码不正确", domain.ErrInvalid)
	}
	hash, err := auth.HashPassword(next)
	if err != nil {
		return err
	}
	return s.invalidateAccount(u.ID, func() error { return s.Store.ReplacePassword(ctx, u.ID, u.ID, hash, verified) })
}

// ResetClientPassword 只允许管理员重置其他普通用户，用户可直接使用新密码登录。
func (s *Service) ResetClientPassword(ctx context.Context, actor domain.User, id, password string) error {
	if actor.Role != "admin" || actor.ID == id {
		return domain.ErrNotFound
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return s.invalidateAccount(id, func() error { return s.Store.ReplacePassword(ctx, actor.ID, id, hash, nil) })
}

// SetClientActive 停用后立即停止相关连接；恢复时唤醒调和器获得真实设备回执。
func (s *Service) SetClientActive(ctx context.Context, actor domain.User, id string, active bool) error {
	if actor.Role != "admin" || actor.ID == id {
		return domain.ErrNotFound
	}
	var disconnect, stop func(string)
	if s.Engine != nil {
		disconnect, stop = s.Engine.DisconnectUnauthorizedDevice, s.Engine.StopTunnel
	}
	update := func() error { return s.Store.SetAccountActive(ctx, actor.ID, id, active, disconnect, stop) }
	var err error
	if active {
		err = update()
	} else {
		err = s.invalidateAccount(id, update)
	}
	if err == nil && s.Notify != nil {
		s.Notify()
	}
	return err
}
