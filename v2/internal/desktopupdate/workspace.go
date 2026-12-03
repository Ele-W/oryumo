package desktopupdate

import (
	"os"
	"path/filepath"

	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
)

// stopWorkspaceForRollback 仅协调当前更新任务的数据目录，未使用多服务器时保留原回退逻辑。
func stopWorkspaceForRollback(state string) error {
	if _, err := os.Stat(filepath.Join(state, "servers")); os.IsNotExist(err) {
		return nil
	}
	return desktopipc.StopForRollback(state)
}
