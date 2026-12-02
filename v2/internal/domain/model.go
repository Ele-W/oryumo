// Package domain 定义 V2 管理面的资源与公开错误，不依赖 HTTP 或旧版全局状态。
package domain

import "errors"

// 公开错误由 API 映射为固定响应，避免把数据库和凭据细节返回浏览器。
var (
	ErrNotFound     = errors.New("资源不存在或无权访问")
	ErrInvalid      = errors.New("输入不符合要求")
	ErrConflict     = errors.New("资源已变更或公开入口已被占用，请刷新后重试")
	ErrUnauthorized = errors.New("登录已失效，请重新登录")
	ErrQuota        = errors.New("已达到当前账户的资源配额")
)

// User 是独立账户；密码哈希只在仓储内部使用，不进入响应模型。
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// Device 表示账户所属设备；登记完成仅证明持有凭据，不代表已经联网。
type Device struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Platform  string `json:"platform"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
	Online    bool   `json:"online"`
}

// Tunnel 同时保留用户期望状态和应用阶段，禁止用保存成功冒充转发成功。
type Tunnel struct {
	ID             string `json:"id"`
	DeviceID       string `json:"device_id"`
	Name           string `json:"name"`
	Protocol       string `json:"protocol"`
	Target         string `json:"target"`
	PublicEndpoint string `json:"public_endpoint"`
	Enabled        bool   `json:"enabled"`
	Version        int64  `json:"version"`
	State          string `json:"state"`
	CreatedAt      int64  `json:"created_at"`
	AppliedVersion int64  `json:"applied_version"`
	LastError      string `json:"last_error"`
	AccessURL      string `json:"access_url"`
}

// TunnelInput 中不接受所有者字段，归属只能来自已经验证的会话。
type TunnelInput struct {
	DeviceID   string `json:"device_id"`
	Name       string `json:"name"`
	Protocol   string `json:"protocol"`
	Target     string `json:"target"`
	PublicPort int    `json:"public_port"`
	Subdomain  string `json:"subdomain"`
	Enabled    bool   `json:"enabled"`
}

// TunnelUpdate 首阶段只允许修改本地目标、名称和期望开关；更换入口留待引擎切换状态机实现。
type TunnelUpdate struct {
	Name    string `json:"name"`
	Target  string `json:"target"`
	Enabled bool   `json:"enabled"`
	Version int64  `json:"version"`
}

// Revision 是不可变配置快照，后续调和器只能按版本应用。
type Revision struct {
	Version   int64  `json:"version"`
	Snapshot  Tunnel `json:"snapshot"`
	CreatedAt int64  `json:"created_at"`
}

// AuditEvent 只记录动作及资源标识，不记录目标地址、密码和登记凭据。
type AuditEvent struct {
	ID         int64  `json:"id"`
	Action     string `json:"action"`
	ResourceID string `json:"resource_id"`
	CreatedAt  int64  `json:"created_at"`
}

// Policy 是管理员通过启动参数配置的全局入口策略，用户不能传入监听地址。
type Policy struct {
	PublicHost   string `json:"public_host"`
	DomainSuffix string `json:"domain_suffix"`
	PortMin      int    `json:"port_min"`
	PortMax      int    `json:"port_max"`
	DeviceLimit  int    `json:"device_limit"`
	TunnelLimit  int    `json:"tunnel_limit"`
	HTTPPort     int    `json:"http_port"`
}
