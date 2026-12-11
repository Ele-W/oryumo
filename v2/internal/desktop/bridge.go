package desktop

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

type bridgeRequest struct {
	Operation  string             `json:"operation"`
	Profile    desktopnet.Profile `json:"profile"`
	Username   string             `json:"username"`
	Password   string             `json:"password"`
	Argument   string             `json:"argument"`
	Method     string             `json:"method"`
	Path       string             `json:"path"`
	Body       json.RawMessage    `json:"body"`
	Confirm    bool               `json:"confirm"`
	Kind       string             `json:"kind"`
	SSHUser    string             `json:"ssh_user"`
	ServerID   string             `json:"server_id"`
	Name       string             `json:"name"`
	Key        string             `json:"key"`
	Enabled    bool               `json:"enabled"`
	Mode       string             `json:"mode"`
	Appearance Appearance         `json:"appearance"`
}

type bridgeResponse struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// RunBridge serves one window over its inherited pipes. Session cookies remain
// in this process. The separate desktop service owns the device and data channel.
func RunBridge(input io.Reader, output io.Writer, dir string) error {
	if dir == "" {
		base, err := os.UserConfigDir()
		if runtime.GOOS == "windows" {
			base, err = os.UserCacheDir() // Reuse the Wails device binding and data directory.
		}
		if err != nil {
			return err
		}
		dir = filepath.Join(base, "OryumoConnect")
	}
	full, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err = localagent.PrepareDirectory(full); err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	app := New(full, func() error {
		process, err := SpawnAgent(path, full)
		if err == nil {
			go process.Wait()
		}
		return err
	})
	defer app.ShutdownWindow()
	// 连接工具在原生桥接层启动，Rust 界面只能传固定类型和隧道标识。
	ConfigureConnectionLauncher(app, OpenSystemConnection)
	// 自启登记窗口程序，后台桥接和每个服务器 Agent 均保持固定的同目录程序入口。
	windowName := "oryumo-connect"
	if runtime.GOOS == "windows" {
		windowName += ".exe"
	}
	app.windowExecutable = filepath.Join(filepath.Dir(path), windowName)
	ConfigureServerLauncher(app, func(dir string) error {
		process, err := SpawnAgent(path, dir)
		if err == nil {
			go process.Wait()
		}
		return err
	})
	updater := updateSession{executable: path, lookup: desktopupdate.Check}
	if install, err := desktopupdate.Locate(path, full); err == nil {
		install.CleanCompleted()
	}

	reader := bufio.NewScanner(input)
	reader.Buffer(make([]byte, 4096), 128<<10)
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	for reader.Scan() {
		var req bridgeRequest
		response := bridgeResponse{}
		if err = json.Unmarshal(reader.Bytes(), &req); err == nil {
			response.Value, err = dispatchBridge(app, &updater, req)
		} else {
			err = errors.New("桌面请求格式无效")
		}
		if err != nil {
			response.Value = nil
			response.Error = err.Error()
		}
		if err = encoder.Encode(response); err != nil {
			return err
		}
	}
	return reader.Err()
}

