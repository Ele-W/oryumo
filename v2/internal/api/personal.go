package api

import (
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net/http"
)

// renameDevice 从已验证的会话确定归属；请求只允许修改名称。
func (s *Server) renameDevice(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Name string `json:"name"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if err := s.service.RenameDevice(r.Context(), u.ID, r.PathValue("id"), in.Name); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deleteTunnel 要求客户端提交所见版本，避免删除刚被另一台设备修改的连接。
func (s *Server) deleteTunnel(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if err := s.service.DeleteTunnel(r.Context(), u.ID, r.PathValue("id"), in.Version); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
