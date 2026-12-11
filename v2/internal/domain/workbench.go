package domain

// DeviceWorkspace 是服务端验证身份后返回的本设备工作台，不包含设备令牌或其他设备的配置。
type DeviceWorkspace struct {
	// 旧服务端缺少能力字段时，客户端必须保留草稿并提示升级，不盲目发布。
	Management    bool     `json:"management"`
	PrivateAccess bool     `json:"private_access"`
	Policy        *Policy  `json:"policy,omitempty"`
	DeviceID      string   `json:"device_id"`
	Items         []Tunnel `json:"items"`
	Connected     bool     `json:"connected"`
	CheckedAt     int64    `json:"checked_at"`
}
