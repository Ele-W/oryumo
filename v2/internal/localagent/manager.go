package localagent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/agent"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// binding 只持久化到当前系统用户的受保护凭据存储。
type binding struct {
	Mode     string             `json:"mode,omitempty"`
	Owner    string             `json:"owner"`
	DeviceID string             `json:"device_id"`
	Token    string             `json:"token"`
	Profile  desktopnet.Profile `json:"profile"`
}

// UpgradePauseFile 在程序更新后恢复各服务器原有暂停状态，读取后只消费一次。
const UpgradePauseFile = "upgrade-paused.once"

// Manager 不保存 UI Cookie；每次读取或控制私有资源都重新验证当前绑定账户。
type Manager struct {
	dir                string
	operation          sync.Mutex
	mu                 sync.Mutex
	bound              *binding
	running, connected bool
	generation         uint64
	cancel             context.CancelFunc
	done               chan struct{}
	logs               []LogEntry
	lastError          string
	loadError          string
	ctx                context.Context
	shutdown           context.CancelFunc
}

// NewManager 读取的设备凭据只用于后台联网，启动时不会复用任何 UI 登录授权。
func NewManager(ctx context.Context, dir string, shutdown context.CancelFunc) (*Manager, error) {
	return newManager(ctx, dir, shutdown, true)
}

func newManager(ctx context.Context, dir string, shutdown context.CancelFunc, resume bool) (*Manager, error) {
	if err := secureDirectory(dir); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, ctx: ctx, shutdown: shutdown, logs: []LogEntry{}}
	plain, err := readBinding(dir)
	if err == nil {
		var saved binding
		if json.Unmarshal(plain, &saved) != nil || len(saved.Token) != 64 || len(saved.DeviceID) != 64 || (saved.Mode != "device_key" && (saved.Mode != "" || saved.Owner == "")) {
			m.loadError = "本机绑定记录无效，请明确执行本地重置"
			return m, nil
		}
		if _, err := desktopnet.Normalize(saved.Profile); err != nil {
			m.loadError = "本机连接设置无效，请明确执行本地重置"
			return m, nil
		}
		m.bound = &saved
		if data, err := os.ReadFile(filepath.Join(dir, UpgradePauseFile)); err == nil && string(data) == "paused" {
			resume = false
			if err := os.Remove(filepath.Join(dir, UpgradePauseFile)); err != nil {
				return nil, err
			}
		}
		if resume {
			m.start()
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		m.loadError = "无法读取本机凭据，请检查系统凭据存储或明确执行本地重置"
	}
	return m, nil
}

