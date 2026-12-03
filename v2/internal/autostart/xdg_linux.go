package autostart

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// desktopArgument 先按 Exec 引号语法保护特殊字符，再按桌面文件格式转义反斜线。
func desktopArgument(arg string) string {
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "`", "\\`", "%", "%%").Replace(arg)
	return "\"" + strings.ReplaceAll(escaped, "\\", "\\\\") + "\""
}

// desktopRegistration 在图形登录时启动窗口或后台，使用私有 XDG 自启文件保存实际选择。
func desktopRegistration(id string, spec *Spec, remove bool) (Status, error) {
	if !validID.MatchString(id) {
		return Status{}, errors.New("自启项标识无效")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return Status{}, err
	}
	path := filepath.Join(base, "autostart", id+".desktop")
	state := Status{Supported: true, Location: path, Mode: "background"}
	if remove {
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return state, err
		}
		return state, nil
	}
	if spec != nil {
		args := []string{desktopArgument(spec.Executable)}
		for _, arg := range spec.Arguments {
			args = append(args, desktopArgument(arg))
		}
		content := "[Desktop Entry]\nType=Application\nName=Oryumo Connect\nTerminal=false\nExec=" + strings.Join(args, " ") + "\nX-Oryumo-Mode=" + spec.Mode + "\nX-Oryumo-Executable=" + strconv.Quote(spec.Executable) + "\n"
		if err = writePrivate(path, []byte(content)); err != nil {
			return state, err
		}
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.Enabled = true
	for _, line := range strings.Split(string(data), "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "Hidden":
			if value == "true" {
				state.Enabled = false
			}
		case "X-Oryumo-Mode":
			state.Mode = value
		case "X-Oryumo-Executable":
			state.Executable, _ = strconv.Unquote(value)
		}
	}
	return state, nil
}
