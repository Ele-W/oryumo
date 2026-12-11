// Package application 集中管理输入校验与入口策略，前端和 HTTP 层不能自行决定归属。
package application

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// Service 是管理用例入口，后续接入 Engine 时仍保留本层的资源校验。
type Service struct {
	// visitors 由同一服务的 HTTP 与 HTTPS 管理入口共享。
	visitors visitorSessions
	Store    *repository.Store
	Policy   domain.Policy
	Engine   engine.Engine
	Notify   func()
}

// 静态正则只编译一次；域名标签禁止点号，不能借输入逃出账户命名空间。
var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{2,47}$`)

// 草稿标识仅用于在当前账户内去重，服务器始终生成独立的隧道标识。
var draftKeyPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var labelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// Credentials 统一校验开户用户名及密码，密码长度按 Unicode 字符计算。
func Credentials(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return fmt.Errorf("%w：用户名需为 3–48 位字母、数字或 _.-", domain.ErrInvalid)
	}
	return validatePassword(password)
}

// validatePassword 在开户、重置和本人改密时复用同一正式密码规则。
func validatePassword(password string) error {
	if utf8.RuneCountInString(password) < 8 {
		return fmt.Errorf("%w：密码至少需要 8 个字符", domain.ErrInvalid)
	}
	return nil
}

// New 在启动时验证管理员配置，错误策略不允许带病运行。
func New(store *repository.Store, policy domain.Policy) (*Service, error) {
	if policy.HTTPPort == 0 {
		policy.HTTPPort = 80
	}
	if policy.HTTPPort < 1 || policy.HTTPPort > 65535 {
		return nil, errors.New("HTTP 公网端口无效")
	}
	if !hostname(policy.PublicHost) || policy.PortMin < 1024 || policy.PortMax > 65535 || policy.PortMin > policy.PortMax || policy.DeviceLimit < 1 || policy.TunnelLimit < 1 {
		return nil, errors.New("公开主机、端口范围或配额配置无效")
	}
	policy.DomainSuffix = strings.ToLower(strings.TrimSuffix(policy.DomainSuffix, "."))
	if policy.DomainSuffix != "" && (!hostname(policy.DomainSuffix) || net.ParseIP(policy.DomainSuffix) != nil || !strings.Contains(policy.DomainSuffix, ".") || len(policy.DomainSuffix) > 120) {
		return nil, errors.New("HTTP 域名后缀无效")
	}
	return &Service{Store: store, Policy: policy}, nil
}

// hostname 允许 IPv4、IPv6 和 ASCII 域名，不接受 URL、路径或端口。
func hostname(value string) bool {
	if net.ParseIP(value) != nil {
		return true
	}
	if len(value) == 0 || len(value) > 253 {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if !labelPattern.MatchString(strings.ToLower(label)) {
			return false
		}
	}
	return true
}

// name 统一限制中文名称的字符数，并拒绝不可见控制字符。
func name(value string) bool {
	if strings.TrimSpace(value) != value || utf8.RuneCountInString(value) < 1 || utf8.RuneCountInString(value) > 80 {
		return false
	}
	for _, r := range value {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// target 使用标准 host:port 格式，也接受带方括号的 IPv6；不接受 URL 和多个目标。
func target(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil || !hostname(host) {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

// CreateDevice 不接受任意平台值，便于后续能力协商与版本提示。
func (s *Service) CreateDevice(ctx context.Context, owner, nameValue, platform string) (domain.Device, string, error) {
	if !name(nameValue) {
		return domain.Device{}, "", fmt.Errorf("%w：设备名称需为 1–80 个可见字符", domain.ErrInvalid)
	}
	switch platform {
	case "windows", "macos", "linux", "other":
	default:
		return domain.Device{}, "", domain.ErrInvalid
	}
	return s.Store.CreateDevice(ctx, owner, nameValue, platform, s.Policy.DeviceLimit)
}

// CreateTunnel 从管理员策略构造入口，不能由用户传入完整公网地址或所有者。
func (s *Service) CreateTunnel(ctx context.Context, owner string, in domain.TunnelInput, deviceToken ...string) (domain.Tunnel, error) {
	if !name(in.Name) || !target(in.Target) || len(in.DeviceID) != 64 || (in.RequestID != "" && !draftKeyPattern.MatchString(in.RequestID)) {
		return domain.Tunnel{}, fmt.Errorf("%w：请检查名称、设备与本地目标（主机:端口）", domain.ErrInvalid)
	}
	var endpoint string
	switch in.Protocol {
	case "tcp":
		// 零表示由仓储在创建事务中分配，显式端口仍需校验服务器策略。
		if (in.PublicPort != 0 && (in.PublicPort < s.Policy.PortMin || in.PublicPort > s.Policy.PortMax)) || in.Subdomain != "" {
			return domain.Tunnel{}, fmt.Errorf("%w：端口必须来自服务器允许范围", domain.ErrInvalid)
		}
		endpoint = net.JoinHostPort(s.Policy.PublicHost, strconv.Itoa(in.PublicPort))
	case "http":
		if (in.Subdomain != "" && !labelPattern.MatchString(in.Subdomain)) || in.PublicPort != 0 {
			return domain.Tunnel{}, fmt.Errorf("%w：尚未配置 HTTP 域名后缀，或子域名格式错误", domain.ErrInvalid)
		}
		// 完整账户标识拆成两个 DNS 标签，既保持命名空间唯一，也符合单标签 63 字符限制。
		if len(owner) != 64 {
			return domain.Tunnel{}, domain.ErrInvalid
		}
		if in.Subdomain != "" && s.Policy.DomainSuffix != "" {
			endpoint = in.Subdomain + "." + owner[:32] + "." + owner[32:] + "." + s.Policy.DomainSuffix
		}
	default:
		return domain.Tunnel{}, fmt.Errorf("%w：首阶段仅接受 TCP 和 HTTP 配置", domain.ErrInvalid)
	}
	t, err := s.Store.CreateTunnel(ctx, owner, in, endpoint, s.Policy, deviceToken...)
	if err == nil && s.Notify != nil {
		s.Notify()
	}
	return t, err
}

// UpdateTunnel 更换公开入口的操作尚未开放，避免提前释放原有预留。
func (s *Service) UpdateTunnel(ctx context.Context, owner, id string, in domain.TunnelUpdate, deviceToken ...string) (domain.Tunnel, error) {
	if !name(in.Name) || !target(in.Target) || in.Version < 1 {
		return domain.Tunnel{}, fmt.Errorf("%w：请检查名称、目标地址与配置版本", domain.ErrInvalid)
	}
	t, err := s.Store.UpdateTunnel(ctx, owner, id, in, deviceToken...)
	if err == nil {
		if !in.Enabled && s.Engine != nil {
			s.Engine.StopTunnel(id)
		}
		if s.Notify != nil {
			s.Notify()
		}
	}
	return t, err
}

// RenewEnrollment 在返回新的一次性密钥前，收回原身份占用的控制与数据连接。
func (s *Service) RenewEnrollment(ctx context.Context, owner, id string) (string, error) {
	code, err := s.Store.RenewEnrollment(ctx, owner, id)
	if err == nil {
		s.refreshDeviceAccess(id)
	}
	return code, err
}

// SetDevicePaused 在数据库提交后同步执行连接许可变更，保留所有隧道的期望状态。
func (s *Service) SetDevicePaused(ctx context.Context, owner, id string, paused bool) error {
	if err := s.Store.SetDevicePaused(ctx, owner, id, paused); err != nil {
		return err
	}
	s.refreshDeviceAccess(id)
	return nil
}

// RevokeDevice 先完成持久化撤销，再同步断开对应控制与数据连接。
func (s *Service) RevokeDevice(ctx context.Context, owner, id string) error {
	if err := s.Store.RevokeDevice(ctx, owner, id); err != nil {
		return err
	}
	s.refreshDeviceAccess(id)
	return nil
}

// DeleteDevice 提交资源删除后同步收回控制连接和转发入口，再返回成功。
func (s *Service) DeleteDevice(ctx context.Context, owner, id string) error {
	if err := s.Store.DeleteDevice(ctx, owner, id); err != nil {
		return err
	}
	s.refreshDeviceAccess(id)
	return nil
}

// refreshDeviceAccess 使设备权限变更立即作用于在线会话，并唤醒调和器更新隧道运行回执。
func (s *Service) refreshDeviceAccess(id string) {
	if s.Engine != nil {
		s.Engine.DisconnectUnauthorizedDevice(id)
	}
	if s.Notify != nil {
		s.Notify()
	}
}

// TunnelView 补充用户可以复制的完整访问地址，HTTP 公网端口可与内部监听不同。
func (s *Service) TunnelView(t domain.Tunnel) domain.Tunnel {
	if t.Private {
		// 私密资源的保留端口不能作为快捷入口。
		t.PublicEndpoint, t.AccessURL = "", ""
		return t
	}
	if t.Protocol == "http" {
		host := t.PublicEndpoint
		if s.Policy.HTTPPort != 80 {
			host = net.JoinHostPort(host, strconv.Itoa(s.Policy.HTTPPort))
		}
		t.AccessURL = "http://" + host
	} else {
		t.AccessURL = t.PublicEndpoint
	}
	return t
}
