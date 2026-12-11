//go:build !windows && !linux && !(darwin && cgo)

package localagent

import (
	"context"
	"errors"
	"net"
	"os"
)

// lockLoginFile 在不支持凭据存储的平台直接报告不可用。
func lockLoginFile(*os.File) error { return errors.New("当前系统不支持登录凭据存储") }

// 其他平台暂不提供伪装的 IPC 或明文凭据回退，等待相应系统集成实现。
func secureDirectory(string) error       { return errors.New("当前构建未包含桌面后台") }
func readBinding(string) ([]byte, error) { return nil, errors.New("当前构建未包含凭据存储") }
func writeBinding(string, []byte) error  { return errors.New("当前构建未包含凭据存储") }
func deleteBinding(string) error         { return errors.New("当前构建未包含凭据存储") }
func Run(context.Context, string) error  { return errors.New("当前系统尚未实现桌面后台") }
func Call(context.Context, string, Request) (Response, error) {
	return Response{}, errors.New("当前系统尚未实现本机 IPC")
}

func RunWithStartMode(ctx context.Context, dir string, _ bool) error { return Run(ctx, dir) }

// dialLocal 对未实现用户隔离的平台明确拒绝，禁止明文端口回退。
func dialLocal(context.Context, string) (net.Conn, error) {
	return nil, errors.New("当前系统尚未实现本机 IPC")
}
