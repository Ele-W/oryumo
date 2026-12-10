package api

import (
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net/http"
)

// favorites 与设备列表共用已认证的账户范围，未收藏时返回空数组。
func (s *Server) favorites(w http.ResponseWriter, r *http.Request, u domain.User) {
	list, err := s.service.Store.Favorites(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, http.StatusOK, map[string]any{"items": list})
}

// favorite 要求提供明确的布尔值。旧客户端迁移标记可选择只填补尚未操作的隧道。
func (s *Server) favorite(w http.ResponseWriter, r *http.Request, u domain.User) {
	var input struct {
		Enabled *bool `json:"enabled"`
		IfUnset bool  `json:"if_unset"`
	}
	if !s.decode(w, r, &input) {
		return
	}
	if input.Enabled == nil {
		s.fail(w, domain.ErrInvalid)
		return
	}
	if err := s.service.Store.SetFavorite(r.Context(), u.ID, r.PathValue("id"), *input.Enabled, input.IfUnset); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
