package localagent

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

// socketDirectory 优先使用图形会话的私有运行目录，回退目录仍由共享 IPC 层严格验证所有者和权限。
func socketDirectory() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(dir) && len(dir) < 55 && privateDirectory(dir) == nil {
		return filepath.Join(dir, "oryumo")
	}
	return filepath.Join("/tmp", "oryumo-"+strconv.Itoa(os.Geteuid()))
}

// prepareCredentialSession 的凭据会话由当前用户的 Secret Service 管理。
func prepareCredentialSession() {}

// sameUser 使用内核返回的进程凭据对本地套接字做双向用户校验。
func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var peer *unix.Ucred
	var peerErr error
	err = raw.Control(func(fd uintptr) { peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) })
	return err == nil && peerErr == nil && peer != nil && peer.Uid == uint32(os.Geteuid())
}

// linuxSecret 以数据目录摘要隔离设备身份，令牌只通过管道送入系统密钥环。
func linuxSecret(dir, action string, data []byte) ([]byte, error) {
	id, err := directoryID(dir)
	if err != nil {
		return nil, err
	}
	args := []string{action}
	if action == "store" {
		args = append(args, "--label=Oryumo Connect 设备身份")
	}
	args = append(args, "application", "com.oryumo.connect", "profile", id)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/secret-tool", args...)
	cmd.Stdin = bytes.NewReader(data)
	var diagnostic bytes.Buffer
	cmd.Stderr = &diagnostic
	output, err := cmd.Output()
	if err == nil {
		return bytes.TrimSuffix(output, []byte{'\n'}), nil
	}
	var status *exec.ExitError
	if action != "store" && errors.As(err, &status) && status.ExitCode() == 1 && diagnostic.Len() == 0 {
		return nil, os.ErrNotExist
	}
	return nil, errors.New("无法访问当前用户的系统密钥环，请安装 libsecret-tools 并解锁 Secret Service")
}

// readBinding 恢复当前用户密钥环内的设备身份。
func readBinding(dir string) ([]byte, error) {
	if err := BindingStatus(dir); err != nil {
		return nil, err
	}
	return linuxSecret(dir, "lookup", nil)
}

// writeBinding 保存设备身份，不落地明文或在命令行中携带密钥。
func writeBinding(dir string, data []byte) error {
	// 标记仅记录身份归属，不含密钥。先预留位置，阻止并发覆盖同一配置。
	marker := filepath.Join(dir, "device-keyring.ref")
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		// 已持有服务器操作锁。上次若在建标记后中断，只在密钥环确认该项为空时重试。
		existing, lookupErr := linuxSecret(dir, "lookup", nil)
		clear(existing)
		if !errors.Is(lookupErr, os.ErrNotExist) {
			if lookupErr != nil {
				return lookupErr
			}
			return errors.New("此服务器已保存设备身份")
		}
		_, err = linuxSecret(dir, "store", data)
		return err
	}
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		os.Remove(marker)
		return err
	}
	if _, err = linuxSecret(dir, "store", data); err != nil {
		os.Remove(marker)
	}
	return err
}

// deleteBinding 仅移除与当前服务器目录对应的密钥项。
func deleteBinding(dir string) error {
	// 待接入的空配置也可直接移除，无需唤醒密钥环。
	if _, err := os.Stat(filepath.Join(dir, "device-keyring.ref")); err != nil {
		return err
	}
	if _, err := linuxSecret(dir, "clear", nil); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(filepath.Join(dir, "device-keyring.ref"))
}
