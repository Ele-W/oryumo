//go:build darwin && cgo

package localagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func privateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || !ok || int(stat.Uid) != os.Geteuid() {
		return errors.New("本机目录必须仅当前系统用户可访问")
	}
	return nil
}

func secureDirectory(dir string) error {
	if !strings.HasPrefix(filepath.Base(filepath.Clean(dir)), "OryumoConnect") {
		return errors.New("数据目录必须使用 OryumoConnect 开头的独立子目录")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return privateDirectory(dir)
}

func directoryID(dir string) (string, error) {
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(path))
	return hex.EncodeToString(digest[:16]), nil
}

func socketPath(dir string) (string, error) {
	id, err := directoryID(dir)
	if err != nil {
		return "", err
	}
	// A short directory avoids the length limit of the macOS unix socket address.
	root := "/private/tmp/oryumo-" + strconv.Itoa(os.Geteuid())
	if err = os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if err = privateDirectory(root); err != nil {
		return "", err
	}
	return filepath.Join(root, id+".sock"), nil
}

func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var credential *unix.Xucred
	var socketErr error
	err = raw.Control(func(fd uintptr) {
		credential, socketErr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	})
	return err == nil && socketErr == nil && credential != nil && int(credential.Uid) == os.Geteuid()
}

type userListener struct{ *net.UnixListener }

func (listener userListener) Accept() (net.Conn, error) {
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return nil, err
		}
		if sameUser(conn) {
			return conn, nil
		}
		conn.Close()
	}
}

func Call(ctx context.Context, dir string, request Request) (Response, error) {
	path, err := socketPath(dir)
	if err != nil {
		return Response{}, err
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return Response{}, errors.New("后台服务尚未启动")
	}
	defer conn.Close()
	if !sameUser(conn.(*net.UnixConn)) {
		return Response{}, errors.New("后台服务不属于当前系统用户")
	}
	deadline := time.Now().Add(30 * time.Second)
	if requested, ok := ctx.Deadline(); ok && requested.Before(deadline) {
		deadline = requested
	}
	if err = conn.SetDeadline(deadline); err != nil {
		return Response{}, err
	}
	if err = writePacket(conn, request); err != nil {
		return Response{}, err
	}
	var response Response
	err = readPacket(conn, &response)
	return response, err
}

func Run(parent context.Context, dir string) error {
	return RunWithStartMode(parent, dir, true)
}

func RunWithStartMode(parent context.Context, dir string, resume bool) error {
	if err := secureDirectory(dir); err != nil {
		return err
	}
	path, err := socketPath(dir)
	if err != nil {
		return err
	}
	// Only the lock owner can replace a socket left by a previous process.
	lock, err := unix.Open(path+".lock", unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer unix.Close(lock)
	if err = unix.Flock(lock, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("后台服务已启动")
	}
	if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	disableKeychainPrompts()
	manager, err := newManager(ctx, dir, cancel, resume)
	if err != nil {
		return err
	}
	defer manager.stop()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	return serve(ctx, userListener{listener}, manager)
}
