//go:build windows

package autostart

import (
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// TestWindowsRegistration 在隔离测试键里验证真实注册表读写、模式调整和关闭，绝不触碰登录 Run 键。
func TestWindowsRegistration(t *testing.T) {
	id := Identity("connect", t.TempDir())
	path := `Software\Oryumo\AutostartTests\` + id
	if path == runKey {
		t.Fatal("测试不能使用真实自启路径")
	}
	t.Cleanup(func() { _ = registry.DeleteKey(registry.CURRENT_USER, path) })
	state, err := readWindows(path, id)
	if err != nil || state.Enabled {
		t.Fatal("新测试键不应显示已启用", err)
	}
	spec := Spec{ID: id, Executable: `C:\程序 空格\oryumo-desktop.exe`, Arguments: []string{"-data-dir", `C:\用户\目录 空格\`, "-startup-mode", "background"}, Mode: "background"}
	if err = setWindows(path, spec); err != nil {
		t.Fatal(err)
	}
	state, err = readWindows(path, id)
	if err != nil || !state.Enabled || state.Mode != "background" {
		t.Fatal("真实注册表未正确读取后台模式", state, err)
	}
	spec.Arguments[len(spec.Arguments)-1], spec.Mode = "window", "window"
	if err = setWindows(path, spec); err != nil {
		t.Fatal(err)
	}
	state, err = readWindows(path, id)
	if err != nil || !state.Enabled || state.Mode != "window" {
		t.Fatal("启动模式调整未生效", state, err)
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer key.Close()
	command, _, err := key.GetStringValue(id)
	if err != nil {
		t.Fatal(err)
	}
	arguments, err := windows.DecomposeCommandLine(command)
	if err != nil || !reflect.DeepEqual(arguments, append([]string{spec.Executable}, spec.Arguments...)) {
		t.Fatal("含空格、中文和结尾反斜杠的路径发生变化")
	}
	if err = key.SetStringValue("OtherProduct", "保留其他配置"); err != nil {
		t.Fatal(err)
	}
	tooLong := spec
	tooLong.Arguments = append([]string{}, spec.Arguments...)
	tooLong.Arguments = append(tooLong.Arguments, strings.Repeat("x", 261))
	if setWindows(path, tooLong) == nil {
		t.Fatal("超过 Run 长度限制的命令未拒绝")
	}
	if err = removeWindows(path, id); err != nil {
		t.Fatal(err)
	}
	state, err = readWindows(path, id)
	if err != nil || state.Enabled {
		t.Fatal("自启关闭后仍显示启用", state, err)
	}
	if value, _, err := key.GetStringValue("OtherProduct"); err != nil || value != "保留其他配置" {
		t.Fatal("关闭自启误改了其他配置")
	}
}
