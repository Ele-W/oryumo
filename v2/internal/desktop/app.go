// Package desktop 实现可测试的桌面用例，窗口只负责展示，不拥有后台隧道生命周期。
package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// App 对外绑定的方法不返回用户 Cookie、设备令牌或本机原始日志文件。
type App struct {
	mu     sync.Mutex
	dir    string
	client *desktopnet.Client
	// 用于精确删除本窗口保存的登录，不影响其他服务器的设备凭据。
	remembered []byte
	// 本机访问入口随当前办公账号的退出或切换一并关闭。
	privatePorts     map[string]*localAccess
	settings         desktopnet.Profile
	launch           func() error
	quit             func()
	copyText         func(string) error
	openConnection   func(ConnectionTarget) error
	windowExecutable string
	serversMu        sync.Mutex
	servers          map[string]*App
	launchServer     func(string) error
	serverLifecycle  sync.RWMutex
	serversStopped   atomic.Bool
	startupMu        sync.Mutex
}
type BootInfo struct {
	Profile             desktopnet.Profile `json:"profile"`
	Platform            string             `json:"platform"`
	Hostname            string             `json:"hostname"`
	BackgroundAvailable bool               `json:"background_available"`
}

// New 只读取公开连接设置，不加载任何未经授权的设备名、配置或历史。
func New(dir string, launch func() error) *App {
	a := &App{dir: dir, launch: launch, settings: desktopnet.Profile{Server: "http://127.0.0.1:8090", Bridge: "127.0.0.1:8025", InsecureLoopback: true}}
	if b, err := os.ReadFile(filepath.Join(dir, "connection.json")); err == nil {
		var p desktopnet.Profile
		if json.Unmarshal(b, &p) == nil {
			if p, err = desktopnet.Normalize(p); err == nil {
				a.settings = p
			}
		}
	}
	return a
}

// SetWindowHooks 从原生窗口生命周期注入，测试时无需启动 WebView。
func ConfigureWindow(a *App, quit func(), copy func(string) error) { a.quit = quit; a.copyText = copy }

func (a *App) Boot() BootInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	hostname, _ := os.Hostname()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := localagent.Call(ctx, a.dir, localagent.Request{Operation: "presence"})
	return BootInfo{Profile: a.settings, Platform: runtime.GOOS, Hostname: hostname, BackgroundAvailable: err == nil}
}

// Login 使用原生内存 CookieJar，网络失败时不会覆盖已经存在的后台绑定。
func (a *App) Login(profile desktopnet.Profile, username, password string) (desktopnet.Response, error) {
	return a.login(profile, username, password, true, false)
}

// 新工作台的账户来源与设备绑定独立，登录其他管理端不能覆盖已有 Agent 的连接参数。
func (a *App) login(profile desktopnet.Profile, username, password string, saveDeviceProfile, remember bool) (desktopnet.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clearClient()
	client, err := desktopnet.New(profile)
	if err != nil {
		return desktopnet.Response{}, err
	}
	input := map[string]any{"username": username, "password": password}
	if remember {
		input["remember"] = true
	}
	payload, _ := json.Marshal(input)
	res, err := desktopnet.Call(client.HTTP, client.Profile, desktopnet.Proof{}, "POST", "/auth/login", string(payload), "")
	if err != nil {
		return res, err
	}
	if res.Status != 200 {
		client.HTTP.CloseIdleConnections()
		return res, nil
	}
	identity, err := desktopnet.Call(client.HTTP, client.Profile, client.SessionProof(), "GET", "/session", "", "")
	if err != nil {
		client.HTTP.CloseIdleConnections()
		return identity, err
	}
	var session struct {
		User         domain.User `json:"user"`
		Capabilities struct {
			Remember bool `json:"desktop_remember"`
		} `json:"capabilities"`
	}
	if identity.Status != 200 || json.Unmarshal([]byte(identity.Body), &session) != nil || session.User.ID == "" {
		client.HTTP.CloseIdleConnections()
		return identity, errors.New("服务器没有确认当前登录账户")
	}
	client.Account = session.User.ID
	if session.User.MustChange || (remember && !session.Capabilities.Remember) {
		client.Request("POST", "/auth/logout", "")
		client.HTTP.CloseIdleConnections()
		if session.User.MustChange {
			return identity, errors.New("请先在 Web 控制台修改初始密码，再登录客户端")
		}
		return identity, errors.New("此服务端不支持桌面记住登录，请取消勾选或升级服务端")
	}
	if !saveDeviceProfile {
		if remember {
			err = a.saveRemembered(client)
		} else {
			err = localagent.ForgetLogin(a.dir, nil)
		}
		if err != nil {
			client.Request("POST", "/auth/logout", "")
			client.HTTP.CloseIdleConnections()
			return identity, err
		}
	}
	a.client = client
	if !saveDeviceProfile {
		return identity, nil
	}
	a.settings = client.Profile
	if err = os.MkdirAll(a.dir, 0700); err == nil {
		b, _ := json.Marshal(a.settings)
		os.WriteFile(filepath.Join(a.dir, "connection.json"), b, 0600)
	}
	return identity, nil
}

// Request 只暴露当前账户的固定 API 路径，前端不能任意代理本机网络请求。
func (a *App) Request(method, path, body string) (desktopnet.Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return desktopnet.Response{Status: 401, Body: `{"error":{"code":"unauthorized","message":"请先登录"}}`}, nil
	}
	res, err := a.client.Request(method, path, body)
	if res.Status == 401 {
		if a.remembered != nil {
			_ = localagent.ForgetLogin(a.dir, a.remembered)
		}
		a.clearClient()
	}
	return res, err
}

