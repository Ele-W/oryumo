package localagent

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// DiagnosticCheck 记录一次真实检查的结果与耗时，不将端口可达描述成业务验收成功。
type DiagnosticCheck struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Message  string `json:"message"`
	Duration int64  `json:"duration_ms"`
	TunnelID string `json:"tunnel_id,omitempty"`
}

// DiagnosticReport 只保留公开地址对应的结果，不包含设备令牌、Cookie 或证书私钥。
type DiagnosticReport struct {
	CheckedAt     int64             `json:"checked_at"`
	CheckedAtText string            `json:"checked_at_text"`
	Items         []DiagnosticCheck `json:"items"`
}

// workbenchBinding 复制当前受保护绑定，防止查询期间持有状态锁或复用界面提供的设备身份。
func (m *Manager) workbenchBinding() (*binding, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadError != "" {
		return nil, false, errors.New(m.loadError)
	}
	if m.bound == nil {
		return nil, false, nil
	}
	// 旧版经账号登记的设备同样持有独立设备凭据。工作台只使用该设备身份，
	// 不继承账号权限；换绑、删除身份和账号管理仍走原有独立权限检查。
	if (m.bound.Mode != "device_key" && m.bound.Mode != "") || !validSecret(m.bound.DeviceID) || !validSecret(m.bound.Token) {
		return nil, false, errors.New("本机设备身份不完整，请重新导入此设备的接入配置")
	}
	saved := *m.bound
	return &saved, m.connected, nil
}

// boundWorkspace 核对服务器回执中的设备与每条隧道，拒绝错误来源或损坏回执混入本机工作台。
func boundWorkspace(ctx context.Context, saved *binding) (domain.DeviceWorkspace, error) {
	workspace, err := desktopnet.DeviceWorkspace(ctx, saved.Profile, saved.Token)
	if err != nil {
		return workspace, err
	}
	if workspace.DeviceID != saved.DeviceID {
		return domain.DeviceWorkspace{}, errors.New("服务端返回了不匹配的设备身份")
	}
	for _, tunnel := range workspace.Items {
		if tunnel.DeviceID != saved.DeviceID || !validSecret(tunnel.ID) {
			return domain.DeviceWorkspace{}, errors.New("服务端返回了不属于本机的隧道")
		}
	}
	return workspace, nil
}

