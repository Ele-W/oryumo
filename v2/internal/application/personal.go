package application

import (
	"context"
	"fmt"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// RenameDevice 统一使用创建设备的命名规则，保留既有设备凭据及隧道。
func (s *Service) RenameDevice(ctx context.Context, owner, id, value string) error {
	if !name(value) {
		return fmt.Errorf("%w：设备名称需为 1–80 个可见字符", domain.ErrInvalid)
	}
	return s.Store.RenameDevice(ctx, owner, id, value)
}

// DeleteTunnel 删除数据库资源后同步关闭转发，再唤醒调和器重新分配入口。
func (s *Service) DeleteTunnel(ctx context.Context, owner, id string, version int64) error {
	if version < 1 {
		return domain.ErrInvalid
	}
	if err := s.Store.DeleteTunnel(ctx, owner, id, version); err != nil {
		return err
	}
	if s.Engine != nil {
		s.Engine.StopTunnel(id)
	}
	if s.Notify != nil {
		s.Notify()
	}
	return nil
}
