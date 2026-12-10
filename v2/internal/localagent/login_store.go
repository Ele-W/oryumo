package localagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

// lockLogin 在同一数据目录的多个窗口间串行更换或销毁票据，进程退出时由内核释放锁。
func lockLogin(dir string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dir, "login.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockLoginFile(file); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

// ReadLogin 在与设备身份完全独立的命名空间读取登录票据，沿用 DPAPI、钥匙串或密钥环。
func ReadLogin(root string) ([]byte, error) {
	dir := filepath.Join(root, "OryumoConnect-Login")
	lock, err := lockLogin(dir)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	return readBinding(dir)
}

// WriteLogin 只在显式记住登录时调用；平台凭据服务不可用时返回错误，不降级为明文文件。
func WriteLogin(root string, data []byte) error {
	dir := filepath.Join(root, "OryumoConnect-Login")
	if err := secureDirectory(dir); err != nil {
		return err
	}
	lock, err := lockLogin(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := deleteBinding(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return writeBinding(dir, data)
}

// ForgetLogin 只清理本窗口持有的记录，避免旧窗口过期后清除后来保存的其他账户。
func ForgetLogin(root string, expected []byte) error {
	dir := filepath.Join(root, "OryumoConnect-Login")
	lock, err := lockLogin(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	data, err := readBinding(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer clear(data)
	if expected != nil && !bytes.Equal(expected, data) {
		return nil
	}
	err = deleteBinding(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