func dispatchBridge(app *App, updater *updateSession, req bridgeRequest) (any, error) {
	switch req.Operation {
	case "boot":
		legacyError := localagent.BindingStatus(app.dir)
		// 区分用户已经保存的首台地址与程序内置的回环示例，升级后保留原草稿。
		_, profileErr := os.Stat(filepath.Join(app.dir, "connection.json"))
		return struct {
			BootInfo
			Version       string               `json:"version"`
			Update        desktopupdate.Status `json:"update"`
			LegacyBinding bool                 `json:"legacy_binding"`
			ProfileSaved  bool                 `json:"profile_saved"`
		}{app.Boot(), desktopupdate.Version, desktopupdate.ReadStatus(app.dir), legacyError == nil, profileErr == nil}, nil
	case "check_update":
		return updater.check()
	case "poll_update":
		// 标题栏仅查询后台缓存，不会自动下载或安装更新。
		return updater.poll(), nil
	case "open_repository":
		// 地址固定为本项目首页，沿用三平台的默认浏览器入口。
		if app.openConnection == nil {
			return nil, errors.New("当前系统无法打开默认浏览器")
		}
		return nil, app.openConnection(ConnectionTarget{Kind: "web", Address: "https://github.com/Ele-W/oryumo"})
	case "install_update":
		return nil, updater.install(app, req.Argument)
	case "login":
		return app.Login(req.Profile, req.Username, req.Password)
	case "personal_login":
		return app.personalLogin(req.Profile.Server, req.Username, req.Password, req.Enabled)
	case "personal_restore":
		return app.restorePersonal()
	case "request":
		return app.Request(req.Method, req.Path, string(req.Body))
	case "device_request":
		return app.deviceRequest(req.ServerID, req.Method, req.Path, string(req.Body))
	case "access_endpoint":
		return app.authorizedEndpoint(req.Argument, req.ServerID, false)
	case "open_authorized_tunnel":
		return nil, app.openAuthorizedTunnel(req.ServerID, req.Argument, req.Kind, req.SSHUser)
	case "workspace":
		return app.GetTunnelWorkspace(req.ServerID)
	case "local_sources":
		return app.localSources(req.Enabled)
	// 通用 TCP 的本机入口仅返回给启动本次登录的原生窗口。
	case "private_endpoint":
		return app.privateEndpoint(req.Argument, false)
	case "open_account_tunnel":
		return nil, app.openAccountTunnel(req.Argument, req.Kind, req.SSHUser)
	// 草稿先保存到本机，已接入设备用自身凭据发布；账号模式仍核对同源归属。
	case "drafts":
		return app.workspaceDrafts(req.Enabled, req.Confirm)
	case "save_draft":
		return nil, app.saveDraft(req)
	case "publish_draft":
		return app.publishDraftResult(req.Argument, req.Body), nil
	case "favorite_seeds":
		return app.favoriteSeeds()
	case "favorites":
		return app.personalFavorites(req.Argument, req.Enabled)
	case "diagnose":
		if req.Profile.Server != "" {
			return app.RunDiagnosticsDraft(req.ServerID, req.Argument, req.Profile)
		}
		return app.RunDiagnostics(req.ServerID, req.Argument)
	case "open_tunnel":
		return nil, app.OpenTunnelAs(req.ServerID, req.Argument, req.Kind, req.SSHUser)
	case "servers":
		return app.ListServers()
	case "maintenance_connections":
		return app.maintenanceConnections()
	case "root_connection_action":
		// 根目录的新式设备绑定与导入配置使用同一种密钥权限；移除仍需单独确认。
		if req.Argument != "start" && req.Argument != "pause" {
			return nil, errors.New("本机连接操作无效")
		}
		return app.DeviceAction(req.Argument, false)
	case "import_config":
		// 空路径由原生选择器获取，取消返回空值；测试可传入隔离的配置文件路径。
		filename := req.Argument
		if filename == "" {
			var err error
			filename, err = selectClientConfig()
			if err != nil || filename == "" {
				return nil, err
			}
		}
		record, err := app.ImportClientConfig(filename)
		if err == nil {
			err = app.attachLocalDrafts(record.ID)
		}
		// 配置已经接入时保留记录，草稿归属失败可由用户继续查看本机状态。
		return record, err
	case "create_server":
		// 新客户端将新建项直接写进服务器列表，旧客户端仍可保存自己的默认连接参数。
		return app.CreateServer(req.Name, req.Profile)
	case "save_profile":
		if req.ServerID != "" {
			return app.SaveServerProfile(req.ServerID, req.Profile)
		}
		return app.SaveProfile(req.Profile)
	case "connect_server":
		if req.ServerID != "" {
			return app.ConnectServer(req.ServerID, req.Key)
		}
		return app.AddServer(req.Name, req.Profile, req.Key)
	case "server_action":
		return app.ServerAction(req.ServerID, req.Argument)
	case "remove_server":
		return nil, app.RemoveServer(req.ServerID, req.Confirm)
	case "stop_all":
		return nil, app.StopAllServers(req.Confirm)
	case "start_saved":
		return nil, app.StartSavedServers()
	case "appearance":
		return app.GetAppearance()
	case "save_appearance":
		return app.SetAppearance(req.Appearance)
	case "system_dark":
		return SystemDark(), nil
	case "startup":
		return app.GetAutoStart()
	case "save_startup":
		return app.SetAutoStart(req.Enabled, req.Mode)
	case "local":
		return app.Local(req.Argument)
	case "bind":
		return app.BindDevice(req.Argument)
	case "bind_personal":
		return app.bindDevice(req.Argument, true)
	case "logout":
		return nil, app.Logout()
	case "reset":
		return nil, app.ResetLocal(req.Confirm)
	default:
		return nil, errors.New("桌面操作无效")
	}
}
