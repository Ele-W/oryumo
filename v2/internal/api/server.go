// Package api 提供同源管理 API；独立入口不会将旧版管理会话视为 V2 身份。
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

// Config 明确外部访问来源和 Cookie 安全属性，不信任客户端转发头。
type Config struct {
	Origin       string
	SecureCookie bool
	WebDir       string
	// ClientProfile 由部署入口提供公开通道与证书，管理地址始终绑定当前可信来源。
	ClientProfile *desktopnet.Profile
}

// Server 持有有界登录限速器；不保存任何原始密码或设备凭据。
type Server struct {
	service   *application.Service
	config    Config
	mux       *http.ServeMux
	mu        sync.Mutex
	attempts  map[string]attempt
	dummyHash []byte
}

// attempt 使用固定窗口；同一 IP 的用户名变化不会重置计数。
type attempt struct {
	count int
	until time.Time
}

// New 只注册已经实现的接口；接入配置随创建设备和重新签发登记码响应提供。
func New(service *application.Service, cfg Config) (*Server, error) {
	u, err := url.Parse(cfg.Origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return nil, errors.New("外部来源必须为不带路径的 HTTP/HTTPS 地址")
	}
	if u.Scheme == "http" && cfg.SecureCookie {
		return nil, errors.New("HTTP 来源不能启用 Secure Cookie")
	}
	if u.Scheme == "https" && !cfg.SecureCookie {
		return nil, errors.New("HTTPS 来源必须启用 Secure Cookie")
	}
	if cfg.ClientProfile != nil {
		// 复制管理员参数，防止双管理入口共用指针时互相覆盖来源。
		profile := *cfg.ClientProfile
		profile.Server = cfg.Origin
		profile, err = desktopnet.Normalize(profile)
		if err != nil {
			return nil, err
		}
		if _, err = desktopnet.TLSConfig(profile); err != nil {
			return nil, err
		}
		cfg.ClientProfile = &profile
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("仅用于未知账户的等成本密码校验"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	s := &Server{service: service, config: cfg, mux: http.NewServeMux(), attempts: map[string]attempt{}, dummyHash: hash}
	s.mux.HandleFunc("GET /healthz", s.health)
	s.mux.HandleFunc("POST /api/v2/auth/login", s.login)
	s.mux.HandleFunc("POST /api/v2/devices/enroll", s.enroll)
	s.mux.HandleFunc("GET /api/v2/agent/identity", s.deviceIdentity)
	s.mux.HandleFunc("GET /api/v2/agent/tunnels", s.deviceKeyWorkbench)
	s.mux.HandleFunc("GET /api/v2/session", s.protected(s.session))
	s.mux.HandleFunc("POST /api/v2/auth/logout", s.protected(s.logout))
	s.mux.HandleFunc("GET /api/v2/devices", s.protected(s.devices))
	s.mux.HandleFunc("GET /api/v2/devices/{id}/tunnels", s.protected(s.deviceWorkbench))
	s.mux.HandleFunc("POST /api/v2/devices", s.protected(s.createDevice))
	s.mux.HandleFunc("POST /api/v2/devices/{id}/enrollment", s.protected(s.renewEnrollment))
	s.mux.HandleFunc("POST /api/v2/devices/{id}/revoke", s.protected(s.revokeDevice))
	s.mux.HandleFunc("GET /api/v2/tunnels", s.protected(s.tunnels))
	s.mux.HandleFunc("POST /api/v2/tunnels", s.protected(s.createTunnel))
	s.mux.HandleFunc("GET /api/v2/tunnels/{id}", s.protected(s.tunnel))
	s.mux.HandleFunc("PATCH /api/v2/tunnels/{id}", s.protected(s.updateTunnel))
	s.mux.HandleFunc("GET /api/v2/tunnels/{id}/revisions", s.protected(s.revisions))
	s.mux.HandleFunc("GET /api/v2/activity", s.protected(s.events))
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { s.fail(w, domain.ErrNotFound) })
	if cfg.WebDir != "" {
		s.mux.Handle("/", http.FileServer(http.Dir(cfg.WebDir)))
	}
	return s, nil
}

// ServeHTTP 强制管理请求来源、限制请求体并禁止缓存带个人数据的响应。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/healthz" {
		w.Header().Set("Cache-Control", "no-store")
		r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
		// 绑定公开 Host 防止 DNS 重绑定；反向代理应保留公开 Host。
		u, _ := url.Parse(s.config.Origin)
		if !strings.EqualFold(r.Host, u.Host) {
			s.writeError(w, 403, "origin_rejected", "请求来源不受信任")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != s.config.Origin {
			s.writeError(w, 403, "origin_rejected", "请求来源不受信任")
			return
		}
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			s.writeError(w, 403, "origin_rejected", "请从控制台内发起操作")
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// json 将响应统一编码为 UTF-8 JSON，业务层不直接操作 ResponseWriter。
func (s *Server) json(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("编码 API 响应失败：%v", err)
	}
}

// writeError 为前端提供稳定错误代码及可理解的中文原因。
func (s *Server) writeError(w http.ResponseWriter, status int, code, message string) {
	s.json(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// fail 不把 SQL、文件路径和原始凭据泄露给用户。
func (s *Server) fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		s.writeError(w, 404, "not_found", domain.ErrNotFound.Error())
	case errors.Is(err, domain.ErrInvalid):
		s.writeError(w, 400, "invalid_input", err.Error())
	case errors.Is(err, domain.ErrConflict):
		s.writeError(w, 409, "conflict", domain.ErrConflict.Error())
	case errors.Is(err, domain.ErrUnauthorized):
		s.writeError(w, 401, "unauthorized", domain.ErrUnauthorized.Error())
	case errors.Is(err, domain.ErrQuota):
		s.writeError(w, 409, "quota_exceeded", domain.ErrQuota.Error())
	default:
		log.Printf("管理 API 操作失败：%v", err)
		s.writeError(w, 500, "internal_error", "操作未完成，请稍后重试")
	}
}

// decode 拒绝额外字段及拼接 JSON，特别是 owner_user_id 和旧版特权字段。
func (s *Server) decode(w http.ResponseWriter, r *http.Request, value any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		s.writeError(w, 415, "json_required", "请使用 JSON 请求体")
		return false
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(value); err != nil {
		s.writeError(w, 400, "invalid_json", "请求内容无效、过大或包含未知字段")
		return false
	}
	if err = decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		s.writeError(w, 400, "invalid_json", "只允许一个 JSON 对象")
		return false
	}
	return true
}

