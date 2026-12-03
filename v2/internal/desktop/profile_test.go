package desktop

import (
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// profileFixture 使用本地生成的公开测试证书，配置保存不应请求这个测试服务器。
func profileFixture(t *testing.T) desktopnet.Profile {
	t.Helper()
	server := httptest.NewTLSServer(nil)
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	server.Close()
	return desktopnet.Profile{Server: "https://offline.example:28003", Bridge: "offline.example:28001", CA: certificate}
}

// TestSaveProfilePersistence 覆盖首次保存、覆盖保存和重开恢复，证明无需密钥或后台即可保存。
func TestSaveProfilePersistence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OryumoConnect-profile")
	app := New(dir, func() error { t.Error("保存参数不应启动后台"); return nil })
	profile := profileFixture(t)
	input := profile
	input.Server = "  " + profile.Server + "/  "
	input.Bridge = "  " + profile.Bridge + "  "
	input.CA = "\n" + profile.CA + "\n"
	profile.CA = strings.TrimSpace(profile.CA)
	saved, err := app.SaveProfile(input)
	if err != nil || saved != profile {
		t.Fatal("首次保存或参数整理失败", err)
	}
	if app.Boot().Profile != profile || New(dir, nil).Boot().Profile != profile {
		t.Fatal("内存与重开后的配置不一致")
	}
	// 同一份配置允许改为远程 HTTP，保存与重开不能强制切回 HTTPS。
	profile.Server = "http://offline.example:28000"
	profile.Bridge = "offline.example:28002"
	if _, err = app.SaveProfile(profile); err != nil || New(dir, nil).Boot().Profile != profile {
		t.Fatal("覆盖保存后未恢复新值", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "device-binding.bin")); !os.IsNotExist(err) {
		t.Fatal("保存参数不应创建设备身份")
	}
	if _, err = os.Stat(filepath.Join(dir, "servers")); !os.IsNotExist(err) {
		t.Fatal("保存默认参数不应登记服务器连接")
	}
}

// TestCreateServerFromWindow 验证窗口可先保存两台待接入服务器，再分别编辑、查重和重开。
func TestCreateServerFromWindow(t *testing.T) {
	dir := t.TempDir()
	app := New(dir, nil)
	first := desktopnet.Profile{Server: "https://one.example", Bridge: "one.example:8025"}
	second := desktopnet.Profile{Server: "https://two.example", Bridge: "two.example:8025"}
	create := func(profile desktopnet.Profile) ServerConnection {
		t.Helper()
		value, err := dispatchBridge(app, nil, bridgeRequest{Operation: "create_server", Profile: profile})
		if err != nil {
			t.Fatal(err)
		}
		return value.(ServerConnection)
	}
	a, b := create(first), create(second)
	if a.ID == b.ID || a.ID == "" || b.ID == "" {
		t.Fatal("新建项必须分别取得独立标识")
	}
	if _, err := dispatchBridge(app, nil, bridgeRequest{Operation: "create_server", Profile: first}); err == nil {
		t.Fatal("重复添加应保留原条目并提示用户")
	}
	// 地址相同而 Agent 通道不同属于独立部署，保存第二项时第一项应保持原值。
	second.Server = first.Server
	if _, err := dispatchBridge(app, nil, bridgeRequest{Operation: "save_profile", ServerID: b.ID, Profile: second}); err != nil {
		t.Fatal(err)
	}
	records, err := New(dir, nil).readServers()
	if err != nil || len(records) != 2 || records[0].ID != a.ID || records[0].Profile != first ||
		records[1].ID != b.ID || records[1].Profile != second {
		t.Fatal("重开窗口后两条独立配置应保留", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "connection.json")); !os.IsNotExist(err) {
		t.Fatal("新增服务器不应覆盖旧版根目录设置")
	}
}