// Logout 撤销云端会话，但不停止独立 Agent；失败时保留重试能力。
func (a *App) Logout() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.remembered != nil {
		if err := localagent.ForgetLogin(a.dir, a.remembered); err != nil {
			return err
		}
	}
	if a.client == nil {
		return nil
	}
	res, err := a.client.Request("POST", "/auth/logout", "")
	if err != nil {
		return err
	}
	if res.Status != 204 && res.Status != 401 {
		return errors.New("退出登录未完成，请重试")
	}
	a.clearClient()
	return nil
}

// Local 根据真实服务器会话访问 IPC；未认证时不返回绑定账户的任何资源。
func (a *App) Local(operation string) (localagent.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return localagent.Status{}, errors.New("请先登录")
	}
	if operation != "status" && operation != "start" && operation != "pause" && operation != "detach" && operation != "shutdown" {
		return localagent.Status{}, errors.New("本机操作无效")
	}
	if err := a.ensureService(); err != nil {
		return localagent.Status{}, err
	}
	return a.call(operation, "")
}

// BindDevice 使用当前会话创建设备，再交给后台兑换；失败时撤销本次新建记录以释放配额。
func (a *App) BindDevice(name string) (localagent.Status, error) {
	return a.bindDevice(name, false)
}

// 个人工作台通过账户创建设备，再以设备密钥身份登记；退出账户后仍可查看本机连接。
func (a *App) bindDevice(name string, deviceKey bool) (localagent.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.client == nil {
		return localagent.Status{}, errors.New("请先登录")
	}
	if err := a.ensureService(); err != nil {
		return localagent.Status{}, err
	}
	status, err := a.call("status", "")
	if err != nil {
		return status, err
	}
	if status.Bound {
		if status.DifferentAccount {
			return status, errors.New("本机已绑定另一账户，请先解除或明确重置")
		}
		return status, errors.New("当前电脑已经接入")
	}
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	payload, _ := json.Marshal(map[string]string{"name": name, "platform": platform})
	res, err := a.client.Request("POST", "/devices", string(payload))
	if err != nil {
		return status, err
	}
	if res.Status != 201 {
		return status, errors.New("无法创建设备，请检查名称和配额")
	}
	var created struct {
		Device domain.Device   `json:"device"`
		Code   string          `json:"enrollment_code"`
		Config json.RawMessage `json:"client_config"`
	}
	if json.Unmarshal([]byte(res.Body), &created) != nil {
		return status, errors.New("设备响应无效")
	}
	if deviceKey {
		// 只接受当前管理来源签发的配置，通道可采用管理员配置的非默认端口。
		profile := a.client.Profile
		if len(created.Config) != 0 {
			var config clientconfig.Config
			config, err = clientconfig.Parse(bytes.NewReader(created.Config))
			if err == nil && (config.Profile.Server != profile.Server || config.EnrollmentCode != created.Code) {
				err = errors.New("服务端返回的接入配置与当前账户来源不匹配")
			}
			if err == nil {
				profile = config.Profile
			}
		}
		if err == nil {
			status, err = a.keyCall("bind", profile, created.Code, false)
		}
	} else {
		status, err = a.call("bind", created.Code)
	}
	if err != nil {
		a.client.Request("POST", "/devices/"+created.Device.ID+"/revoke", "")
	}
	return status, err
}

// ResetLocal 是明确的本机恢复操作，不修改旧账户服务端的设备归属。
func (a *App) ResetLocal(confirm bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !confirm {
		return errors.New("请先确认停止本机隧道并删除本机凭据")
	}
	if err := a.ensureService(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res, err := localagent.Call(ctx, a.dir, localagent.Request{Operation: "reset", ConfirmReset: true})
	if err != nil {
		return err
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}

// Copy 通过系统剪贴板复制，不依赖网页来源或浏览器权限提示。
func (a *App) Copy(text string) error {
	if len(text) > 16384 || a.copyText == nil {
		return errors.New("无法复制该内容")
	}
	return a.copyText(text)
}
func (a *App) CloseWindow() {
	if a.quit != nil {
		a.quit()
	}
}

// ShutdownWindow 只清除内存登录上下文，不撤销设备或终止后台进程。
func (a *App) ShutdownWindow() { a.mu.Lock(); defer a.mu.Unlock(); a.clearClient() }
func (a *App) clearClient() {
	clear(a.remembered)
	a.remembered = nil
	for _, entry := range a.privatePorts {
		entry.close()
	}
	a.privatePorts = nil
	if a.client != nil {
		a.client.HTTP.CloseIdleConnections()
	}
	a.client = nil
}

func (a *App) call(operation, code string) (localagent.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := localagent.Call(ctx, a.dir, localagent.Request{Operation: operation, Profile: a.client.Profile, Proof: a.client.SessionProof(), EnrollmentCode: code})
	if err != nil {
		return localagent.Status{}, err
	}
	if res.Error != "" {
		return localagent.Status{}, errors.New(res.Error)
	}
	return res.Status, nil
}

// ensureService 只启动产品同目录的 Agent；不执行来自服务器或前端输入的程序路径。
func (a *App) ensureService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err := localagent.Call(ctx, a.dir, localagent.Request{Operation: "presence"})
	cancel()
	if err == nil {
		return nil
	}
	if a.launch == nil {
		return errors.New("后台启动器不可用")
	}
	if err = a.launch(); err != nil {
		return err
	}
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		_, err = localagent.Call(ctx, a.dir, localagent.Request{Operation: "presence"})
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("后台服务没有就绪，请检查安装目录和运行权限")
}