// protected 从 Cookie 推导当前账户；写操作额外验证与当前会话绑定的 CSRF 摘要。
func (s *Server) protected(next func(http.ResponseWriter, *http.Request, domain.User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("oryumo_v2_session")
		if err != nil {
			s.fail(w, domain.ErrUnauthorized)
			return
		}
		u, csrfHash, err := s.service.Store.Session(r.Context(), cookie.Value)
		if err != nil {
			s.fail(w, err)
			return
		}
		// 可选账户绑定头只用于防止浏览器跨标签页 Cookie 切换串台，绝不作为授权身份来源。
		if expected := r.Header.Get("X-ORYUMO-Account"); expected != "" && expected != u.ID {
			s.fail(w, domain.ErrUnauthorized)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			token := r.Header.Get("X-CSRF-Token")
			if token == "" || subtle.ConstantTimeCompare([]byte(auth.Digest(token)), []byte(csrfHash)) != 1 {
				s.writeError(w, 403, "csrf_rejected", "页面授权已过期，请刷新后重试")
				return
			}
		}
		next(w, r, u)
	}
}

// limited 每个来源每分钟最多十次凭据尝试；表满时拒绝新来源，防止内存无限增长。
func (s *Server) limited(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	key, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		key = r.RemoteAddr
	}
	key = r.URL.Path + ":" + key
	for k, v := range s.attempts {
		if now.After(v.until) {
			delete(s.attempts, k)
		}
	}
	v, ok := s.attempts[key]
	if !ok {
		if len(s.attempts) >= 4096 {
			return true
		}
		v.until = now.Add(time.Minute)
	}
	v.count++
	s.attempts[key] = v
	return v.count > 10
}

