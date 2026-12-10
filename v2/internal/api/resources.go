package api

import (
	"net/http"
	"strconv"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// devices 列表由仓储直接按已认证账户读取。
func (s *Server) devices(w http.ResponseWriter, r *http.Request, u domain.User) {
	list, err := s.service.Store.Devices(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	if s.service.Engine != nil {
		for i := range list {
			list[i].Online = list[i].Status == "registered" && !list[i].ConnectionPaused && s.service.Engine.Online(list[i].ID)
		}
	}
	s.json(w, 200, map[string]any{"items": list})
}

// createDevice 仅在创建响应中显示短时登记码，不写入活动记录。
func (s *Server) createDevice(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	d, code, err := s.service.CreateDevice(r.Context(), u.ID, in.Name, in.Platform)
	if err != nil {
		s.fail(w, err)
		return
	}
	response := s.enrollmentResponse(code)
	response["device"] = d
	s.json(w, 201, response)
}

// renewEnrollment 为当前账户的设备换发一次性密钥，原有客户端需要重新登记。
func (s *Server) renewEnrollment(w http.ResponseWriter, r *http.Request, u domain.User) {
	code, err := s.service.RenewEnrollment(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, s.enrollmentResponse(code))
}

// deviceConnection 接收明确的目标状态；缺少 paused 时拒绝请求，避免意外恢复连接。
func (s *Server) deviceConnection(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in struct {
		Paused *bool `json:"paused"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if in.Paused == nil {
		s.fail(w, domain.ErrInvalid)
		return
	}
	if err := s.service.SetDevicePaused(r.Context(), u.ID, r.PathValue("id"), *in.Paused); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// enrollmentResponse 仅在签发时返回可下载文件，列表与日志不保留一次性接入密钥。
func (s *Server) enrollmentResponse(code string) map[string]any {
	response := map[string]any{"enrollment_code": code, "expires_in": 600}
	if s.config.ClientProfile != nil {
		response["client_config"] = clientconfig.New(*s.config.ClientProfile, code)
	}
	return response
}

// deleteDevice 只能删除当前会话所属设备，成功响应时该设备的在线连接已关闭。
func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request, u domain.User) {
	if err := s.service.DeleteDevice(r.Context(), u.ID, r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// revokeDevice 撤销凭据并保存隧道停用版本，事务失败时不返回成功。
func (s *Server) revokeDevice(w http.ResponseWriter, r *http.Request, u domain.User) {
	if err := s.service.RevokeDevice(r.Context(), u.ID, r.PathValue("id")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(204)
}

// tunnels 不返回任何其他账户资源或示例数据。
func (s *Server) tunnels(w http.ResponseWriter, r *http.Request, u domain.User) {
	list, err := s.service.Store.Tunnels(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range list {
		list[i] = s.service.TunnelView(list[i])
	}
	s.json(w, 200, map[string]any{"items": list})
}

// createTunnel 创建完成仅表示数据库保存成功，不意味着公网入口可以访问。
func (s *Server) createTunnel(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in domain.TunnelInput
	if !s.decode(w, r, &in) {
		return
	}
	t, err := s.service.CreateTunnel(r.Context(), u.ID, in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 201, s.service.TunnelView(t))
}

// tunnel 返回单条资源并携带当前版本 ETag，便于后续客户端缓存和冲突提示。
func (s *Server) tunnel(w http.ResponseWriter, r *http.Request, u domain.User) {
	t, err := s.service.Store.Tunnel(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("ETag", `"`+strconv.FormatInt(t.Version, 10)+`"`)
	s.json(w, 200, s.service.TunnelView(t))
}

// updateTunnel 请求体 version 为必填的乐观锁，旧版本返回 409。
func (s *Server) updateTunnel(w http.ResponseWriter, r *http.Request, u domain.User) {
	var in domain.TunnelUpdate
	if !s.decode(w, r, &in) {
		return
	}
	t, err := s.service.UpdateTunnel(r.Context(), u.ID, r.PathValue("id"), in)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, s.service.TunnelView(t))
}

// revisions 将历史查询保持在与详情一致的账户边界内。
func (s *Server) revisions(w http.ResponseWriter, r *http.Request, u domain.User) {
	list, err := s.service.Store.Revisions(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]any{"items": list})
}

// events 返回脱敏审计，当前阶段没有实时日志和 SSE 接口。
func (s *Server) events(w http.ResponseWriter, r *http.Request, u domain.User) {
	list, err := s.service.Store.Events(r.Context(), u.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]any{"items": list})
}
