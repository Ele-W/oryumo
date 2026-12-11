package localagent

import (
	"context"
	"errors"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/wire"
	"net"
	"time"
)

// serveAccessStream 在用户隔离的 IPC 上升级业务流，设备凭据只在后台内存中使用。
func (m *Manager) serveAccessStream(ctx context.Context, local net.Conn, id string) {
	if !validSecret(id) {
		writePacket(local, Response{Error: "隧道标识无效"})
		return
	}
	saved, _, err := m.workbenchBinding()
	if err != nil || saved == nil {
		writePacket(local, Response{Error: "设备尚未接入"})
		return
	}
	remote, err := desktopnet.DeviceAccessStream(ctx, saved.Profile, saved.Token, id)
	if err != nil {
		writePacket(local, Response{Error: "服务端拒绝访问，请检查白名单、设备身份及 HTTPS 配置"})
		return
	}
	defer remote.Close()
	if writePacket(local, Response{}) != nil {
		return
	}
	wire.ClearDeadline(local)
	wire.Relay(ctx, local, remote)
}

// OpenStream 返回当前用户设备后台的认证流，窗口无法取得持久设备令牌。
func OpenStream(ctx context.Context, dir, id string) (net.Conn, error) {
	c, err := dialLocal(ctx, dir)
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			c.Close()
		}
	}()
	c.SetDeadline(time.Now().Add(25 * time.Second))
	if err = writePacket(c, Request{Operation: "key-access-stream", TunnelID: id}); err != nil {
		return nil, err
	}
	var res Response
	if err = readPacket(c, &res); err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	wire.ClearDeadline(c)
	ready = true
	return c, nil
}
