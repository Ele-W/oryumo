package localagent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// DeviceKeyProfile 仅提取设备密钥模式的公开连接参数，旧账户绑定不会向密钥界面披露信息。
func DeviceKeyProfile(dir string) (desktopnet.Profile, error) {
	data, err := readBinding(dir)
	if err != nil {
		return desktopnet.Profile{}, err
	}
	defer clear(data)
	var metadata struct {
		Mode    string             `json:"mode"`
		Profile desktopnet.Profile `json:"profile"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.Mode != "device_key" {
		return desktopnet.Profile{}, errors.New("当前绑定不支持设备密钥维护")
	}
	return metadata.Profile, nil
}

// BindingIdentity 只读取绑定的来源与设备标识；凭据不离开本机的凭据存储边界。
func BindingIdentity(dir string) (string, string, error) {
	data, err := readBinding(dir)
	if err != nil {
		return "", "", err
	}
	defer clear(data)
	var metadata struct {
		DeviceID string `json:"device_id"`
		Profile  struct {
			Server string `json:"server"`
		} `json:"profile"`
	}
	if json.Unmarshal(data, &metadata) != nil || !validSecret(metadata.DeviceID) || metadata.Profile.Server == "" {
		return "", "", errors.New("本机接入配置不完整")
	}
	return metadata.Profile.Server, metadata.DeviceID, nil
}

// BindingStatus 仅判断是否存在身份，调用方不会获得设备凭据。兼容旧版 Windows 绑定记录。
func BindingStatus(dir string) error {
	_, err := os.Stat(filepath.Join(dir, "device-binding.bin"))
	if err == nil || !errors.Is(err, os.ErrNotExist) || runtime.GOOS == "windows" {
		return err
	}
	if _, err = os.Stat(dir); err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		_, err = os.Stat(filepath.Join(dir, "device-keyring.ref"))
		return err
	}
	payload, err := readBinding(dir)
	clear(payload)
	return err
}
