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

// StateDirectories 为更新、凭据交接与回退枚举同一组服务器目录，并兼容旧版的根目录。
func StateDirectories(data string) ([]string, error) {
	directories := []string{data}
	entries, err := os.ReadDir(filepath.Join(data, "servers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "OryumoConnect-") {
			directories = append(directories, filepath.Join(data, "servers", entry.Name()))
		}
	}
	return directories, nil
}

// StopAgent stops an existing key-mode background without launching a process.
func StopAgent(directory string) error {
	if _, err := presence(directory); err != nil {
		if backgroundUnavailable(err) {
			return nil
		}
		return errors.New("无法确认后台状态，请重试")
	}
	_, err := stopRunning(directory, localagent.Request{Operation: "key-shutdown"})
	return err
}

func StopChildAgents(data string) error {
	directories, err := StateDirectories(data)
	if err != nil {
		return err
	}
	var failures []error
	for _, directory := range directories[1:] {
		if err := StopAgent(directory); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// StopRootForUpdate retains the state needed to resume a bound legacy agent.
// An unbound agent uses the older shutdown protocol for compatibility.
func StopRootForUpdate(directory string) (localagent.Status, error) {
	status, err := presence(directory)
	if err != nil {
		if backgroundUnavailable(err) {
			return localagent.Status{}, nil
		}
		return localagent.Status{}, errors.New("无法确认根目录后台状态，请重试")
	}
	if !status.Bound {
		return stopRunning(directory, localagent.Request{Operation: "key-shutdown"})
	}
	status, err = stopRunning(directory, localagent.Request{
		Operation: "upgrade-shutdown", ConfirmUpdate: true,
	})
	if err != nil {
		return status, errors.New("无法安全停止旧版后台，请先从原客户端退出后台后再更新")
	}
	return status, nil
}

func backgroundUnavailable(err error) bool {
	return errors.Is(err, localagent.ErrBackgroundUnavailable) || errors.Is(err, os.ErrNotExist)
}

func presence(directory string) (localagent.Status, error) {
	probe, stop := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer stop()
	response, err := localagent.Call(probe, directory, localagent.Request{Operation: "presence"})
	return response.Status, err
}

func stopRunning(directory string, request localagent.Request) (localagent.Status, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	response, err := localagent.Call(ctx, directory, request)
	cancel()
	if err != nil || response.Error != "" || response.Status.DifferentAccount {
		return localagent.Status{}, errors.New("后台退出未完成")
	}
	// 等实际退出再移动 EXE。停止请求的回执可能早于进程退出。
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if _, err := presence(directory); backgroundUnavailable(err) {
			return response.Status, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return response.Status, errors.New("等待后台退出超时")
}

// PreservePaused 在停后台之前记录真实暂停项；成功交接后由新版后台消费，准备失败则清除本次标记。
func PreservePaused(data string) (func(), error) {
	marked := []string{}
	cleanup := func() {
		for _, filename := range marked {
			_ = os.Remove(filename)
		}
	}
	directories, err := StateDirectories(data)
	if err != nil {
		return cleanup, err
	}
	// 根目录的暂停状态由更新计划单独处理，服务器暂停标记只写进各自子目录。
	for _, directory := range directories[1:] {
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
	if err = StopChildAgents(data); err == nil {
		_, err = StopRootForUpdate(data)
	}
	if err != nil {
		cleanup()
	}
	return err
}