// cookie 使用 HttpOnly 会话 Cookie 和可读 CSRF Cookie；两者都绑定同源、同路径。
func (s *Server) cookie(w http.ResponseWriter, name, value string, httpOnly bool, age int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: httpOnly, Secure: s.config.SecureCookie, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

// login 固定执行 bcrypt 比较，未知账户和错误口令返回同一响应。
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if s.limited(r) {
		w.Header().Set("Retry-After", "60")
		s.writeError(w, 429, "rate_limited", "尝试过于频繁，请一分钟后重试")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	u, hash, lookupErr := s.service.Store.PasswordRecord(r.Context(), in.Username)
	if lookupErr != nil {
		hash = s.dummyHash
	}
	compareErr := bcrypt.CompareHashAndPassword(hash, []byte(in.Password))
	if lookupErr != nil || compareErr != nil {
		s.writeError(w, 401, "invalid_credentials", "用户名或密码不正确")
		return
	}
	token, err := auth.Secret()
	if err != nil {
		s.fail(w, err)
		return
	}
	csrf, err := auth.Secret()
	if err != nil {
		s.fail(w, err)
		return
	}
	// 登录时替换本浏览器旧会话，切换账户后旧 Cookie 不继续有效。
	if old, err := r.Cookie("oryumo_v2_session"); err == nil {
		if previous, _, err := s.service.Store.Session(r.Context(), old.Value); err == nil {
			if err = s.service.Store.Logout(r.Context(), previous.ID, old.Value); err != nil {
				s.fail(w, err)
				return
			}
		}
	}
	if err = s.service.Store.CreateSession(r.Context(), u.ID, token, csrf, time.Now().Add(12*time.Hour).Unix()); err != nil {
		s.fail(w, err)
		return
	}
	s.cookie(w, "oryumo_v2_session", token, true, 43200)
	s.cookie(w, "oryumo_v2_csrf", csrf, false, 43200)
	s.json(w, 200, map[string]any{"user": u})
}

// session 返回真实配额、入口策略和能力标记，前端无需推测引擎是否已连接。
func (s *Server) session(w http.ResponseWriter, r *http.Request, u domain.User) {
	s.json(w, 200, map[string]any{"user": u, "policy": s.service.Policy, "capabilities": map[string]bool{"engine": s.service.Engine != nil, "device_registration": true}})
}

// logout 只撤销网页登录；设备登记保持独立。
func (s *Server) logout(w http.ResponseWriter, r *http.Request, u domain.User) {
	c, _ := r.Cookie("oryumo_v2_session")
	if err := s.service.Store.Logout(r.Context(), u.ID, c.Value); err != nil {
		s.fail(w, err)
		return
	}
	s.cookie(w, "oryumo_v2_session", "", true, -1)
	s.cookie(w, "oryumo_v2_csrf", "", false, -1)
	w.WriteHeader(204)
}

// enroll 仅接受一次性登记码，不接受客户端指定设备或账户归属。
func (s *Server) enroll(w http.ResponseWriter, r *http.Request) {
	if s.limited(r) {
		w.Header().Set("Retry-After", "60")
		s.writeError(w, 429, "rate_limited", "登记尝试过于频繁，请稍后重试")
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !s.decode(w, r, &in) {
		return
	}
	if len(in.Code) != 64 {
		s.fail(w, domain.ErrUnauthorized)
		return
	}
	id, token, err := s.service.Store.Enroll(r.Context(), in.Code)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]string{"device_id": id, "device_token": token})
}

// deviceIdentity 只验证凭据，明确不提供用户资源读取或虚假心跳在线状态。
func (s *Server) deviceIdentity(w http.ResponseWriter, r *http.Request) {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") || len(header) != 71 {
		s.fail(w, domain.ErrUnauthorized)
		return
	}
	id, err := s.service.Store.DeviceIdentity(r.Context(), strings.TrimPrefix(header, "Bearer "))
	if err != nil {
		s.fail(w, err)
		return
	}
	s.json(w, 200, map[string]string{"device_id": id})
}
