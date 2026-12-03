// Package desktopipc 提供升级期间的本机后台协调，不让通用更新组件依赖隧道与设备实现。
package desktopipc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// StopAgents 只访问当前用户产品目录的受限管道，并等待实际退出以释放程序文件占用。
// 不按进程名查杀其他客户端，也不自动重置旧账户模式下的身份。
func StopAgents(data string) error {
	directories := []string{data}
	entries, err := os.ReadDir(filepath.Join(data, "servers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "OryumoConnect-") {
			directories = append(directories, filepath.Join(data, "servers", entry.Name()))
		}
	}
	for _, directory := range directories {
		// 不存在的历史后台快速跳过，停止请求单独保留完整超时，避免空目录拖慢更新。
		probe, stopProbe := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_, presenceErr := localagent.Call(probe, directory, localagent.Request{Operation: "presence"})
		stopProbe()
		if presenceErr == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			response, callErr := localagent.Call(ctx, directory, localagent.Request{Operation: "key-shutdown"})
			cancel()
			if callErr != nil || response.Error != "" || response.Status.DifferentAccount {
				return errors.New("后台退出未完成")
			}
		}
		// 后台先响应再关闭管道，等待实际退出后才移动 EXE。
		deadline := time.Now().Add(5 * time.Second)
		for presenceErr == nil {
			if time.Now().After(deadline) {
				return errors.New("等待后台退出超时")
			}
			time.Sleep(100 * time.Millisecond)
			probe, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
			_, presenceErr = localagent.Call(probe, directory, localagent.Request{Operation: "presence"})
			stop()
		}
	}
	return nil
}

// PreservePaused 在停后台之前记录真实暂停项；成功交接后由新版后台消费，准备失败则清除本次标记。
func PreservePaused(data string) (func(), error) {
	marked := []string{}
	cleanup := func() {
		for _, filename := range marked {
			_ = os.Remove(filename)
		}
	}
	directories := []string{data}
	entries, err := os.ReadDir(filepath.Join(data, "servers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return cleanup, err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "OryumoConnect-") {
			directories = append(directories, filepath.Join(data, "servers", entry.Name()))
		}
	}
	for _, directory := range directories {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		response, callErr := localagent.Call(ctx, directory, localagent.Request{Operation: "key-status"})
		cancel()
		if callErr != nil {
			continue
		}
		if response.Error != "" || response.Status.DifferentAccount {
			cleanup()
			return cleanup, errors.New("本机身份状态尚未确认，请先处理对应连接")
		}
		if !response.Status.Bound || response.Status.Running {
			continue
		}
		filename := filepath.Join(directory, localagent.UpgradePauseFile)
		file, createErr := os.OpenFile(filename, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(createErr, os.ErrExist) {
			continue
		}
		if createErr != nil {
			cleanup()
			return cleanup, errors.New("暂停状态无法保存，更新已取消")
		}
		_, writeErr := file.WriteString("paused")
		closeErr := file.Close()
		marked = append(marked, filename)
		if writeErr != nil || closeErr != nil {
			cleanup()
			return cleanup, errors.New("暂停状态无法保存，更新已取消")
		}
	}
	return cleanup, nil
}

// StopForRollback 重新记录新版中仍然暂停的项，回退旧版后也不会意外恢复这些连接。
func StopForRollback(data string) error {
	cleanup, err := PreservePaused(data)
	if err != nil {
		return err
	}
	if err = StopAgents(data); err != nil {
		cleanup()
		return err
	}
	return nil
}
