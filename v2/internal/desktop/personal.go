package desktop

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// personalLogin 为已配置来源复用公开 CA 和 Bridge，首次使用的来源默认校验证书。
func (a *App) personalLogin(origin, username, password string, remember bool) (desktopnet.Response, error) {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return desktopnet.Response{}, errors.New("请填写完整的管理地址")
	}
	p := desktopnet.Profile{Server: origin, Bridge: net.JoinHostPort(u.Hostname(), "8025")}
	a.mu.Lock()
	saved := a.settings
	a.mu.Unlock()
	if saved.Server == origin {
		p = saved
	}
	records, err := a.readServers()
	if err != nil {
		return desktopnet.Response{}, err
	}
	for _, r := range records {
		if r.Profile.Server == origin {
			p = r.Profile
			break
		}
	}
	return a.login(p, username, password, false, remember)
}

// localSource 标出本机绑定的来源；每个服务器仍使用自己的设备身份。
type localSource struct {
	ServerID  string                 `json:"server_id"`
	Name      string                 `json:"name"`
	Workspace domain.DeviceWorkspace `json:"workspace"`
	// 共享清单由同一来源的设备凭据授权，未授权设备不会出现在此字段。
	Catalog domain.SharedCatalog `json:"catalog"`
	Error   string               `json:"error,omitempty"`
}

// localSources 并发恢复已有后台并读取绑定设备；显式刷新还会重试连接，定时读取保留用户暂停状态。
func (a *App) localSources(reconnect ...bool) ([]localSource, error) {
	records, err := a.readServers()
	if err != nil {
		return nil, err
	}
	type sourceRecord struct{ serverID, name, dir string }
	host, _ := os.Hostname()
	inputs := []sourceRecord{{"", host, a.dir}}
	for _, record := range records {
		dir, err := a.serverDirectory(record.ID)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, sourceRecord{record.ID, record.Name, dir})
	}
	// 保持配置顺序且各项独立等待，故障来源不会阻塞其他设备恢复上线。
	slots := make([]*localSource, len(inputs))
	var pending sync.WaitGroup
	for index, input := range inputs {
		if localagent.BindingStatus(input.dir) != nil {
			continue
		}
		pending.Go(func() {
			serverID, name, dir := input.serverID, input.name, input.dir
			operation := "key-workspace"
			if len(reconnect) > 0 && reconnect[0] {
				operation = "key-refresh"
			}
			response, e := a.workbenchCall(serverID, operation, "")
			var w domain.DeviceWorkspace
			if e == nil {
				if response.Workspace == nil {
					e = errors.New("后台尚不支持刷新连接，请更新完整客户端安装包")
				} else {
					w = *response.Workspace
					w.Connected = w.Connected && response.Status.Connected
				}
			}
			// 离线及旧服务端也返回空数组，避免窗口把空共享清单当作无效快照。
			source := localSource{ServerID: serverID, Name: name, Workspace: w, Catalog: domain.SharedCatalog{Devices: []domain.Device{}, Items: []domain.Tunnel{}}}
			if e != nil {
				source.Error = e.Error()
				// 离线时仍按本机绑定记录识别归属，以便保存和修改待同步草稿。
				_, source.Workspace.DeviceID, _ = localagent.BindingIdentity(dir)
			} else if !w.Connected {
				switch {
				case response.Status.Error != "":
					source.Error = response.Status.Error
				case !response.Status.Running:
					source.Error = "本机连接已暂停，点击刷新可恢复连接"
				default:
					source.Error = "尚未连上服务器，后台正在重连；请检查网络、Agent 端口及服务端连接许可"
				}
			}
			if w.Management {
				reply, err := a.deviceRequest(serverID, "GET", "/shared/catalog", "")
				if err != nil || reply.Status != 200 || json.Unmarshal([]byte(reply.Body), &source.Catalog) != nil {
					if source.Error != "" {
						source.Error += "；"
					}
					source.Error += "授权设备列表读取失败，请刷新并检查服务器连接或白名单"
				}
			}
			slots[index] = &source
		})
	}
	pending.Wait()
	sources := []localSource{}
	for _, source := range slots {
		if source != nil {
			sources = append(sources, *source)
		}
	}
	return sources, nil
}

