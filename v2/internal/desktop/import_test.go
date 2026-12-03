package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// TestImportFailureRecovery 覆盖导入联网失败后重试、连接参数保留和原始登记码不落盘。
func TestImportFailureRecovery(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OryumoConnect-import")
	app := New(dir, nil)
	launches := 0
	ConfigureServerLauncher(app, func(string) error {
		launches++
		return os.ErrPermission
	})
	config := clientconfig.New(desktopnet.Profile{Server: "https://offline.example", Bridge: "offline.example:8025"}, strings.Repeat("b", 64))
	data, _ := json.Marshal(config)
	filename := filepath.Join(t.TempDir(), "中文配置.oryumo.json")
	if err := os.WriteFile(filename, data, 0600); err != nil {
		t.Fatal(err)
	}
	first, err := app.ImportClientConfig(filename)
	if err != nil || first.ID == "" || first.Error == "" || first.Profile != config.Profile {
		t.Fatal("导入失败未保留可重试的连接参数", err)
	}
	second, err := app.ImportClientConfig(filename)
	if err != nil || second.ID != first.ID || second.Error == "" || launches != 2 {
		t.Fatal("重试导入未复用待连接项", err)
	}
	records, err := app.readServers()
	if err != nil || len(records) != 1 {
		t.Fatal("重试导入创建了重复配置", err)
	}
	if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			content, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			if strings.Contains(string(content), config.EnrollmentCode) {
				t.Error("客户端状态中泄漏原始登记码")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// 无效文件必须在新增配置、修改已有配置或启动后台之前被拒绝。
	if err := os.WriteFile(filename, []byte(`{"format":"other"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ImportClientConfig(filename); err == nil || launches != 2 {
		t.Fatal("无效文件触发了接入")
	}
}
