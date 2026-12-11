package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// deviceKeyWorkbench 允许当前设备密钥只读自身隧道，不赋予账户管理或其他设备读取权限。
func (s *Server) deviceKeyWorkbench(w http.ResponseWriter, r *http.Request) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") || len(header) != 71 {
		s.fail(w, domain.ErrUnauthorized)
		return
	}
	workspace, err := s.service.Store.DeviceKeyWorkspace(r.Context(), strings.TrimPrefix(header, "Bearer "))
	if err != nil {
		s.fail(w, err)
		return
	}
	for index := range workspace.Items {
		workspace.Items[index] = s.service.TunnelView(workspace.Items[index])
	}
	workspace.Connected = s.service.Engine != nil && s.service.Engine.Online(workspace.DeviceID)
	workspace.Management = true
	workspace.PrivateAccess = true
	workspace.Policy = &s.service.Policy
	s.json(w, http.StatusOK, workspace)
}

// deviceWorkbench 沿用账户会话验证，只读取账户所属设备，并补充真实控制连接与完整访问地址。
func (s *Server) deviceWorkbench(w http.ResponseWriter, r *http.Request, user domain.User) {
	workspace, err := s.service.Store.DeviceWorkspace(r.Context(), user.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	for index := range workspace.Items {
		workspace.Items[index] = s.service.TunnelView(workspace.Items[index])
	}
	workspace.Connected = s.service.Engine != nil && s.service.Engine.Online(workspace.DeviceID)
	s.json(w, http.StatusOK, workspace)
}

// health 供客户端诊断管理入口与数据库就绪状态，不返回账户、设备、目录或配置信息。
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if err := s.service.Store.Ping(ctx); err != nil {
		s.json(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	s.json(w, http.StatusOK, map[string]string{"status": "ok"})
}
