package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"

	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// validateProfile 只校验公开地址和证书，不发起网络请求，也不要求设备已经接入。
func validateProfile(profile desktopnet.Profile) (desktopnet.Profile, error) {
	profile.Bridge = strings.TrimSpace(profile.Bridge)
	profile.CA = strings.TrimSpace(profile.CA)
	profile, err := desktopnet.Normalize(profile)
	if err != nil {
		return desktopnet.Profile{}, err
	}
	if _, err = desktopnet.TLSConfig(profile); err != nil {
		return desktopnet.Profile{}, err
	}
	return profile, nil
}

// requireUnboundProfile 防止公开设置与已加密保存的设备身份指向不同服务器。
// 即使凭据已经损坏也保留原文件，必须由用户明确移除身份后才能更改连接参数。
func requireUnboundProfile(dir string) error {
	err := localagent.BindingStatus(dir)
	if err == nil {
		return errors.New("更换服务器前，请先移除本机密钥")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return errors.New("无法确认本机密钥状态，请检查目录权限")
	}
	return nil
}

// writePublicProfile 先在同一目录完整写入并同步，再替换目标文件，失败不截断原设置。
// 此文件仅包含公开连接参数；设备密钥、设备令牌和自启设置均不进入此保存路径。
func writePublicProfile(filename string, value any) error {
	if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
		return errors.New("服务器设置保存失败，请检查目录权限")
	}
	file, err := os.CreateTemp(filepath.Dir(filename), ".profile-*.json")
	if err != nil {
		return errors.New("服务器设置保存失败，请检查目录权限")
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err = file.Chmod(0600); err == nil {
		err = json.NewEncoder(file).Encode(value)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(file.Name(), filename)
	}
	if err != nil {
		return errors.New("服务器设置保存失败，请检查目录权限")
	}
	return nil
}

// SaveProfile 独立保存新增连接的默认参数，无需设备密钥、网络或后台服务。
// 只有持久化成功才更新内存，保证成功提示与下次打开客户端读到的值一致。
func (a *App) SaveProfile(profile desktopnet.Profile) (desktopnet.Profile, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	profile, err := validateProfile(profile)
	if err != nil {
		return desktopnet.Profile{}, err
	}
	if err = requireUnboundProfile(a.dir); err != nil {
		return desktopnet.Profile{}, err
	}
	if err = writePublicProfile(filepath.Join(a.dir, "connection.json"), profile); err != nil {
		return desktopnet.Profile{}, err
	}
	a.settings = profile
	return profile, nil
}

// SaveServerProfile 允许修正接入失败的待连接项，已绑定的服务器保持只读。
// 保存期间阻止并发接入与状态查询，避免旧配置的晚到结果覆盖刚保存的新地址。
func (a *App) SaveServerProfile(id string, profile desktopnet.Profile) (ServerConnection, error) {
	profile, err := validateProfile(profile)
	if err != nil {
		return ServerConnection{}, err
	}
	a.serverLifecycle.Lock()
	defer a.serverLifecycle.Unlock()
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	record, err := a.findServer(id)
	if err != nil {
		return ServerConnection{}, err
	}
	dir, _ := a.serverDirectory(id)
	if err = requireUnboundProfile(dir); err != nil {
		return ServerConnection{}, err
	}
	records, err := a.readServers()
	if err != nil {
		return ServerConnection{}, err
	}
	for _, other := range records {
		if other.ID != id && strings.EqualFold(other.Profile.Server, profile.Server) && strings.EqualFold(other.Profile.Bridge, profile.Bridge) {
			return ServerConnection{}, errors.New("此服务器连接已存在，请选择已有配置")
		}
	}
	// 自动生成的名称跟随地址变化，用户自定义名称保持原值。
	if record.Name == record.Profile.Server {
		record.Name = profile.Server
	}
	record.Profile = profile
	if err = writePublicProfile(filepath.Join(dir, "server.json"), record); err != nil {
		return ServerConnection{}, err
	}
	if child := a.servers[id]; child != nil {
		child.mu.Lock()
		child.settings = profile
		child.mu.Unlock()
	}
	return ServerConnection{ID: record.ID, Name: record.Name, Profile: profile}, nil
}
