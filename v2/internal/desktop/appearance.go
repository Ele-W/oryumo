package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Appearance 仅保存当前用户的全局外观偏好，不随服务器切换，也不包含连接或身份信息。
type Appearance struct {
	Mode   string `json:"mode"`
	Accent string `json:"accent"`
}

// accentPattern 限制为完整的 RGB 十六进制颜色，前端不能通过设置注入任意样式表达式。
var accentPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// GetAppearance 每次从独立文件读取，缺少设置时使用跟随系统与默认品牌色。
func (a *App) GetAppearance() (Appearance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	value := Appearance{Mode: "system"}
	data, err := os.ReadFile(filepath.Join(a.dir, "appearance.json"))
	if errors.Is(err, os.ErrNotExist) {
		return value, nil
	}
	if err != nil {
		return value, errors.New("外观设置读取失败，请重试")
	}
	if json.Unmarshal(data, &value) != nil {
		return Appearance{Mode: "system"}, errors.New("外观设置无法读取，请重新选择并保存")
	}
	return validateAppearance(value)
}

// validateAppearance 只允许系统、浅色和深色模式；空主题色表示沿用品牌默认颜色。
func validateAppearance(value Appearance) (Appearance, error) {
	if value.Mode != "system" && value.Mode != "light" && value.Mode != "dark" {
		return Appearance{}, errors.New("请选择跟随系统、浅色或深色")
	}
	if value.Accent != "" && !accentPattern.MatchString(value.Accent) {
		return Appearance{}, errors.New("请选择有效的主题色")
	}
	value.Accent = strings.ToLower(value.Accent)
	return value, nil
}

// SetAppearance 原子保存当前用户的偏好，无需联网，也不会改变服务器、自启或后台状态。
func (a *App) SetAppearance(value Appearance) (Appearance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	value, err := validateAppearance(value)
	if err != nil {
		return Appearance{}, err
	}
	if err = writePublicProfile(filepath.Join(a.dir, "appearance.json"), value); err != nil {
		return Appearance{}, errors.New("外观设置保存失败，请检查目录权限后重试")
	}
	return value, nil
}
