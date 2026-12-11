package api

import (
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net/http"
	"strings"
)

// deviceTunnelMutation 允许已接入设备免账号登录管理自身隧道，白名单仅有使用权不能通过此入口修改资源。
func (s *Server) deviceTunnelMutation(w http.ResponseWriter, r *http.Request) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") || len(header) != 71 {
		s.fail(w, domain.ErrUnauthorized)
		return
	}
	token := header[7:]
	owner, device, err := s.service.Store.DeviceOwner(r.Context(), token)
	if err != nil {
		s.fail(w, err)
		return
	}
	switch r.Method {
	case http.MethodPost:
		var in domain.TunnelInput
		if !s.decode(w, r, &in) {
			return
		}
		if in.DeviceID != device {
			s.fail(w, domain.ErrNotFound)
			return
		}
		t, err := s.service.CreateTunnel(r.Context(), owner, in, token)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.json(w, 201, s.service.TunnelView(t))
	case http.MethodPatch:
		var in domain.TunnelUpdate
		if !s.decode(w, r, &in) {
			return
		}
		t, err := s.service.UpdateTunnel(r.Context(), owner, r.PathValue("id"), in, token)
		if err != nil {
			s.fail(w, err)
			return
		}
		s.json(w, 200, s.service.TunnelView(t))
	case http.MethodDelete:
		var in struct {
			Version int64 `json:"version"`
		}
		if !s.decode(w, r, &in) {
			return
		}
		id := r.PathValue("id")
		if err = s.service.Store.DeleteTunnel(r.Context(), owner, id, in.Version, token); err != nil {
			s.fail(w, err)
			return
		}
		if s.service.Engine != nil {
			s.service.Engine.StopTunnel(id)
		}
		if s.service.Notify != nil {
			s.service.Notify()
		}
		w.WriteHeader(204)
	}
}
