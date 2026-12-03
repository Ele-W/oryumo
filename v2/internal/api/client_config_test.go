package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// TestEnrollmentClientConfig 检查配置与一次性码一致、重新签发使旧文件失效，以及列表不泄漏配置。
func TestEnrollmentClientConfig(t *testing.T) {
	f := newFixture(t)
	profile := desktopnet.Profile{Server: f.server.URL, Bridge: "127.0.0.1:8025", InsecureLoopback: true}
	f.server.Config.Handler.(*Server).config.ClientProfile = &profile
	f.login()
	created := f.expect(f.a, "POST", "/devices", map[string]string{"name": "导出设备", "platform": "windows"}, 201)
	read := func(response map[string]any) clientconfig.Config {
		data, _ := json.Marshal(response["client_config"])
		config, err := clientconfig.Parse(strings.NewReader(string(data)))
		if err != nil || config.Profile != profile || config.EnrollmentCode != response["enrollment_code"] {
			t.Fatal("导出参数与签发结果不一致", err)
		}
		return config
	}
	first := read(created)
	id := created["device"].(map[string]any)["id"].(string)
	// 沿用会话归属与 CSRF，其他账户不能重新签发可导入的设备文件。
	f.expect(f.b, "POST", "/devices/"+id+"/enrollment", nil, http.StatusNotFound)
	renewed := read(f.expect(f.a, "POST", "/devices/"+id+"/enrollment", nil, 200))
	if first.EnrollmentCode == renewed.EnrollmentCode {
		t.Fatal("重新生成未更换接入凭据")
	}
	f.expect(f.a, "POST", "/devices/enroll", map[string]string{"code": first.EnrollmentCode}, 401)
	f.expect(f.a, "POST", "/devices/enroll", map[string]string{"code": renewed.EnrollmentCode}, 200)
	f.expect(f.a, "POST", "/devices/enroll", map[string]string{"code": renewed.EnrollmentCode}, 401)
	for _, path := range []string{"/devices", "/activity"} {
		data, _ := json.Marshal(f.expect(f.a, "GET", path, nil, 200))
		if strings.Contains(string(data), "client_config") || strings.Contains(string(data), first.EnrollmentCode) || strings.Contains(string(data), renewed.EnrollmentCode) {
			t.Fatal("普通列表或活动记录泄漏了接入配置")
		}
	}
}
