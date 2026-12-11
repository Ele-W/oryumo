package desktop

import (
	"context"
	"errors"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// workbenchBackground 只在选择和启动后台时持有生命周期锁，网络检查不会拖住退出或暂停。
func (a *App) workbenchBackground(serverID string) (string, desktopnet.Profile, error) {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	if a.serversStopped.Load() {
		return "", desktopnet.Profile{}, errors.New("后台已停止，请重新打开客户端恢复连接")
	}
	child := a
	if serverID != "" {
		record, err := a.findServer(serverID)
		if err != nil {
			return "", desktopnet.Profile{}, err
		}
		child = a.serverApp(record)
	}
	child.mu.Lock()
	err := child.ensureService()
	profile := child.settings
	child.mu.Unlock()
	if err != nil {
		return "", desktopnet.Profile{}, err
	}
	return child.dir, profile, nil
}

// workbenchCall 依据服务器记录选择后台，空标识兼容已有单连接数据，不复用其他服务器身份。
func (a *App) workbenchCall(serverID, operation, tunnelID string) (localagent.Response, error) {
	dir, profile, err := a.workbenchBackground(serverID)
	if err != nil {
		return localagent.Response{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	response, err := localagent.Call(ctx, dir, localagent.Request{Operation: operation, Profile: profile, TunnelID: tunnelID})
	if err != nil {
		return response, err
	}
	if response.Error != "" {
		return response, errors.New(response.Error)
	}
	return response, nil
}

// GetTunnelWorkspace 从后台读取经过设备身份核对的列表，长期设备凭据不会进入前端。
func (a *App) GetTunnelWorkspace(serverID string) (domain.DeviceWorkspace, error) {
	response, err := a.workbenchCall(serverID, "key-workspace", "")
	if err != nil {
		return domain.DeviceWorkspace{}, err
	}
	if response.Workspace == nil {
		return domain.DeviceWorkspace{}, errors.New("后台版本尚不支持隧道工作台，请退出并更新完整客户端包")
	}
	return *response.Workspace, nil
}

// deviceRequest 将窗口请求送到选定来源的用户后台，窗口无法读取或替换设备凭据。
func (a *App) deviceRequest(serverID, method, path, body string) (desktopnet.Response, error) {
	dir, _, err := a.workbenchBackground(serverID)
	if err != nil {
		return desktopnet.Response{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	res, err := localagent.Call(ctx, dir, localagent.Request{Operation: "key-request", Method: method, Path: path, Body: body})
	if err != nil {
		return desktopnet.Response{}, err
	}
	if res.Error != "" {
		return desktopnet.Response{}, errors.New(res.Error)
	}
	if res.Reply == nil {
		return desktopnet.Response{}, errors.New("后台版本尚不支持免账号管理，请更新完整安装包")
	}
	return *res.Reply, nil
}

// RunDiagnostics 只接受当前设备隧道标识；留空时检查当前配置及其全部隧道。
func (a *App) RunDiagnostics(serverID, tunnelID string) (localagent.DiagnosticReport, error) {
	response, err := a.workbenchCall(serverID, "key-diagnose", tunnelID)
	if err != nil {
		return localagent.DiagnosticReport{}, err
	}
	if response.Diagnostics == nil {
		return localagent.DiagnosticReport{}, errors.New("后台版本尚不支持诊断，请退出并更新完整客户端包")
	}
	return *response.Diagnostics, nil
}

// RunDiagnosticsDraft 允许接入前诊断尚未保存的地址；已有绑定始终由后台使用原绑定参数。
func (a *App) RunDiagnosticsDraft(serverID, tunnelID string, profile desktopnet.Profile) (localagent.DiagnosticReport, error) {
	dir, _, err := a.workbenchBackground(serverID)
	if err != nil {
		return localagent.DiagnosticReport{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 26*time.Second)
	defer cancel()
	response, err := localagent.Call(ctx, dir, localagent.Request{Operation: "key-diagnose", Profile: profile, TunnelID: tunnelID})
	if err != nil {
		return localagent.DiagnosticReport{}, err
	}
	if response.Error != "" {
		return localagent.DiagnosticReport{}, errors.New(response.Error)
	}
	if response.Diagnostics == nil {
		return localagent.DiagnosticReport{}, errors.New("后台版本尚不支持诊断，请更新完整客户端包")
	}
	return *response.Diagnostics, nil
}
