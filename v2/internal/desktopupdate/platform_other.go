//go:build !windows && !darwin && !linux

package desktopupdate

import (
	"errors"
	"os"
	"os/exec"
)

var unsupported = errors.New("当前平台未提供桌面更新")

// startDetached 在未提供桌面更新的平台明确拒绝启动，避免把空实现误认为成功。
func startDetached(string, ...string) (*os.Process, error)     { return nil, unsupported }
func hidden(*exec.Cmd)                                         {}
func processRunning(int) bool                                  { return false }
func acquireLock(string) (*os.File, error)                     { return nil, unsupported }
func verifyPackage(string, string, string) error               { return unsupported }
func swapInstall(string, string, string) (func() error, error) { return nil, unsupported }
func cleanStage(string)                                        {}

func (Install) CleanCompleted() {}
