package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAppearancePersistence 验证默认跟随系统、手动明暗和自选颜色可跨窗口恢复，且不覆盖其他设置。
func TestAppearancePersistence(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OryumoConnect-appearance")
	app := New(dir, func() error { t.Error("外观设置不应启动后台"); return nil })
	value, err := app.GetAppearance()
	if err != nil || value != (Appearance{Mode: "system"}) {
		t.Fatal("首次打开应默认跟随系统", value, err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// 哨兵文件用于确认外观写入不会改变用户既有连接与自启偏好。
	for _, name := range []string{"connection.json", "startup.json", "device-binding.bin"} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte("保留原值"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"light", "dark", "system"} {
		value, err = app.SetAppearance(Appearance{Mode: mode, Accent: "#A1B2C3"})
		if err != nil || value != (Appearance{Mode: mode, Accent: "#a1b2c3"}) {
			t.Fatal("外观保存失败", value, err)
		}
		reopened, readErr := New(dir, nil).GetAppearance()
		if readErr != nil || reopened != value {
			t.Fatal("重开后未恢复外观", reopened, readErr)
		}
	}
	if _, err = app.SetAppearance(Appearance{Mode: "system"}); err != nil {
		t.Fatal("恢复品牌默认色失败", err)
	}
	for _, name := range []string{"connection.json", "startup.json", "device-binding.bin"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != "保留原值" {
			t.Fatal("外观保存改变了其他配置", name, err)
		}
	}
}

// TestAppearanceRejectsInvalidValues 验证非法模式、样式注入与损坏配置可恢复，不污染有效偏好。
func TestAppearanceRejectsInvalidValues(t *testing.T) {
	dir := t.TempDir()
	app := New(dir, nil)
	want := Appearance{Mode: "dark", Accent: "#2563eb"}
	if _, err := app.SetAppearance(want); err != nil {
		t.Fatal(err)
	}
	for _, value := range []Appearance{{Mode: "auto"}, {Mode: "light", Accent: "red"}, {Mode: "system", Accent: "#fff"}, {Mode: "dark", Accent: "url(https://example.com)"}} {
		if _, err := app.SetAppearance(value); err == nil {
			t.Fatal("接受了非法外观参数", value)
		}
		if current, err := app.GetAppearance(); err != nil || current != want {
			t.Fatal("非法参数覆盖了原偏好", current, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "appearance.json"), []byte("损坏内容"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := app.GetAppearance(); err == nil {
		t.Fatal("损坏配置未报告错误")
	}
	if _, err := app.SetAppearance(want); err != nil {
		t.Fatal("损坏配置后无法重新保存", err)
	}
}

// TestAppearanceWriteFailure 用目录阻止目标文件替换，验证错误会返回界面而非报告成功。
func TestAppearanceWriteFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "appearance.json"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir, nil).SetAppearance(Appearance{Mode: "dark"}); err == nil {
		t.Fatal("写入失败却报告成功")
	}
}
