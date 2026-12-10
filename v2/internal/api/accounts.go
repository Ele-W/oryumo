package api

import (
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net/http"
)

// allowAccountTransport 让指定的 HTTP 网页入口执行账号操作；桌面私密数据流独立检查 TLS。
func (s *Server) allowAccountTransport(r *http.Request) bool {
	return s.config.HTTPConsole || s.secureVisitorOrigin(r)
}

// adminOnly 先认证真实会话，再检查数据库角色和传输方式。用户名不参与权限判断。
func (s *Server) adminOnly(next func(http.ResponseWriter, *http.Request, domain.User)) http.HandlerFunc {
	return s.protected(func(w http.ResponseWriter, r *http.Request, u domain.User) {
		if u.Role != "admin" {
			s.writeError(w, 403, "admin_required", "需要平台管理员权限")
			return
		}
		if !s.allowAccountTransport(r) {
			s.writeError(w, 403, "tls_required", "请通过 HTTPS 管理用户")
			return
		}
		next(w, r, u)
	})
}

// accountList 仅列客户端用户的公开管理资料。
func (s *Server) accountList(w http.ResponseWriter, r *http.Request, _ domain.User) {
	items, err := s.service.Store.Accounts(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]any{"items": items})
}

// createAccount 始终分配普通用户权限，拒绝客户端指定角色和密码状态。
func (s *Server) createAccount(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if err := application.Credentials(in.Username, in.Password); err != nil {
		s.fail(w, err)
		return
	}
	created, err := s.service.Store.CreateClient(r.Context(), u.ID, in.Username, in.Password, false)
	if err == domain.ErrConflict {
		s.writeError(w, 409, "username_taken", "用户名已存在")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 201, created)
}

// changePassword 成功后删除当前 Cookie，其他客户端的会话已在同一操作中注销。
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u domain.User) {
	if !s.allowAccountTransport(r) {
		s.writeError(w, 403, "tls_required", "请通过 HTTPS 修改密码")
		return
	}
	var in struct {
		Current string `json:"current_password"`
		Next    string `json:"new_password"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if err := s.service.ChangePassword(r.Context(), u, in.Current, in.Next); err != nil {
		s.fail(w, err)
		return
	}
	s.cookie(w, r, "oryumo_v2_session", "", true, -1)
	s.cookie(w, r, "oryumo_v2_csrf", "", false, -1)
	w.WriteHeader(http.StatusNoContent)
}

// resetPassword 更新指定普通用户的密码，操作结果不回显凭据。
func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Password string `json:"password"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if err := s.service.ResetClientPassword(r.Context(), u, r.PathValue("id"), in.Password); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// accountStatus 只接受显式布尔值，防止空表单意外停用账户。
func (s *Server) accountStatus(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Active *bool `json:"active"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Active == nil {
		s.fail(w, domain.ErrInvalid)
		return
	}
	if err := s.service.SetClientActive(r.Context(), u, r.PathValue("id"), *in.Active); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