// TestSaveProfileValidationKeepsPrevious 验证错误地址、通道和证书都不会覆盖已保存值。
func TestSaveProfileValidationKeepsPrevious(t *testing.T) {
	dir := t.TempDir()
	app := New(dir, nil)
	profile, err := app.SaveProfile(profileFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "connection.json"))
	for _, field := range []string{"server", "bridge", "ca"} {
		t.Run(field, func(t *testing.T) {
			invalid := profile
			switch field {
			case "server":
				invalid.Server = "ftp://remote.example:28003"
			case "bridge":
				invalid.Bridge = "remote.example"
			case "ca":
				invalid.CA = "不是 PEM 证书"
			}
			if _, err := app.SaveProfile(invalid); err == nil {
				t.Fatal("无效参数未被拒绝")
			}
			after, _ := os.ReadFile(filepath.Join(dir, "connection.json"))
			if string(before) != string(after) || app.Boot().Profile != profile {
				t.Fatal("保存失败覆盖了原配置")
			}
		})
	}
}

// TestSaveProfileWriteFailureKeepsMemory 用目标目录模拟替换失败，验证不产生虚假的内存成功状态。
func TestSaveProfileWriteFailureKeepsMemory(t *testing.T) {
	dir := t.TempDir()
	app := New(dir, nil)
	before := app.Boot().Profile
	if err := os.Mkdir(filepath.Join(dir, "connection.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := app.SaveProfile(profileFixture(t)); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatal("写入失败没有返回脱敏错误", err)
	}
	if app.Boot().Profile != before {
		t.Fatal("写入失败却改变了内存配置")
	}
	files, _ := filepath.Glob(filepath.Join(dir, ".profile-*.json"))
	if len(files) != 0 {
		t.Fatal("写入失败遗留了临时配置")
	}
}

// TestSaveServerProfileIsolation 覆盖待接入项修改、重开、重复项拒绝与已绑定项保护。
func TestSaveServerProfileIsolation(t *testing.T) {
	dir := t.TempDir()
	app := New(dir, nil)
	profile := profileFixture(t)
	profile.CA = strings.TrimSpace(profile.CA)
	a := serverRecord{ID: "0000000000000001", Name: profile.Server, Profile: profile, CreatedAt: 1}
	b := serverRecord{ID: "0000000000000002", Name: "服务器 B", Profile: profile, CreatedAt: 2}
	b.Profile.Server = "https://server-b.example:28003"
	b.Profile.Bridge = "server-b.example:28001"
	for _, record := range []serverRecord{a, b} {
		serverDir, _ := app.serverDirectory(record.ID)
		if err := writePublicProfile(filepath.Join(serverDir, "server.json"), record); err != nil {
			t.Fatal(err)
		}
	}
	child := app.serverApp(a)
	updated := profile
	updated.Server = "http://corrected.example:28000"
	updated.Bridge = "corrected.example:28001"
	value, err := app.SaveServerProfile(a.ID, updated)
	if err != nil || value.Profile != updated || value.Name != updated.Server || child.Boot().Profile != updated {
		t.Fatal("待接入项修改失败", err)
	}
	records, err := New(dir, nil).readServers()
	if err != nil || len(records) != 2 || records[0].Profile != updated || records[1] != b {
		t.Fatal("修改未持久化或影响了另一台服务器", err)
	}
	if _, err = app.SaveServerProfile(a.ID, b.Profile); err == nil {
		t.Fatal("允许保存重复服务器")
	}
	serverDir, _ := app.serverDirectory(a.ID)
	identity := []byte("保留已有设备身份")
	if err = os.WriteFile(filepath.Join(serverDir, "device-binding.bin"), identity, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = app.SaveServerProfile(a.ID, profile); err == nil {
		t.Fatal("允许覆盖已绑定服务器配置")
	}
	data, _ := os.ReadFile(filepath.Join(serverDir, "server.json"))
	var after serverRecord
	if json.Unmarshal(data, &after) != nil || after.Profile != updated {
		t.Fatal("拒绝保存后原配置发生变化")
	}
	if _, err = app.SaveServerProfile("../../other", profile); err == nil {
		t.Fatal("允许非法配置标识")
	}
	// 单连接兼容目录使用相同保护规则，不允许公开参数覆盖旧版身份对应的地址。
	if err = os.WriteFile(filepath.Join(dir, "device-binding.bin"), identity, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = app.SaveProfile(profile); err == nil {
		t.Fatal("允许覆盖旧版已绑定连接")
	}
}
