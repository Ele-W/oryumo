package api

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestDeviceWorkbenchIsolation 使用真实账户、设备、数据库和 HTTP 验证设备只读权限。
func TestDeviceWorkbenchIsolation(t *testing.T) {
	f := newFixture(t)
	f.login()
	deviceA, codeA := f.device(f.a, "工作台设备 A")
	deviceOther, _ := f.device(f.a, "同账户其他设备")
	deviceB, codeB := f.device(f.b, "其他账户设备")
	bare := &http.Client{}
	tokenA := f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": codeA}, 200)["device_token"].(string)
	tokenB := f.expect(bare, "POST", "/devices/enroll", map[string]string{"code": codeB}, 200)["device_token"].(string)
	own := f.expect(f.a, "POST", "/tunnels", input(deviceA, 20000), 201)
	f.expect(f.a, "POST", "/tunnels", input(deviceOther, 20001), 201)
	f.expect(f.b, "POST", "/tunnels", input(deviceB, 20002), 201)
	// 账户模式也只返回指定设备的列表，其他账户的相同设备标识必须返回统一的不存在响应。
	accountWorkspace := f.expect(f.a, "GET", "/devices/"+deviceA+"/tunnels", nil, http.StatusOK)
	if len(accountWorkspace["items"].([]any)) != 1 {
		t.Fatal("账户工作台混入同账户其他设备的隧道")
	}
	f.expect(f.b, "GET", "/devices/"+deviceA+"/tunnels", nil, http.StatusNotFound)
	// 查询参数不能改变读取归属，持有账户 Cookie 也不能替代工作台的设备凭据。
	f.expect(f.a, "GET", "/agent/tunnels", nil, http.StatusUnauthorized)
	read := func(token, path string, want int) domain.DeviceWorkspace {
		t.Helper()
		request, _ := http.NewRequest(http.MethodGet, f.server.URL+"/api/v2"+path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := bare.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		if response.StatusCode != want {
			t.Fatalf("工作台状态错误：%d", response.StatusCode)
		}
		if strings.Contains(string(body), tokenA) || strings.Contains(string(body), tokenB) {
			t.Fatal("设备令牌泄露到工作台响应")
		}
		var workspace domain.DeviceWorkspace
		if want == http.StatusOK && json.Unmarshal(body, &workspace) != nil {
			t.Fatal("工作台响应无效")
		}
		return workspace
	}
	workspace := read(tokenA, "/agent/tunnels?device_id="+deviceB+"&owner_user_id=other", http.StatusOK)
	if workspace.DeviceID != deviceA || len(workspace.Items) != 1 || workspace.Items[0].ID != own["id"] || workspace.Items[0].AccessURL == "" {
		t.Fatal("设备工作台读到了其他设备或遗漏访问地址")
	}
	workspace = read(tokenB, "/agent/tunnels", http.StatusOK)
	if workspace.DeviceID != deviceB || len(workspace.Items) != 1 || workspace.Items[0].DeviceID != deviceB {
		t.Fatal("其他账户设备隔离失败")
	}
	// 设备凭据新增只读入口后，依然不能访问账户隧道管理接口。
	read(tokenA, "/tunnels", http.StatusUnauthorized)
	read(strings.Repeat("0", 64), "/agent/tunnels", http.StatusUnauthorized)
	f.expect(f.a, "POST", "/devices/"+deviceA+"/revoke", nil, http.StatusNoContent)
	read(tokenA, "/agent/tunnels", http.StatusUnauthorized)
}