// handleWorkbench 将只读请求限制在当前用户绑定内；未接入时只允许诊断已保存的公开连接配置。
func (m *Manager) handleWorkbench(req Request) Response {
	saved, connected, err := m.workbenchBinding()
	if err != nil {
		return Response{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(m.ctx, 22*time.Second)
	defer cancel()
	if req.Operation == "key-request" {
		if saved == nil {
			return Response{Error: "请先使用设备密钥接入此电脑"}
		}
		reply, err := desktopnet.DeviceRequest(ctx, saved.Profile, saved.Token, req.Method, req.Path, req.Body)
		if err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Reply: &reply}
	}
	if req.Operation == "key-workspace" || req.Operation == "key-refresh" {
		if saved == nil {
			return Response{Error: "请先使用设备密钥接入此电脑"}
		}
		if req.Operation == "key-refresh" {
			// 手动刷新明确尝试恢复当前绑定；账号身份不参与，也不能更换或删除本机凭据。
			m.operation.Lock()
			m.start()
			m.operation.Unlock()
		}
		deadline := time.NewTimer(6 * time.Second)
		ticker := time.NewTicker(125 * time.Millisecond)
		defer deadline.Stop()
		defer ticker.Stop()
		var workspace domain.DeviceWorkspace
		var checked bool
		for {
			m.mu.Lock()
			ready := m.connected
			m.mu.Unlock()
			// 反向握手成功与服务端登记在线存在极短间隔，必须核对两端，不能使用启动前的远端快照。
			if !checked || ready {
				workspace, err = boundWorkspace(ctx, saved)
				if err != nil {
					return Response{Error: err.Error()}
				}
				checked = true
			}
			m.mu.Lock()
			if m.bound == nil || m.bound.DeviceID != saved.DeviceID || m.bound.Token != saved.Token {
				m.mu.Unlock()
				return Response{Error: "本机设备身份已变更，请重新刷新"}
			}
			status := Status{Bound: true, Running: m.running, Connected: m.connected, Error: m.lastError}
			m.mu.Unlock()
			if req.Operation != "key-refresh" || (status.Connected && workspace.Connected) || !status.Running {
				return Response{Status: status, Workspace: &workspace}
			}
			select {
			case <-ticker.C:
			case <-deadline.C:
				return Response{Status: status, Workspace: &workspace}
			case <-ctx.Done():
				return Response{Error: "恢复连接超时，请检查网络、服务器地址和连接许可"}
			}
		}
	}
	if req.TunnelID != "" && !validSecret(req.TunnelID) {
		return Response{Error: "诊断隧道标识无效"}
	}
	profile := req.Profile
	if saved != nil {
		profile = saved.Profile
	}
	profile, err = desktopnet.Normalize(profile)
	if err != nil {
		return Response{Error: err.Error()}
	}
	report := diagnose(ctx, profile, saved, connected, req.TunnelID)
	return Response{Diagnostics: &report}
}

// timedCheck 为每个网络阶段设置独立超时，并把耗时记录为检查用时而非虚构的网络延迟。
func timedCheck(ctx context.Context, id, title string, check func(context.Context) (string, string)) DiagnosticCheck {
	start := time.Now()
	step, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	status, message := check(step)
	return DiagnosticCheck{ID: id, Title: title, Status: status, Message: message, Duration: time.Since(start).Milliseconds()}
}

// connectionError 用固定中文说明常见网络和证书问题，不回显含凭据的底层请求信息。
func connectionError(err error) string {
	var authority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var network net.Error
	switch {
	case errors.As(err, &authority):
		return "证书不受信任，请填写对应的私有 CA 根证书"
	case errors.As(err, &hostname):
		return "证书与连接地址不匹配，请使用证书包含的域名或 IP"
	case errors.As(err, &invalid):
		return "证书无效或已过期，请检查证书与系统时间"
	case errors.As(err, &network) && network.Timeout():
		return "连接超时，请检查网络、防火墙和监听端口"
	default:
		return "连接失败，请核对地址、端口及服务是否启动"
	}
}

// diagnose 依次检查管理连接和 Agent TLS，再并发探测当前设备隧道目标，不修改任何期望配置。
func diagnose(ctx context.Context, profile desktopnet.Profile, saved *binding, connected bool, tunnelID string) DiagnosticReport {
	now := time.Now()
	report := DiagnosticReport{CheckedAt: now.Unix(), CheckedAtText: now.Format("2006-01-02 15:04:05"), Items: []DiagnosticCheck{}}
	address, _ := url.Parse(profile.Server)
	report.Items = append(report.Items, timedCheck(ctx, "dns", "服务器地址解析", func(step context.Context) (string, string) {
		if net.ParseIP(address.Hostname()) != nil {
			return "passed", "使用 IP 地址，无需 DNS 解析"
		}
		if _, err := net.DefaultResolver.LookupHost(step, address.Hostname()); err != nil {
			return "failed", "域名无法解析，请检查域名和本机 DNS 设置"
		}
		return "passed", "服务器域名解析成功"
	}))
	report.Items = append(report.Items, timedCheck(ctx, "management", "管理入口与证书", func(step context.Context) (string, string) {
		client, err := desktopnet.HTTP(profile)
		if err != nil {
			return "failed", err.Error()
		}
		defer client.CloseIdleConnections()
		request, _ := http.NewRequestWithContext(step, http.MethodGet, profile.Server+"/healthz", nil)
		response, err := client.Do(request)
		if err != nil {
			return "failed", connectionError(err)
		}
		defer response.Body.Close()
		var health struct {
			Status string `json:"status"`
		}
		if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&health) != nil || health.Status != "ok" {
			return "failed", fmt.Sprintf("服务端健康检查未通过（HTTP %d），请核对管理地址与公开来源", response.StatusCode)
		}
		if address.Scheme == "http" {
			return "warning", "管理入口可用；当前使用 HTTP，登记请求未加密"
		}
		return "passed", "HTTPS 入口可用，证书校验通过"
	}))
	report.Items = append(report.Items, timedCheck(ctx, "agent", "Agent 通道连接", func(step context.Context) (string, string) {
		dialer := &net.Dialer{}
		var connection net.Conn
		var err error
		if profile.InsecureLoopback {
			connection, err = dialer.DialContext(step, "tcp", profile.Bridge)
		} else {
			config, configErr := desktopnet.TLSConfig(profile)
			if configErr != nil {
				return "failed", configErr.Error()
			}
			connection, err = (&tls.Dialer{NetDialer: dialer, Config: config}).DialContext(step, "tcp", profile.Bridge)
		}
		if err != nil {
			return "failed", connectionError(err)
		}
		connection.Close()
		if profile.InsecureLoopback {
			return "warning", "本机开发通道可连接，使用回环明文模式"
		}
		return "passed", "Agent 端口可连接，TLS 证书校验通过"
	}))
	if saved == nil {
		report.Items = append(report.Items, DiagnosticCheck{ID: "identity", Title: "设备身份与隧道", Status: "skipped", Message: "接入设备后可继续检查身份、隧道状态和本机目标端口"})
		return report
	}
	var workspace domain.DeviceWorkspace
	report.Items = append(report.Items, timedCheck(ctx, "identity", "设备身份与隧道", func(step context.Context) (string, string) {
		var err error
		workspace, err = boundWorkspace(step, saved)
		if err != nil {
			return "failed", err.Error()
		}
		if !connected {
			return "warning", "设备身份有效；后台当前未建立控制连接，请检查是否已暂停"
		}
		return "passed", fmt.Sprintf("设备身份有效，已读取 %d 条本机隧道", len(workspace.Items))
	}))
	if workspace.DeviceID == "" {
		return report
	}
	// 服务端也确认控制连接存在后，才把配置生效与目标可达组合为正常隧道结果。
	connected = connected && workspace.Connected
	tunnels := []domain.Tunnel{}
	for _, tunnel := range workspace.Items {
		if tunnelID == "" || tunnel.ID == tunnelID {
			tunnels = append(tunnels, tunnel)
		}
	}
	if len(tunnels) == 0 {
		message := "当前设备尚未配置隧道，请在服务端添加"
		status := "skipped"
		if tunnelID != "" {
			message, status = "指定隧道已移除或不属于当前设备，请刷新工作台", "failed"
		}
		report.Items = append(report.Items, DiagnosticCheck{ID: "targets", Title: "本机目标服务", Status: status, Message: message})
		return report
	}
	// 最多同时探测八个已配置目标，结果按工作台顺序保存，避免慢端口拖住全部界面操作。
	checks := make([]DiagnosticCheck, len(tunnels))
	gate := make(chan struct{}, 8)
	var wait sync.WaitGroup
	for index, tunnel := range tunnels {
		wait.Go(func() {
			select {
			case gate <- struct{}{}:
				defer func() { <-gate }()
			case <-ctx.Done():
				checks[index] = DiagnosticCheck{ID: "target-" + tunnel.ID, Title: tunnel.Name, Status: "failed", Message: "本轮诊断已超时，请单独诊断此隧道", TunnelID: tunnel.ID}
				return
			}
			check := timedCheck(ctx, "target-"+tunnel.ID, tunnel.Name+" · 本机目标", func(step context.Context) (string, string) {
				connection, err := (&net.Dialer{}).DialContext(step, "tcp", tunnel.Target)
				if err != nil {
					return "failed", tunnel.Target + " 不可连接，请检查本机服务、目标地址或防火墙"
				}
				connection.Close()
				if !tunnel.Enabled || tunnel.State != "running" || tunnel.AppliedVersion != tunnel.Version || !connected {
					return "warning", tunnel.Target + " 端口可达；隧道未运行或配置尚未生效，请核对工作台状态"
				}
				return "passed", tunnel.Target + " 端口可达，隧道配置已生效；业务访问请通过快捷入口验证"
			})
			check.TunnelID = tunnel.ID
			checks[index] = check
		})
	}
	wait.Wait()
	report.Items = append(report.Items, checks...)
	return report
}
