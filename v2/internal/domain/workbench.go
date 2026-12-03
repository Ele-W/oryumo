package domain

// DeviceWorkspace 是账户授权后读取的单设备工作台，不包含设备令牌或其他设备的配置。
type DeviceWorkspace struct {
	DeviceID  string   `json:"device_id"`
	Items     []Tunnel `json:"items"`
	Connected bool     `json:"connected"`
	CheckedAt int64    `json:"checked_at"`
}
