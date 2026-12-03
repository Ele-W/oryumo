package desktop

import (
	"errors"
	"os"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
)

// ImportClientConfig 读取用户选择的文件并立即接入；原始登记码只在内存中短暂使用。
// 已绑定项不会被覆盖，未绑定的同地址项则复用，便于网络故障后重新导入重试。
func (a *App) ImportClientConfig(filename string) (ServerConnection, error) {
	file, err := os.Open(filename)
	if err != nil {
		return ServerConnection{}, errors.New("无法读取接入配置，请重新选择文件")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return ServerConnection{}, errors.New("请选择普通的接入配置文件")
	}
	config, err := clientconfig.Parse(file)
	if err != nil {
		return ServerConnection{}, err
	}
	records, err := a.readServers()
	if err != nil {
		return ServerConnection{}, err
	}
	for _, record := range records {
		if strings.EqualFold(record.Profile.Server, config.Profile.Server) && strings.EqualFold(record.Profile.Bridge, config.Profile.Bridge) {
			dir, _ := a.serverDirectory(record.ID)
			if err = requireUnboundProfile(dir); err != nil {
				return ServerConnection{}, errors.New("此服务器已接入，请在已有连接中查看或恢复；更换设备前请先移除原连接")
			}
			if _, err = a.SaveServerProfile(record.ID, config.Profile); err != nil {
				return ServerConnection{}, err
			}
			return a.ConnectServer(record.ID, config.EnrollmentCode)
		}
	}
	return a.AddServer(config.Name, config.Profile, config.EnrollmentCode)
}
