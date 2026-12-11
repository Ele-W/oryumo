package domain

// AccessActor 只由服务端验证后的会话、设备凭据和连接源地址构造，禁止从请求正文读取。
type AccessActor struct {
	AccountID string
	DeviceID  string
	IP        string
}

// AccessRule 为设备的额外访问授权；三类规则取并集，不授予修改资源的权限。
type AccessRule struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// DeviceAccess 使用独立版本防止两个管理员互相覆盖白名单。
type DeviceAccess struct {
	Version int64        `json:"version"`
	Rules   []AccessRule `json:"rules"`
}

// AccessDevice 是管理员配置白名单时使用的脱敏设备资料。
type AccessDevice struct {
	Device
	OwnerID   string `json:"owner_id"`
	OwnerName string `json:"owner_name"`
	// 管理总览一次返回已保存的规则与账号状态，避免前端把编辑草稿当作生效记录。
	OwnerActive bool         `json:"owner_active"`
	Access      DeviceAccess `json:"access"`
}

// SharedCatalog 只返回当前访问者获准使用的资源，管理权限仍通过原有归属接口判断。
type SharedCatalog struct {
	Devices []Device `json:"devices"`
	Items   []Tunnel `json:"items"`
}
