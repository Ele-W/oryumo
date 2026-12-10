package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// TestRememberedDesktopLogin 用独立桌面目录、真实 DPAPI 和同一个服务端验证重开和远程撤销。
func TestRememberedDesktopLogin(t *testing.T) {
	ctx := context.Background()
	store, err := repository.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const pass = "测试登录八个字符"
	// 模拟管理员新开的客户端账号，首次桌面登录即可记住并同步。
	admin, err := store.CreateUser(ctx, "operator", "isolated-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.InitAdmin(ctx, admin.Username); err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateClient(ctx, admin.ID, "alice", pass, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.CreateDevice(ctx, owner.ID, "会议室电脑", "windows", 10); err != nil {
		t.Fatal(err)
	}
	service, err := application.New(store, domain.Policy{PublicHost: "127.0.0.1", DomainSuffix: "demo.localhost", PortMin: 20001, PortMax: 20009, DeviceLimit: 10, TunnelLimit: 12})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	handler, err := api.New(service, api.Config{Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	server.Start()
	defer server.Close()
	first := New(filepath.Join(t.TempDir(), "OryumoConnect-A"), nil)
	second := New(filepath.Join(t.TempDir(), "OryumoConnect-B"), nil)
	login := func(app *App, remember bool) {
		t.Helper()
		r, err := app.personalLogin(origin, "alice", pass, remember)
		if err != nil || r.Status != 200 {
			t.Fatal("桌面登录失败", r.Status, err)
		}
	}
	login(first, true)
	login(second, false)
	cipher, err := os.ReadFile(filepath.Join(first.dir, "OryumoConnect-Login", "device-binding.bin"))
	if err != nil || bytes.Contains(cipher, []byte(pass)) || bytes.Contains(cipher, []byte(first.client.SessionProof().CSRF)) {
		t.Fatal("凭据文件未正确加密", err)
	}
	first.ShutdownWindow()
	first = New(first.dir, nil)
	recovered, err := first.restorePersonal()
	if err != nil || recovered == nil || recovered.Response.Status != 200 {
		t.Fatal("重开未恢复", err)
	}
	devices, err := first.Request("GET", "/devices", "")
	if err != nil || devices.Status != 200 || !bytes.Contains([]byte(devices.Body), []byte("会议室电脑")) {
		t.Fatal("未恢复所属设备", err)
	}
	if saved, err := New(second.dir, nil).restorePersonal(); err != nil || saved != nil {
		t.Fatal("未勾选时仍在重开后登录", err)
	}
	// 第二台电脑只撤销第一台。被踢设备不能以旧票据恢复，重新输入密码可再次使用。
	logins, err := first.Request("GET", "/logins", "")
	var list struct{ Items []repository.LoginSession }
	if err != nil || json.Unmarshal([]byte(logins.Body), &list) != nil || len(list.Items) != 2 {
		t.Fatal("并行登录列表不正确", err)
	}
	for _, item := range list.Items {
		if item.Current {
			res, err := second.Request("DELETE", "/logins/"+item.ID, "")
			if err != nil || res.Status != 204 {
				t.Fatal("未能撤销所选设备", err)
			}
		}
	}
	first.ShutdownWindow()
	recovered, err = first.restorePersonal()
	if err != nil || recovered == nil || recovered.Response.Status != 401 {
		t.Fatal("已撤销的会话未提示重新登录", err)
	}
	if saved, err := first.restorePersonal(); err != nil || saved != nil {
		t.Fatal("未清理失效票据", err)
	}
	if r, err := second.Request("GET", "/session", ""); err != nil || r.Status != 200 {
		t.Fatal("其他设备会话受到影响", err)
	}
	login(first, true)
	if err = first.Logout(); err != nil {
		t.Fatal(err)
	}
	if saved, err := first.restorePersonal(); err != nil || saved != nil {
		t.Fatal("主动退出后仍然自动登录", err)
	}
	second.Logout()
}