// Handle 的公开 presence 只返回服务存在和是否绑定，不返回账户、设备名、状态和日志。
func (m *Manager) Handle(req Request) Response {
	// 诊断与工作台仅复制当前绑定，不在网络等待期间占用启停操作锁。
	if req.Operation == "key-workspace" || req.Operation == "key-diagnose" {
		return m.handleWorkbench(req)
	}
	if req.Operation == "presence" {
		m.mu.Lock()
		defer m.mu.Unlock()
		return Response{Status: Status{Bound: m.bound != nil || m.loadError != ""}}
	}
	m.operation.Lock()
	defer m.operation.Unlock()
	if req.Operation == "upgrade-shutdown" {
		// 同用户受限管道只交接进程生命周期。旧账户身份及其操作权限仍由既有绑定保护。
		if !req.ConfirmUpdate {
			return Response{Error: "请先确认安装更新"}
		}
		m.mu.Lock()
		status := Status{Bound: m.bound != nil, Running: m.running}
		loadError := m.loadError
		m.mu.Unlock()
		if loadError != "" {
			return Response{Error: loadError}
		}
		if err := m.stop(); err != nil {
			return Response{Error: err.Error()}
		}
		go func() { time.Sleep(150 * time.Millisecond); m.shutdown() }()
		return Response{Status: status}
	}
	if req.Operation == "reset" {
		if !req.ConfirmReset {
			return Response{Error: "本地重置必须明确确认将停止本机隧道"}
		}
		if err := m.reset(); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	}
	// 密钥模式受当前系统用户 IPC 权限保护；已有账户绑定继续要求服务器会话证明。
	if strings.HasPrefix(req.Operation, "key-") {
		return m.handleKey(req)
	}
	profile, err := desktopnet.Normalize(req.Profile)
	if err != nil {
		return Response{Error: err.Error()}
	}
	m.mu.Lock()
	saved := m.bound
	m.mu.Unlock()
	// 已绑定时只能向绑定服务器验证证明，不能用攻击者服务器伪造相同账户 ID。
	if saved != nil && (profile.Server != saved.Profile.Server || profile.Bridge != saved.Profile.Bridge || profile.CA != saved.Profile.CA || profile.InsecureLoopback != saved.Profile.InsecureLoopback) {
		return Response{Status: Status{Bound: true, DifferentAccount: true}}
	}
	user, err := desktopnet.Verify(profile, req.Proof)
	if err != nil {
		return Response{Error: err.Error()}
	}
	if m.loadError != "" {
		return Response{Error: m.loadError}
	}
	if saved != nil && saved.Owner != user.ID {
		return Response{Status: Status{Bound: true, DifferentAccount: true}}
	}
	switch req.Operation {
	case "status":
	case "bind":
		if saved != nil {
			return Response{Error: "本机已经绑定设备，请先解除或明确重置"}
		}
		if err = m.bind(profile, req.Proof, user.ID, req.EnrollmentCode); err != nil {
			return Response{Error: err.Error()}
		}
	case "start":
		if saved == nil {
			return Response{Error: "请先接入当前电脑"}
		}
		m.start()
	case "pause":
		if err = m.stop(); err != nil {
			return Response{Error: err.Error()}
		}
	case "detach":
		if saved != nil {
			client, err := desktopnet.HTTP(profile)
			if err != nil {
				return Response{Error: err.Error()}
			}
			defer client.CloseIdleConnections()
			res, err := desktopnet.Call(client, profile, req.Proof, "POST", "/devices/"+saved.DeviceID+"/revoke", "", user.ID)
			if err != nil {
				return Response{Error: err.Error()}
			}
			if res.Status != 204 {
				return Response{Error: "服务端解除未完成，请保持登录后重试"}
			}
		}
		if err = m.reset(); err != nil {
			return Response{Error: err.Error()}
		}
	case "shutdown":
		if err = m.stop(); err != nil {
			return Response{Error: err.Error()}
		}
		go func() { time.Sleep(150 * time.Millisecond); m.shutdown() }()
	default:
		return Response{Error: "不支持的本机操作"}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	status := Status{Bound: m.bound != nil, Running: m.running, Connected: m.connected, Error: m.lastError, Logs: append([]LogEntry{}, m.logs...)}
	if m.bound != nil {
		status.DeviceID = m.bound.DeviceID
	}
	return Response{Status: status}
}

// bind 消费登记码后还要核对该设备确实属于当前会话，防止借另一账户的码错误标记归属。
func (m *Manager) bind(profile desktopnet.Profile, proof desktopnet.Proof, owner, code string) error {
	if len(code) != 64 {
		return errors.New("登记码无效")
	}
	client, err := desktopnet.HTTP(profile)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	b, _ := json.Marshal(map[string]string{"code": code})
	res, err := desktopnet.Call(client, profile, desktopnet.Proof{}, "POST", "/devices/enroll", string(b), "")
	if err != nil {
		return err
	}
	if res.Status != 200 {
		return errors.New("登记码已过期或被使用，请重新接入")
	}
	var enrolled struct {
		DeviceID string `json:"device_id"`
		Token    string `json:"device_token"`
	}
	if json.Unmarshal([]byte(res.Body), &enrolled) != nil || len(enrolled.Token) != 64 {
		return errors.New("登记响应无效")
	}
	devices, err := desktopnet.Call(client, profile, proof, "GET", "/devices", "", owner)
	if err != nil {
		return err
	}
	var list struct {
		Items []domain.Device `json:"items"`
	}
	if devices.Status != 200 || json.Unmarshal([]byte(devices.Body), &list) != nil {
		return errors.New("无法核对设备归属")
	}
	owned := false
	for _, d := range list.Items {
		if d.ID == enrolled.DeviceID && d.Status == "registered" {
			owned = true
		}
	}
	if !owned {
		return errors.New("设备登记码与当前账户不一致")
	}
	saved := &binding{Owner: owner, DeviceID: enrolled.DeviceID, Token: enrolled.Token, Profile: profile}
	return m.saveBinding(saved)
}

// saveBinding 共用当前平台的安全存储，密钥模式与账户模式都不写入明文设备令牌。
func (m *Manager) saveBinding(saved *binding) error {
	plain, _ := json.Marshal(saved)
	if err := writeBinding(m.dir, plain); err != nil {
		return err
	}
	m.mu.Lock()
	m.bound = saved
	m.logs = nil
	m.mu.Unlock()
	m.start()
	return nil
}

// start 仅启动独立的后台连接，不以窗口或 UI 登录会话的生命周期决定停止。
func (m *Manager) start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running || m.bound == nil {
		return
	}
	saved := *m.bound
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	m.done = make(chan struct{})
	done := m.done
	m.running = true
	m.connected = false
	m.lastError = ""
	m.generation++
	generation := m.generation
	m.appendLog("后台连接已启动")
	go func() {
		cfg, err := desktopnet.TLSConfig(saved.Profile)
		if saved.Profile.InsecureLoopback {
			cfg = nil
		}
		if err == nil {
			err = agent.Run(ctx, agent.Config{Bridge: saved.Profile.Bridge, Token: saved.Token, TLS: cfg, OnConnection: func(connected bool) {
				m.mu.Lock()
				defer m.mu.Unlock()
				if m.generation != generation {
					return
				}
				if m.connected != connected {
					if connected {
						m.appendLog("设备控制连接已建立")
					} else {
						m.appendLog("设备连接断开，正在重连")
					}
				}
				m.connected = connected
			}})
		}
		m.mu.Lock()
		if m.generation == generation {
			m.running = false
			m.connected = false
			if err != nil {
				m.lastError = "设备连接已停止，请检查凭据或服务器配置"
				m.appendLog(m.lastError)
			}
		}
		m.mu.Unlock()
		close(done)
	}()
}

// stop 等待目标连接退出，避免界面声称已暂停而后台仍在传输。
func (m *Manager) stop() error {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.cancel = nil
	m.generation++
	m.running = false
	m.connected = false
	m.appendLog("后台连接已暂停")
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.New("后台停止尚未确认，请重试")
		}
	}
	return nil
}

// reset 删除本机设备绑定，服务端设备保留原归属。
func (m *Manager) reset() error {
	if err := m.stop(); err != nil {
		return err
	}
	if err := deleteBinding(m.dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	m.mu.Lock()
	m.bound = nil
	m.logs = nil
	m.lastError = ""
	m.loadError = ""
	m.mu.Unlock()
	return nil
}

// appendLog 由状态锁保护，限制最多一百条，不记录目标、Cookie 或设备令牌。
func (m *Manager) appendLog(message string) {
	now := time.Now()
	m.logs = append(m.logs, LogEntry{Time: now.Unix(), DisplayTime: now.Format("2006-01-02 15:04:05"), Message: message})
	if len(m.logs) > 100 {
		m.logs = append([]LogEntry{}, m.logs[len(m.logs)-100:]...)
	}
}
