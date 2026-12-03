//go:build !windows && !darwin

package desktopupdate

import (
	"errors"
	"os"
	"os/exec"
)

var unsupported = errors.New("当前平台未提供桌面更新")

func detach(*exec.Cmd)                                         {}
func hidden(*exec.Cmd)                                         {}
func processRunning(int) bool                                  { return false }
func acquireLock(string) (*os.File, error)                     { return nil, unsupported }
func verifyPackage(string, string, string) error               { return unsupported }
func swapInstall(string, string, string) (func() error, error) { return nil, unsupported }
func cleanStage(string)                                        {}

func (Install) CleanCompleted() {}
