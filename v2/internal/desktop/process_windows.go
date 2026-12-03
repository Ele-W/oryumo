//go:build windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Ele-W/oryumo/v2/internal/desktopprocess"
)

// SpawnAgent 从固定的产品程序创建后台；允许时脱离窗口作业，受限宿主下保留宿主管理约束。
func SpawnAgent(path, dir string) (*os.Process, error) {
	if filepath.Base(path) != "oryumo-agent.exe" {
		return nil, errors.New("后台程序名称不符合产品约定")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("未找到同目录的 oryumo-agent.exe，请使用完整桌面包")
	}
	return desktopprocess.StartDetached(path, "-desktop-service", "-state-dir", dir)
}
