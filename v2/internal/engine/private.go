package engine

import (
	"context"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net"
)

// OpenPrivate 只打开调和器已经应用的私密路由，配置变更和暂停都会关闭该流。
func (e *Reverse) OpenPrivate(ctx context.Context, t domain.Tunnel) (net.Conn, error) {
	if !t.Private {
		return nil, domain.ErrConflict
	}
	return e.OpenAuthorized(ctx, t)
}

// OpenAuthorized 供已完成服务端授权的访问流使用；版本、设备和私密状态必须与实际路由一致。
func (e *Reverse) OpenAuthorized(ctx context.Context, t domain.Tunnel) (net.Conn, error) {
	e.mu.Lock()
	r := e.routes[t.ID]
	e.mu.Unlock()
	if r == nil || r.config.Private != t.Private || r.config.Version != t.Version || r.config.DeviceID != t.DeviceID {
		return nil, domain.ErrConflict
	}
	return r.open(ctx)
}
