package api

import (
	"context"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
	"net"
	"net/http"
	"strings"
)

// logins 仅返回当前账号仍有效的会话及到期时间。
func (s *Server) logins(w http.ResponseWriter, r *http.Request, u domain.User) {
	cookie, _ := r.Cookie(s.cookieName(r, "oryumo_v2_session"))
	items, err := s.service.Store.Logins(r.Context(), u.ID, cookie.Value)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]any{"items": items})
}

// revokeLogin 使用会话展示标识撤销，不接受设备凭据或其他账号的资源。
func (s *Server) revokeLogin(w http.ResponseWriter, r *http.Request, u domain.User) {
	if err := s.service.RevokeLogin(r.Context(), u.ID, r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// privacy 提交持久化策略、关闭旧路由后再响应；调和器随后应用新的配置版本。
func (s *Server) privacy(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Private *bool `json:"private"`
		Version int64 `json:"version"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Private == nil {
		s.fail(w, domain.ErrInvalid)
		return
	}
	var stop func(string)
	if s.service.Engine != nil {
		stop = s.service.Engine.StopTunnel
	}
	err := s.service.Store.SetPrivacy(r.Context(), u.ID, r.PathValue("id"), strings.HasPrefix(r.URL.Path, "/api/v2/devices/"), *in.Private, in.Version, s.service.Policy, stop)
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.service.Notify != nil {
		s.service.Notify()
	}
	w.WriteHeader(http.StatusNoContent)
}

// secureVisitorOrigin 仅在双方均为回环地址时允许开发明文，正式来源必须配置为 HTTPS。
func (s *Server) secureVisitorOrigin(r *http.Request) bool {
	return s.config.SecureCookie || (wire.LoopbackAddress(r.Host) && wire.LoopbackAddress(r.RemoteAddr))
}

// privateAccess 通过经过校验的 TLS 会话升级单条连接。只有本机开发环境允许回环明文。
// 由服务端从当前账号加载实际目标，访问端不能提供主机、端口或设备身份。
func (s *Server) privateAccess(w http.ResponseWriter, r *http.Request, u domain.User) {
	if !s.secureVisitorOrigin(r) {
		s.writeError(w, 403, "tls_required", "私密访问需要 HTTPS")
		return
	}
	if r.ProtoMajor != 1 || !strings.EqualFold(r.Header.Get("Upgrade"), "oryumo-stream") || !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		s.fail(w, domain.ErrInvalid)
		return
	}
	opener, ok := s.service.Engine.(interface {
		OpenPrivate(context.Context, domain.Tunnel) (net.Conn, error)
	})
	if !ok {
		s.fail(w, domain.ErrConflict)
		return
	}
	cookie, _ := r.Cookie(s.cookieName(r, "oryumo_v2_session"))
	ctx, done, err := s.service.VisitorContext(r.Context(), u.ID, cookie.Value)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer done()
	t, err := s.service.Store.Tunnel(ctx, u.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !t.Private || !t.Enabled {
		s.fail(w, domain.ErrConflict)
		return
	}
	target, err := opener.OpenPrivate(ctx, t)
	if err != nil {
		s.fail(w, domain.ErrConflict)
		return
	}
	defer target.Close()
	peer, buf, err := http.NewResponseController(w).Hijack()
	if err != nil {
		s.fail(w, domain.ErrConflict)
		return
	}
	defer peer.Close()
	if buf.Reader.Buffered() != 0 || ctx.Err() != nil {
		return
	}
	if _, err = buf.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: oryumo-stream\r\n\r\n"); err != nil {
		return
	}
	if err = buf.Flush(); err != nil {
		return
	}
	wire.ClearDeadline(peer)
	wire.Relay(ctx, peer, target)
}
