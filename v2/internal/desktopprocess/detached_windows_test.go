//go:build windows

package desktopprocess

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// TestRestrictedJobLaunch 使用真实子进程和禁止脱离的作业复现云端运行器的启动限制。
// 作业只绑定本测试的子进程，不更改测试运行器、用户窗口或系统安全策略。
func TestRestrictedJobLaunch(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("ORYUMO_RESTRICTED_JOB_TEST") != "1" {
		command := exec.Command(executable, "-test.run=^TestRestrictedJobLaunch$", "-test.v")
		command.Env = append(os.Environ(), "ORYUMO_RESTRICTED_JOB_TEST=1")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("受限作业回归失败：%v\n%s", err, output)
		}
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	if err := windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal("无法创建隔离测试作业", err)
	}
	// 先证明原有脱离请求确实被系统拒绝，防止环境未复现却产生无效通过结果。
	blocked := exec.Command(executable, "-test.run=^TestDetachedLeaf$")
	blocked.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_BREAKAWAY_FROM_JOB}
	if err := blocked.Start(); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if err == nil {
			_ = blocked.Wait()
		}
		t.Fatal("未复现禁止脱离作业的拒绝访问错误", err)
	}
	process, err := StartDetached(executable, "-test.run=^TestDetachedLeaf$")
	if err != nil {
		t.Fatal("受限作业中仍无法启动后台", err)
	}
	state, err := process.Wait()
	if err != nil || !state.Success() {
		t.Fatal("受限作业中的真实子进程未正常退出", err)
	}
}

// TestDetachedLeaf 作为独立测试进程的固定入口，成功启动后立即退出，不创建额外后台。
func TestDetachedLeaf(t *testing.T) {}
