package desktopupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

const isMac = runtime.GOOS == "darwin"
const statusFile = "desktop-update-status.json"
const stagePrefix = "OryumoConnect-update-"

type Install struct {
	Dir   string `json:"dir"`
	State string `json:"state"`
}

func Locate(agent, state string) (Install, error) {
	agent, err := filepath.EvalSymlinks(agent)
	if err != nil || filepath.Base(agent) != agentName() {
		return Install{}, errors.New("请从完整的桌面安装包运行更新")
	}
	dir := filepath.Dir(agent)
	if isMac {
		if filepath.Base(dir) != "MacOS" || filepath.Base(filepath.Dir(dir)) != "Contents" {
			return Install{}, errors.New("找不到 macOS 应用目录")
		}
		dir = filepath.Dir(filepath.Dir(dir))
	}
	i := Install{Dir: dir, State: state}
	if !validManifest(dir, Version) || !regular(i.client(dir)) {
		return Install{}, errors.New("当前目录缺少匹配的桌面发行信息，请先解压完整客户端")
	}
	return i, nil
}

// executableName 使安装目录、更新清单与平台实际的可执行文件名称保持一致。
func executableName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}
func agentName() string  { return executableName("oryumo-agent") }
func clientName() string { return executableName("oryumo-connect") }

func (i Install) agent(root string) string {
	if isMac {
		return filepath.Join(root, "Contents", "MacOS", agentName())
	}
	return filepath.Join(root, agentName())
}

func (i Install) client(root string) string {
	if isMac {
		return filepath.Join(root, "Contents", "MacOS", "oryumo-connect")
	}
	return filepath.Join(root, clientName())
}

func (i Install) stagingParent() string {
	if isMac {
		return filepath.Dir(i.Dir)
	}
	return i.Dir
}

func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

type plan struct {
	Install
	Current string `json:"current"`
	Next    string `json:"next"`
	Window  int    `json:"window"`
	Bridge  int    `json:"bridge"`
	Restart bool   `json:"restart"`
	Paused  bool   `json:"paused"`
}

type restoreFailure struct{ error }

type Staged struct {
	dir string
	plan
}

func (i Install) Prepare(release Release) (*Staged, error) {
	return i.prepare(release.Version, release.download)
}

func (i Install) prepare(version string, download func(string) error) (*Staged, error) {
	if !validVersion(Version) || !validVersion(version) || !newer(version, Version) {
		return nil, errors.New("新版本号无效")
	}
	dir, err := os.MkdirTemp(i.stagingParent(), stagePrefix)
	if err != nil {
		return nil, errors.New("客户端目录不可写，请先将应用移到可写位置")
	}
	s := &Staged{dir: dir, plan: plan{Install: i, Current: Version, Next: version}}
	if err = s.populate(download); err != nil {
		s.Clean()
		return nil, err
	}
	return s, nil
}

func (s *Staged) populate(download func(string) error) error {
	if err := localagent.PrepareDirectory(s.dir); err != nil {
		return err
	}
	archive := filepath.Join(s.dir, "package.zip")
	if err := download(archive); err != nil {
		return err
	}
	payload := filepath.Join(s.dir, "payload")
	root, err := unpack(archive, payload)
	if err != nil {
		return err
	}
	if err = s.validate(root); err != nil {
		return err
	}
	if err = copyFile(s.agent(s.Dir), filepath.Join(s.dir, agentName()), 0700); err != nil {
		return err
	}
	return os.Remove(archive)
}

func (s *Staged) validate(root string) error {
	if !validManifest(root, s.Next) || !regular(s.client(root)) || !regular(s.agent(root)) ||
		(!isMac && !regular(filepath.Join(root, "COPYING"))) {
		return errors.New("更新包缺少匹配版本的客户端文件")
	}
	return verifyPackage(root, s.client(root), s.agent(root))
}

func (s *Staged) Clean() { os.RemoveAll(s.dir) }

