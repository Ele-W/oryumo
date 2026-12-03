package localagent

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// handleKey 的调用入口已持有操作锁，设备状态受当前 Windows 用户的管道 ACL 保护。
// 密钥模式不接受账户 ID 或会话证明，也不允许读取、覆盖旧账户模式下的绑定。
func (m *Manager) handleKey(req Request) Response {
	m.mu.Lock()
	saved, loadError := m.bound, m.loadError
	m.mu.Unlock()
	if saved != nil && saved.Mode != "device_key" {
		return Response{Status: Status{Bound: true, DifferentAccount: true}}
	}
	if loadError != "" {
		return Response{Error: loadError}
	}
	switch req.Operation {
	case "key-status":
	case "key-bind":
		if saved != nil {
			return Response{Error: "本机已保存设备密钥，请先移除本机密钥再更换"}
		}
		if err := m.bindKey(req.Profile, req.EnrollmentCode); err != nil {
			return Response{Error: err.Error()}
		}
	case "key-start":
		if saved == nil {
			return Response{Error: "请先输入服务端生成的设备密钥"}
		}
		m.start()
	case "key-pause":
		if err := m.stop(); err != nil {
			return Response{Error: err.Error()}
		}
	case "key-forget":
		if !req.ConfirmReset {
			return Response{Error: "请先确认停止连接并移除本机密钥"}
		}
		if err := m.reset(); err != nil {
			return Response{Error: err.Error()}
		}
	case "key-shutdown":
		if err := m.stop(); err != nil {
			return Response{Error: err.Error()}
		}
		go func() { time.Sleep(150 * time.Millisecond); m.shutdown() }()
	default:
		return Response{Error: "不支持的设备连接操作"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	status := Status{Bound: m.bound != nil, Running: m.running, Connected: m.connected, Error: m.lastError, Logs: append([]LogEntry{}, m.logs...)}
	if m.bound != nil {
		status.DeviceID = m.bound.DeviceID
	}
	return Response{Status: status}
}

// bindKey 仅兑换一次性设备密钥，沿用服务端既有设备归属，不创建账户或读取管理资源。
func (m *Manager) bindKey(profile desktopnet.Profile, code string) error {
	profile, err := desktopnet.Normalize(profile)
	if err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if !validSecret(code) {
		return errors.New("设备密钥格式无效，请粘贴服务端生成的完整密钥")
	}
	client, err := desktopnet.HTTP(profile)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	payload, _ := json.Marshal(map[string]string{"code": code})
	response, err := desktopnet.Call(client, profile, desktopnet.Proof{}, "POST", "/devices/enroll", string(payload), "")
	if err != nil {
		return errors.New("无法连接服务器，请检查服务器地址、网络和 CA 证书")
	}
	if response.Status != 200 {
		return errors.New("设备密钥已过期、已使用或已撤销，请在服务端重新生成")
	}
	var identity struct {
		DeviceID string `json:"device_id"`
		Token    string `json:"device_token"`
	}
	if json.Unmarshal([]byte(response.Body), &identity) != nil || !validSecret(identity.DeviceID) || !validSecret(identity.Token) {
		return errors.New("服务端返回的设备身份无效")
	}
	return m.saveBinding(&binding{Mode: "device_key", DeviceID: identity.DeviceID, Token: identity.Token, Profile: profile})
}

// validSecret 只检查固定长度十六进制格式，任何错误都不回显密钥内容。
func validSecret(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}
