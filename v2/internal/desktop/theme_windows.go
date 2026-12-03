//go:build windows

package desktop

import "golang.org/x/sys/windows/registry"

// SystemDark 读取当前用户的应用主题设置，缺少系统设置时采用浅色，不修改注册表。
func SystemDark() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && value == 0
}
