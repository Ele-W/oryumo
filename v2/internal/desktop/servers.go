package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Ele-W/oryumo/v2/internal/desktopipc"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// serverRecord 只保存公开连接信息；各服务器的设备身份使用当前系统的安全存储并按目录隔离。
type serverRecord struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Profile   desktopnet.Profile `json:"profile"`
	CreatedAt int64              `json:"created_at"`
	LoadError error              `json:"-"`
}

// ServerConnection 汇总单个服务器的真实状态；设备令牌和原始接入密钥从不返回界面。
type ServerConnection struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Profile desktopnet.Profile `json:"profile"`
	Status  localagent.Status  `json:"status"`
	Error   string             `json:"error,omitempty"`
}

// ConfigureServerLauncher 从固定的同目录 Agent 注入启动器，不接受来自前端的程序路径。
func ConfigureServerLauncher(a *App, launch func(string) error) { a.launchServer = launch }

// serverDirectory 仅接受本机随机生成的标识，拒绝目录穿越与任意文件访问。
func (a *App) serverDirectory(id string) (string, error) {
	if len(id) != 16 {
		return "", errors.New("服务器配置标识无效")
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", errors.New("服务器配置标识无效")
	}
	return filepath.Join(a.dir, "servers", "OryumoConnect-"+id), nil
}

// readServers 跳过已移除配置保留的空目录；损坏或不匹配的配置不会被自动信任。
func (a *App) readServers() ([]serverRecord, error) {
	entries, err := os.ReadDir(filepath.Join(a.dir, "servers"))
	if errors.Is(err, os.ErrNotExist) {
		return []serverRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	records := []serverRecord{}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "OryumoConnect-") {
			continue
		}
		id := strings.TrimPrefix(entry.Name(), "OryumoConnect-")
		dir, err := a.serverDirectory(id)
		if err != nil {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(dir, "server.json"))
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		fallback := serverRecord{ID: id, Name: "配置异常 · " + id[:6]}
		var record serverRecord
		switch {
		case readErr != nil:
			fallback.LoadError = errors.New("此服务器配置无法读取")
		case json.Unmarshal(data, &record) != nil || record.ID != id:
			fallback.LoadError = errors.New("此服务器配置损坏，请恢复这条记录的备份")
		default:
			if _, err := desktopnet.Normalize(record.Profile); err != nil {
				fallback.LoadError = err
			}
		}
		if fallback.LoadError != nil {
			record = fallback
		}
		records = append(records, record)
	}
	sort.SliceStable(records, func(i, j int) bool {
		if (records[i].LoadError == nil) != (records[j].LoadError == nil) {
			return records[i].LoadError == nil
		}
		return records[i].CreatedAt < records[j].CreatedAt
	})
	return records, nil
}

// serverApp 为每个配置保留独立的状态目录、操作锁和后台启动器，不复用另一服务器的密钥。
func (a *App) serverApp(record serverRecord) *App {
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	if a.servers == nil {
		a.servers = map[string]*App{}
	}
	if child := a.servers[record.ID]; child != nil {
		return child
	}
	dir, _ := a.serverDirectory(record.ID)
	child := New(dir, func() error {
		if a.launchServer == nil {
			return errors.New("多服务器后台启动器不可用")
		}
		return a.launchServer(dir)
	})
	child.settings = record.Profile
	a.servers[record.ID] = child
	return child
}

// serverRecord 查找已持久化的配置；前端不能凭任意路径或标识控制其他后台实例。
func (a *App) findServer(id string) (serverRecord, error) {
	if _, err := a.serverDirectory(id); err != nil {
		return serverRecord{}, err
	}
	records, err := a.readServers()
	if err != nil {
		return serverRecord{}, err
	}
	for _, record := range records {
		if record.ID == id {
			return record, record.LoadError
		}
	}
	return serverRecord{}, errors.New("服务器连接配置不存在")
}

// ListServers 并发查询各自的命名管道，一个服务器的网络或认证故障不会阻塞其他后台连接。
func (a *App) ListServers() ([]ServerConnection, error) {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	records, err := a.readServers()
	if err != nil {
		return nil, err
	}
	result := make([]ServerConnection, len(records))
	var wait sync.WaitGroup
	for index, record := range records {
		wait.Go(func() {
			value := ServerConnection{ID: record.ID, Name: record.Name, Profile: record.Profile}
			status, statusErr := a.serverStatus(record)
			value.Status = status
			if statusErr != nil {
				value.Error = statusErr.Error()
			}
			result[index] = value
		})
	}
	wait.Wait()
	return result, nil
}

