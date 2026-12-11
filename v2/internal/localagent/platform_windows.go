//go:build windows

package localagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// lockLoginFile 持有一个字节的独占锁，文件关闭后自动释放。
func lockLoginFile(file *os.File) error {
	return windows.LockFileEx(windows.Handle(file.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{})
}

// currentSID 从操作系统当前令牌读取身份，不使用环境变量或用户名拼接权限。
func currentSID() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return user.User.Sid.String(), nil
}

// pipeName 隔离不同 OS 用户；目录摘要仅用于显式的独立测试数据目录。
func pipeName(dir string) (string, error) {
	sid, err := currentSID()
	if err != nil {
		return "", err
	}
	full, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(full))))
	return `\\.\pipe\oryumo-v2-agent-` + sid + "-" + hex.EncodeToString(sum[:8]), nil
}

// secureDirectory 仅修改本产品命名的数据目录，拒绝盘符根等无关路径。
func secureDirectory(dir string) error {
	full, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(filepath.Base(full), "OryumoConnect") || filepath.Dir(full) == full {
		return errors.New("数据目录必须使用 OryumoConnect 开头的独立子目录")
	}
	if err = os.MkdirAll(full, 0700); err != nil {
		return err
	}
	sid, err := currentSID()
	if err != nil {
		return err
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid + ")")
	if err != nil {
		return err
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(full, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// protect 和 unprotect 使用当前 Windows 用户 DPAPI，不把设备令牌明文写盘。
func protect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("不能加密空凭据")
	}
	in := windows.DataBlob{Size: uint32(len(plain)), Data: &plain[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, int(out.Size))...), nil
}
func unprotect(cipher []byte) ([]byte, error) {
	if len(cipher) == 0 {
		return nil, errors.New("本机凭据为空")
	}
	in := windows.DataBlob{Size: uint32(len(cipher)), Data: &cipher[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, int(out.Size))...), nil
}

func readBinding(dir string) ([]byte, error) {
	encrypted, err := os.ReadFile(filepath.Join(dir, "device-binding.bin"))
	if err != nil {
		return nil, err
	}
	return unprotect(encrypted)
}

func writeBinding(dir string, plain []byte) error {
	encrypted, err := protect(plain)
	if err != nil {
		return errors.New("设备凭据加密失败")
	}
	temp, err := os.CreateTemp(dir, "device-binding-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(encrypted)
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), filepath.Join(dir, "device-binding.bin"))
}

func deleteBinding(dir string) error {
	return os.Remove(filepath.Join(dir, "device-binding.bin"))
}

// Call 仅通过当前用户受限命名管道访问后台，不开放任何 localhost 管理端口。
func Call(ctx context.Context, dir string, request Request) (Response, error) {
	name, err := pipeName(dir)
	if err != nil {
		return Response{}, err
	}
	c, err := winio.DialPipeContext(ctx, name)
	if err != nil {
		return Response{}, errors.New("后台服务尚未启动")
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(30 * time.Second))
	if err = writePacket(c, request); err != nil {
		return Response{}, err
	}
	var res Response
	err = readPacket(c, &res)
	return res, err
}

// dialLocal 复用当前用户专属命名管道，业务流沿用操作系统权限边界。
func dialLocal(ctx context.Context, dir string) (net.Conn, error) {
	name, err := pipeName(dir)
	if err != nil {
		return nil, err
	}
	return winio.DialPipeContext(ctx, name)
}

// Run 将操作系统 ACL 与每次请求的账户证明组合，独立于桌面窗口生存。
func Run(parent context.Context, dir string) error {
	return RunWithStartMode(parent, dir, true)
}

func RunWithStartMode(parent context.Context, dir string, resume bool) error {
	name, err := pipeName(dir)
	if err != nil {
		return err
	}
	sid, err := currentSID()
	if err != nil {
		return err
	}
	l, err := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")", InputBufferSize: 64 << 10, OutputBufferSize: 64 << 10})
	if err != nil {
		return err
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	manager, err := newManager(ctx, dir, cancel, resume)
	if err != nil {
		return err
	}
	defer manager.stop()
	return serve(ctx, l, manager)
}