// openAccountTunnel 以登录会话重新读取目标及设备在线状态，系统启动参数沿用原生白名单。
func (a *App) openAccountTunnel(id, kind, user string) error {
	res, err := a.Request("GET", "/tunnels/"+id, "")
	if err != nil {
		return err
	}
	var t domain.Tunnel
	if res.Status != 200 || json.Unmarshal([]byte(res.Body), &t) != nil || t.ID != id {
		return errors.New("隧道已移除或账户会话已失效")
	}
	res, err = a.Request("GET", "/devices/"+t.DeviceID+"/tunnels", "")
	if err != nil {
		return err
	}
	var w domain.DeviceWorkspace
	if res.Status != 200 || json.Unmarshal([]byte(res.Body), &w) != nil || w.DeviceID != t.DeviceID || !w.Connected {
		return errors.New("设备未在线，请先刷新连接")
	}
	for _, current := range w.Items {
		if current.ID != id {
			continue
		}
		// 所属账号同样使用认证流，无须把办公电脑公网 IP 额外加入白名单。
		if current.AccessControlled {
			return a.openAuthorizedTunnel("", id, kind, user)
		}
		// 私密连接通过当前账号的本机入口调用系统工具，访客入口不经过此分支。
		if current.Private {
			endpoint, err := a.privateEndpoint(current.ID, kind == "web")
			if err != nil {
				return err
			}
			current.Private = false
			current.PublicEndpoint = endpoint
			current.AccessURL = "http://" + endpoint
		}
		target, err := connectionTarget(current, kind)
		if err != nil {
			return err
		}
		if err = connectionUser(&target, user); err != nil {
			return err
		}
		if a.openConnection == nil {
			return errors.New("系统连接工具不可用")
		}
		return a.openConnection(target)
	}
	return errors.New("当前设备没有这条隧道")
}

// favoriteSeeds 为登录后的首次合并收集旧账户收藏以及同源的访客收藏。断开、删除的绑定不推送到其他来源。
func (a *App) favoriteSeeds() ([]string, error) {
	a.mu.Lock()
	if a.client == nil {
		a.mu.Unlock()
		return nil, errors.New("请先登录")
	}
	origin, owner := a.client.Profile.Server, a.client.Account
	a.mu.Unlock()
	seeds, err := readFavoriteMarks(a.favoriteDirectory(origin + "\x00" + owner))
	if err != nil {
		return nil, err
	}
	guest, err := readFavoriteMarks(a.favoriteDirectory("guest"))
	if err != nil {
		return nil, err
	}
	origins := map[string]string{}
	for _, key := range guest {
		server, id, ok := strings.Cut(key, "/")
		if !ok || len(id) != 64 {
			continue
		}
		bound, known := origins[server]
		if !known {
			dir := a.dir
			if server != "" {
				dir, err = a.serverDirectory(server)
				if err != nil {
					continue
				}
			}
			bound, _, _ = localagent.BindingIdentity(dir)
			origins[server] = bound
		}
		if bound == origin {
			seeds = append(seeds, id)
		}
	}
	return seeds, nil
}

// personalFavorite 为每条收藏保存独立标记，按服务器和已验证账户隔离；不同窗口修改不同隧道不会互相覆盖。
func (a *App) personalFavorites(id string, enabled bool) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	scope := "guest"
	if a.client != nil {
		scope = a.client.Profile.Server + "\x00" + a.client.Account
	}
	dir := a.favoriteDirectory(scope)
	if id != "" {
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
		if enabled {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(dir, sum), []byte(id), 0600); err != nil {
				return nil, err
			}
		} else if err := os.Remove(filepath.Join(dir, sum)); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return readFavoriteMarks(dir)
}

// favoriteDirectory 沿用此前的目录格式，以便升级后迁移现存标记。
func (a *App) favoriteDirectory(scope string) string {
	return filepath.Join(a.dir, "favorites", fmt.Sprintf("%x", sha256.Sum256([]byte(scope))))
}

// readFavoriteMarks 仅读取内容与文件名摘要相符的记录。
func readFavoriteMarks(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	values := []string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err == nil && len(data) <= 256 && fmt.Sprintf("%x", sha256.Sum256(data)) == e.Name() {
			values = append(values, string(data))
		}
	}
	return values, nil
}
