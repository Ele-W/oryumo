package api

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// accessActor 的身份只来自服务端已验证的材料；来源 IP 不读取代理头。
func (s *Server) accessActor(r *http.Request) (domain.AccessActor, error) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	a := domain.AccessActor{IP: host}
	if header := r.Header.Get("Authorization"); header != "" {
		if !strings.HasPrefix(header, "Bearer ") || len(header) != 71 {
			return a, domain.ErrUnauthorized
		}
		id, err := s.service.Store.DeviceIdentity(r.Context(), header[7:])
		a.DeviceID = id
		return a, err
	}
	if cookie, err := r.Cookie(s.cookieName(r, "oryumo_v2_session")); err == nil {
		u, _, err := s.service.Store.Session(r.Context(), cookie.Value)
		if err != nil {
			return a, err
		}
		if expected := r.Header.Get("X-ORYUMO-Account"); expected != "" && expected != u.ID {
			return a, domain.ErrUnauthorized
		}
		a.AccountID = u.ID
	}
	return a, nil
}

// sharedCatalog 对匿名、设备及账号使用同一授权判定；未授权设备不会进入响应。
func (s *Server) sharedCatalog(w http.ResponseWriter, r *http.Request) {
	a, err := s.accessActor(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	list, err := s.service.Store.SharedCatalog(r.Context(), a)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range list.Items {
		list.Items[i] = s.service.TunnelView(list.Items[i])
	}
	for i := range list.Devices {
		list.Devices[i].Online = s.service.Engine != nil && s.service.Engine.Online(list.Devices[i].ID)
	}
	s.json(w, 200, list)
}

// accessSubjects 仅允许平台管理员读取可供授权的设备与账号标识。
func (s *Server) accessSubjects(w http.ResponseWriter, r *http.Request, _ domain.User) {
	devices, err := s.service.Store.AccessDevices(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	// 管理员授权页也使用引擎的真实在线状态，不能把数据库默认值展示为离线。
	for i := range devices {
		devices[i].Online = s.service.Engine != nil && s.service.Engine.Online(devices[i].ID)
	}
	s.json(w, 200, map[string]any{"items": devices})
}

// accessRules 在保存完成且旧连接关闭后响应，乐观版本冲突由调用者刷新解决。
func (s *Server) accessRules(w http.ResponseWriter, r *http.Request, u domain.User) {
	id := r.PathValue("id")
	if r.Method == http.MethodPut {
		var in domain.DeviceAccess
		if !s.decode(w, r, &in) {
			return
		}
		var stop func(string)
		if s.service.Engine != nil {
			stop = s.service.Engine.StopTunnel
		}
		if err := s.service.Store.SetDeviceAccess(r.Context(), u.ID, id, in, stop); err != nil {
			s.fail(w, err)
			return
		}
		if s.service.Notify != nil {
			s.service.Notify()
		}
	}
	value, err := s.service.Store.DeviceAccess(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, value)
}

// sharedAccess 对账号连接额外验证 CSRF，设备连接只接受绑定凭据，匿名连接只能匹配来源 IP。
func (s *Server) sharedAccess(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		if _, err := r.Cookie(s.cookieName(r, "oryumo_v2_session")); err == nil {
			s.protected(func(w http.ResponseWriter, r *http.Request, _ domain.User) { s.authorizedStream(w, r) })(w, r)
			return
		}
	}
	s.authorizedStream(w, r)
}

// authorizedStream 不接受任意目标，只打开已授权资源当前生效版本；持续复查身份以关闭失效凭据的连接。
func (s *Server) authorizedStream(w http.ResponseWriter, r *http.Request) {
	if !s.secureVisitorOrigin(r) {
		s.writeError(w, 403, "tls_required", "身份授权连接需要 HTTPS")
		return
	}
	if r.ProtoMajor != 1 || !strings.EqualFold(r.Header.Get("Upgrade"), "oryumo-stream") || !strings.EqualFold(r.Header.Get("Connection"), "Upgrade") || r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
		s.fail(w, domain.ErrInvalid)
		return
	}
	select {
	case s.accessStreams <- struct{}{}:
		defer func() { <-s.accessStreams }()
	default:
		s.fail(w, domain.ErrQuota)
		return
	}
	a, err := s.accessActor(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if a.AccountID != "" {
		cookie, _ := r.Cookie(s.cookieName(r, "oryumo_v2_session"))
		var done func()
		ctx, done, err = s.service.VisitorContext(ctx, a.AccountID, cookie.Value)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer done()
	}
	t, err := s.service.Store.AccessTunnel(ctx, a, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	if !t.Enabled {
		s.fail(w, domain.ErrConflict)
		return
	}
	opener, ok := s.service.Engine.(interface {
		OpenAuthorized(context.Context, domain.Tunnel) (net.Conn, error)
	})
	if !ok {
		s.fail(w, domain.ErrConflict)
		return
	}
	target, err := opener.OpenAuthorized(ctx, t)
	if err != nil {
		s.fail(w, domain.ErrConflict)
		return
	}
	defer target.Close()
	// ACL 保存同步关闭目标路由；此复查还覆盖访问方设备被撤销、暂停或账号停用的情况。
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				current, e := s.accessActor(r)
				if e != nil || current != a {
					cancel()
					target.Close()
					return
				}
				allowed, e := s.service.Store.CanAccess(ctx, t, a)
				if e != nil || !allowed {
					cancel()
					target.Close()
					return
				}
			}
		}
	}()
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
	if buf.Flush() != nil {
		return
	}
	wire.ClearDeadline(peer)
	wire.Relay(ctx, peer, target)
}
