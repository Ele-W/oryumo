package desktopnet

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// DeviceWorkspace 只向已绑定来源发送设备令牌，不接受界面传入的 URL 或设备标识。
// HTTP 客户端沿用证书校验、禁止重定向和响应大小限制，原始网络错误不会回传界面。
func DeviceWorkspace(ctx context.Context, profile Profile, token string) (domain.DeviceWorkspace, error) {
	profile, err := Normalize(profile)
	if err != nil {
		return domain.DeviceWorkspace{}, err
	}
	client, err := HTTP(profile)
	if err != nil {
		return domain.DeviceWorkspace{}, err
	}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, profile.Server+"/api/v2/agent/tunnels", nil)
	if err != nil {
		return domain.DeviceWorkspace{}, errors.New("隧道工作台请求无效")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return domain.DeviceWorkspace{}, errors.New("无法读取隧道，请运行一键诊断检查服务器连接")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return domain.DeviceWorkspace{}, errors.New("服务端尚不支持隧道工作台，请同步升级服务端")
	case http.StatusUnauthorized:
		return domain.DeviceWorkspace{}, errors.New("设备身份已失效或已撤销，请在服务端重新登记")
	case http.StatusForbidden:
		// 服务端暂停和凭据撤销需要不同处理，禁止提示用户反复重装或覆盖已有身份。
		return domain.DeviceWorkspace{}, errors.New("服务端已暂停设备连接或停用所属账号，请在服务端恢复连接许可")
	default:
		return domain.DeviceWorkspace{}, errors.New("服务端暂时无法提供隧道列表，请稍后重试")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, (120<<10)+1))
	if err != nil || len(data) > 120<<10 {
		return domain.DeviceWorkspace{}, errors.New("隧道列表读取失败或数据过大")
	}
	var workspace domain.DeviceWorkspace
	if json.Unmarshal(data, &workspace) != nil || workspace.DeviceID == "" {
		return domain.DeviceWorkspace{}, errors.New("服务端返回的隧道列表无效")
	}
	if workspace.Items == nil {
		workspace.Items = []domain.Tunnel{}
	}
	return workspace, nil
}