// serverStatus reads IPC or stored binding state. It never starts an Agent.
func (a *App) serverStatus(record serverRecord) (localagent.Status, error) {
	if record.LoadError != nil {
		return localagent.Status{}, record.LoadError
	}
	dir, _ := a.serverDirectory(record.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	response, err := localagent.Call(ctx, dir, localagent.Request{Operation: "key-status"})
	if err != nil {
		bindingErr := localagent.BindingStatus(dir)
		if bindingErr != nil && !errors.Is(bindingErr, os.ErrNotExist) {
			return localagent.Status{}, errors.New("本机身份无法读取，请检查安全存储")
		}
		return localagent.Status{Bound: bindingErr == nil}, nil
	}
	if response.Error != "" {
		return response.Status, errors.New(response.Error)
	}
	return response.Status, nil
}

// AddServer 先持久化公开配置再兑换密钥，网络失败时保留待接入项，避免丢失已经兑换的身份。
func (a *App) AddServer(name string, profile desktopnet.Profile, key string) (ServerConnection, error) {
	server, err := a.CreateServer(name, profile)
	if err != nil {
		return ServerConnection{}, err
	}
	return a.ConnectServer(server.ID, key)
}

// CreateServer 保存一条独立的公开配置，无需设备密钥；校验、查重和写入成功后才返回标识。
func (a *App) CreateServer(name string, profile desktopnet.Profile) (ServerConnection, error) {
	profile, err := validateProfile(profile)
	if err != nil {
		return ServerConnection{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = profile.Server
	}
	if utf8.RuneCountInString(name) > 80 || strings.ContainsAny(name, "\r\n\x00") {
		return ServerConnection{}, errors.New("服务器名称最多 80 个可见字符")
	}
	a.serversMu.Lock()
	defer a.serversMu.Unlock()
	records, err := a.readServers()
	if err != nil {
		return ServerConnection{}, err
	}
	if len(records) >= 16 {
		return ServerConnection{}, errors.New("当前最多保存 16 个独立服务器连接")
	}
	for _, record := range records {
		if record.LoadError == nil && strings.EqualFold(record.Profile.Server, profile.Server) && strings.EqualFold(record.Profile.Bridge, profile.Bridge) {
			return ServerConnection{}, errors.New("此服务器连接已存在，请在已有配置中接入或恢复连接")
		}
	}
	random := make([]byte, 8)
	if _, err = rand.Read(random); err != nil {
		return ServerConnection{}, err
	}
	record := serverRecord{ID: hex.EncodeToString(random), Name: name, Profile: profile, CreatedAt: time.Now().UnixNano()}
	dir, _ := a.serverDirectory(record.ID)
	if err = writePublicProfile(filepath.Join(dir, "server.json"), record); err != nil {
		return ServerConnection{}, err
	}
	return ServerConnection{ID: record.ID, Name: record.Name, Profile: profile}, nil
}

// ConnectServer 只兑换指定服务器的密钥；失败结果仍带配置标识，界面可继续重试该项。
func (a *App) ConnectServer(id, key string) (ServerConnection, error) {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	record, err := a.findServer(id)
	if err != nil {
		return ServerConnection{}, err
	}
	value := ServerConnection{ID: record.ID, Name: record.Name, Profile: record.Profile}
	value.Status, err = a.serverApp(record).ConnectWithKey(record.Profile, key)
	if err != nil {
		value.Error = err.Error()
	}
	return value, nil
}

// ServerAction 只控制一个配置；其他服务器的状态目录、后台进程和连接保持独立。
func (a *App) ServerAction(id, operation string) (ServerConnection, error) {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	if operation != "status" && operation != "start" && operation != "pause" {
		return ServerConnection{}, errors.New("不支持的服务器连接操作")
	}
	record, err := a.findServer(id)
	if err != nil {
		return ServerConnection{}, err
	}
	value := ServerConnection{ID: record.ID, Name: record.Name, Profile: record.Profile}
	if operation == "status" {
		value.Status, err = a.serverStatus(record)
	} else {
		value.Status, err = a.serverApp(record).DeviceAction(operation, false)
	}
	if err != nil {
		value.Error = err.Error()
	}
	return value, nil
}

// RemoveServer 先停止对应后台并移除本机身份，再删除唯一公开记录文件；不递归清理目录。
func (a *App) RemoveServer(id string, confirm bool) error {
	a.serverLifecycle.RLock()
	defer a.serverLifecycle.RUnlock()
	if !confirm {
		return errors.New("请先确认停止该服务器连接并移除本机密钥")
	}
	record, err := a.findServer(id)
	if err != nil {
		return err
	}
	child := a.serverApp(record)
	if state, err := child.DeviceAction("forget", true); err != nil || state.DifferentAccount {
		return errors.New("移除该服务器的本机身份失败，请先检查绑定状态")
	}
	if _, err := child.DeviceAction("shutdown", false); err != nil {
		return err
	}
	dir, _ := a.serverDirectory(id)
	return os.Remove(filepath.Join(dir, "server.json"))
}

// StopAllServers 在明确确认后逐个停止本产品后台；部分失败时保留窗口并返回服务器名称。
func (a *App) StopAllServers(confirm bool) error {
	if !confirm {
		return errors.New("请先确认停止所有服务器连接")
	}
	a.serverLifecycle.Lock()
	defer a.serverLifecycle.Unlock()
	// 旧账户模式不能由设备密钥控制，保留明确重置入口，避免误报已停止所有连接。
	legacy, stopLegacy := context.WithTimeout(context.Background(), time.Second)
	rootStatus, rootErr := localagent.Call(legacy, a.dir, localagent.Request{Operation: "key-status"})
	stopLegacy()
	if rootErr == nil && rootStatus.Status.DifferentAccount {
		return errors.New("旧版根目录连接仍在运行，请先在设置中明确重置旧版绑定")
	}
	a.serversStopped.Store(true)
	records, err := a.readServers()
	if err != nil {
		return err
	}
	failed := []string{}
	for _, record := range records {
		dir, _ := a.serverDirectory(record.ID)
		if err := desktopipc.StopAgent(dir); err != nil {
			failed = append(failed, record.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("以下服务器后台尚未确认停止：%s", strings.Join(failed, "、"))
	}
	if rootErr == nil {
		return desktopipc.StopAgent(a.dir)
	}
	return nil
}