func (s *Staged) Launch(restart, paused bool) error {
	s.Window, s.Bridge = os.Getppid(), os.Getpid()
	s.Restart, s.Paused = restart, paused
	path := filepath.Join(s.dir, "plan.json")
	if err := writeJSON(path, s.plan); err != nil {
		return err
	}
	process, err := startDetached(filepath.Join(s.dir, agentName()), "-desktop-apply-update", path)
	if err != nil {
		return errors.New("无法启动更新程序")
	}
	process.Release()
	return nil
}

func Run(path string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var p plan
	dir := filepath.Dir(path)
	if len(data) > 8192 || json.Unmarshal(data, &p) != nil || filepath.Base(path) != "plan.json" ||
		!strings.HasPrefix(filepath.Base(dir), stagePrefix) ||
		p.Current != Version || !validVersion(Version) || !validVersion(p.Next) ||
		!newer(p.Next, p.Current) || p.Window <= 1 || p.Bridge <= 1 {
		return errors.New("更新计划无效")
	}
	p.Dir, err = filepath.EvalSymlinks(p.Dir)
	if err != nil || filepath.Dir(dir) != p.stagingParent() {
		return errors.New("更新安装位置无效")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil || executable != filepath.Join(dir, agentName()) {
		return errors.New("更新程序位置无效")
	}
	s := &Staged{dir: dir, plan: p}
	lock, err := acquireLock(filepath.Join(p.State, "desktop-update.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	if !validManifest(p.Dir, p.Current) {
		return errors.New("客户端版本已变化")
	}

	// Another open window can keep the old files locked. Bound all waits.
	err = s.apply()
	if err == nil {
		cleanStage(s.dir)
		return nil
	}
	writeStatus(p.State, "更新未完成："+err.Error(), true)
	var damaged restoreFailure
	if errors.As(err, &damaged) || !validManifest(p.Dir, p.Current) {
		return err
	}
	if p.Restart {
		p.Install.Resume(p.Paused)
	}
	if !processRunning(p.Window) {
		if window, launchErr := s.openWindow(""); launchErr == nil {
			window.Release()
		}
	}
	cleanStage(s.dir)
	return err
}

func (s *Staged) apply() error {
	root := filepath.Join(s.dir, "payload")
	if isMac {
		root = filepath.Join(root, macBundleName)
	}
	if err := s.validate(root); err != nil {
		return err
	}
	if !waitFor(20*time.Second, func() bool { return !processRunning(s.Window) && !processRunning(s.Bridge) }) {
		return errors.New("旧窗口未退出，请关闭其他窗口后重试")
	}
	if s.Restart && !waitFor(6*time.Second, func() bool { return !agentPresent(s.State) }) {
		return errors.New("旧后台仍在运行")
	}
	// 仅 macOS 临时签名在版本间改变钥匙串身份。旧凭据一直保留到新窗口确认就绪。
	var adopted []updateCredential
	defer func() {
		for _, item := range adopted {
			clear(item.payload)
		}
	}()
	discard := func(candidate string) {
		for _, item := range adopted {
			_ = s.transfer(candidate, item.directory, "discard", item.payload)
		}
	}
	if isMac {
		directories, err := desktopipc.StateDirectories(s.State)
		if err != nil {
			return err
		}
		for _, directory := range directories {
			payload, err := localagent.ReadUpdateBinding(directory)
			if err != nil {
				discard(root)
				return errors.New("暂时无法读取本机凭据，保留当前版本")
			}
			if len(payload) == 0 {
				continue
			}
			if err = s.transfer(root, directory, "adopt", payload); err != nil {
				clear(payload)
				discard(root)
				return errors.New("新版本无法接收本机设备凭据")
			}
			adopted = append(adopted, updateCredential{directory, payload})
		}
	}
	rollback, err := swapInstall(s.Dir, root, s.dir)
	if err != nil {
		discard(root)
		return err
	}
	var window, agent *os.Process
	var windowDone chan struct{}
	err = func() error {
		if s.Restart {
			agent, err = s.restartAgent()
			if err != nil || !waitFor(8*time.Second, func() bool { return agentPresent(s.State) }) {
				return errors.New("新版本后台未就绪")
			}
		}
		marker := filepath.Join(s.dir, "ready")
		writeStatus(s.State, "已更新至 "+s.Next, false)
		window, err = s.openWindow(marker)
		if err != nil {
			return errors.New("新版本窗口启动失败")
		}
		windowDone = make(chan struct{})
		go func() { window.Wait(); close(windowDone) }()
		var ready bool
		waitFor(15*time.Second, func() bool {
			select {
			case <-windowDone:
				return true
			default:
				version, readErr := os.ReadFile(marker)
				ready = readErr == nil && string(version) == s.Next
				return ready
			}
		})
		if !ready {
			return errors.New("新版本窗口启动失败")
		}
		if agent != nil {
			agent.Release()
		}
		for _, item := range adopted {
			_ = localagent.FinishUpdateBinding(item.directory)
		}
		return nil
	}()
	if err == nil {
		return nil
	}
	// Stop the candidate before restoring any executable it mapped.
	if window != nil {
		window.Kill()
		<-windowDone
	}
	if agent != nil {
		agent.Kill()
		agent.Wait()
	}
	// 多服务器候选窗口可能已经启动独立 Agent，回退前逐项退出并保留暂停状态。
	if stopErr := stopWorkspaceForRollback(s.State); stopErr != nil {
		return restoreFailure{fmt.Errorf("更新失败，无法停止新版后台：%w", stopErr)}
	}
	discard(s.Dir)
	if rollbackErr := rollback(); rollbackErr != nil {
		return restoreFailure{fmt.Errorf("%v；恢复旧版本失败，备份位于 %s", err, s.dir)}
	}
	return err
}

// updateCredential 的敏感内容只存放于内存，交接完成后清除。
type updateCredential struct {
	directory string
	payload   []byte
}

// transfer 通过匿名管道将一个服务器的身份交给新版后台。
func (s *Staged) transfer(root, directory, operation string, payload []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.agent(root), "-desktop-binding-handoff", operation, "-state-dir", directory)
	cmd.Stdin = bytes.NewReader(payload)
	hidden(cmd)
	return cmd.Run()
}

func (i Install) Resume(paused bool) {
	if !waitFor(5*time.Second, func() bool { return !agentPresent(i.State) }) {
		return
	}
	restart := Staged{plan: plan{Install: i, Paused: paused}}
	if process, err := restart.restartAgent(); err == nil {
		process.Release()
	}
}

func (s *Staged) restartAgent() (*os.Process, error) {
	args := []string{"-desktop-service", "-state-dir", s.State}
	if s.Paused {
		args = append(args, "-desktop-paused")
	}
	return startDetached(s.agent(s.Dir), args...)
}

func (s *Staged) openWindow(marker string) (*os.Process, error) {
	args := []string{"--state-dir", s.State}
	if marker != "" {
		args = append(args, "--update-ready", marker)
	}
	return startDetached(s.client(s.Dir), args...)
}

func agentPresent(dir string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Millisecond)
	defer cancel()
	_, err := localagent.Call(ctx, dir, localagent.Request{Operation: "presence"})
	return err == nil
}

func waitFor(duration time.Duration, predicate func() bool) bool {
	until := time.Now().Add(duration)
	for time.Now().Before(until) {
		if predicate() {
			return true
		}
		time.Sleep(80 * time.Millisecond)
	}
	return false
}

func copyFile(from, to string, mode os.FileMode) error {
	input, err := os.Open(from)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	closeErr := output.Close()
	return errors.Join(err, closeErr)
}

func writeJSON(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

type Status struct {
	Message string `json:"message"`
	Failed  bool   `json:"failed"`
}

func writeStatus(dir, message string, failed bool) {
	writeJSON(filepath.Join(dir, statusFile), Status{Message: message, Failed: failed})
}

func ReadStatus(dir string) Status {
	path := filepath.Join(dir, statusFile)
	data, err := os.ReadFile(path)
	var status Status
	if err == nil && len(data) < 4096 && json.Unmarshal(data, &status) == nil {
		os.Remove(path)
	}
	return status
}
