//go:build !windows

package localagent

import (
	"context"
	"errors"
)

// 其他平台暂不提供伪装的 IPC 或明文凭据回退，等待相应系统集成实现。
func secureDirectory(string) error   { return errors.New("本机桌面后台当前仅支持 Windows") }
func protect([]byte) ([]byte, error) { return nil, errors.New("当前系统尚未实现凭据存储") }
func unprotect([]byte) ([]byte, error) {
	return nil, errors.New("当前系统尚未实现凭据存储")
}
func Run(context.Context, string) error { return errors.New("当前系统尚未实现桌面后台") }
func Call(context.Context, string, Request) (Response, error) {
	return Response{}, errors.New("当前系统尚未实现本机 IPC")
}
