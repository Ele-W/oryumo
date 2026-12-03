package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// ConnectWithKey 将一次性设备密钥交给独立后台兑换；桌面端不获取账户会话或设备令牌。
func (a *App) ConnectWithKey(profile desktopnet.Profile, key string) (localagent.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	profile, err := desktopnet.Normalize(profile)
	if err != nil {
		return localagent.Status{}, err
	}
	if err = a.ensureService(); err != nil {
		return localagent.Status{}, err
	}
	status, err := a.keyCall("bind", profile, key, false)
	if err != nil || status.DifferentAccount {
		return status, err
	}
	a.settings = profile
	// 连接配置只保存公开地址和 CA；后台单独使用 DPAPI 保存设备身份。
	data, _ := json.Marshal(profile)
	if err = os.WriteFile(filepath.Join(a.dir, "connection.json"), data, 0600); err != nil {
		return status, errors.New("设备已接入，但公开连接设置保存失败，请检查目录权限")
	}
	return status, nil
}

// DeviceAction 只允许当前设备的有限连接操作；管理账户与隧道 CRUD 均留在 Web 控制台。
func (a *App) DeviceAction(operation string, confirm bool) (localagent.Status, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch operation {
	case "status", "start", "pause", "shutdown":
	case "forget":
		if !confirm {
			return localagent.Status{}, errors.New("请先确认移除本机密钥")
		}
	default:
		return localagent.Status{}, errors.New("不支持的设备连接操作")
	}
	if err := a.ensureService(); err != nil {
		return localagent.Status{}, err
	}
	return a.keyCall(operation, a.settings, "", confirm)
}

// keyCall 的管道由当前 OS 用户 ACL 保护，响应始终只包含脱敏后的本机连接状态。
func (a *App) keyCall(operation string, profile desktopnet.Profile, key string, confirm bool) (localagent.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	response, err := localagent.Call(ctx, a.dir, localagent.Request{Operation: "key-" + operation, Profile: profile, EnrollmentCode: key, ConfirmReset: confirm})
	if err != nil {
		return localagent.Status{}, err
	}
	if response.Error != "" {
		return localagent.Status{}, errors.New(response.Error)
	}
	return response.Status, nil
}
