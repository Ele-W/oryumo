package desktop

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// ConnectionTarget 是原生层生成的有限连接描述，界面不能传入程序路径、命令或任意 URL。
type ConnectionTarget struct {
	Kind    string
	Address string
	Host    string
	Port    string
	User    string
}

// ConfigureConnectionLauncher 只由原生窗口注入；测试替身可以核对参数而不打开真实远程会话。
func ConfigureConnectionLauncher(a *App, open func(ConnectionTarget) error) { a.openConnection = open }

// shortcutHostname 只允许域名和 IP；拒绝命令选项、空格、控制字符及终端转义内容。
var shortcutHostname = regexp.MustCompile(`^[a-zA-Z0-9](?:[a-zA-Z0-9.-]{0,251}[a-zA-Z0-9.])?$`)

// sshUsername 只接受常见账户名，禁止把用户名变成命令选项、额外参数或终端控制字符。
var sshUsername = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

// connectionUser 只为 SSH 设置可选用户名；空值沿用用户自己的 OpenSSH 配置。
func connectionUser(target *ConnectionTarget, user string) error {
	user = strings.TrimSpace(user)
	if target.Kind != "ssh" || user == "" {
		return nil
	}
	if !sshUsername.MatchString(user) {
		return errors.New("SSH 用户名只能包含字母、数字、下划线、点和短横线，且不能以短横线开头")
	}
	target.User = user
	return nil
}

// connectionTarget 把服务端隧道转换为固定类型的原生操作，不调用 shell 解释拼接命令。
func connectionTarget(tunnel domain.Tunnel, kind string) (ConnectionTarget, error) {
	if tunnel.Private {
		return ConnectionTarget{}, errors.New("私密隧道需要登录所属账号后打开")
	}
	if !tunnel.Enabled || tunnel.State != "running" || tunnel.Version != tunnel.AppliedVersion {
		return ConnectionTarget{}, errors.New("隧道尚未运行或配置尚未生效，请先运行诊断")
	}
	if kind != "web" && kind != "rdp" && kind != "ssh" {
		return ConnectionTarget{}, errors.New("不支持的连接类型")
	}
	endpoint := tunnel.PublicEndpoint
	if tunnel.Protocol == "http" {
		if kind != "web" {
			return ConnectionTarget{}, errors.New("HTTP 隧道请使用网页入口")
		}
		address, err := url.Parse(tunnel.AccessURL)
		if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.User != nil || address.RawQuery != "" || address.Fragment != "" || (address.Path != "" && address.Path != "/") {
			return ConnectionTarget{}, errors.New("隧道网页地址无效")
		}
		port := address.Port()
		if port == "" {
			port = "80"
			if address.Scheme == "https" {
				port = "443"
			}
		}
		endpoint = net.JoinHostPort(address.Hostname(), port)
	} else if tunnel.Protocol != "tcp" {
		return ConnectionTarget{}, errors.New("当前协议尚不支持快捷连接")
	}
	host, port, err := net.SplitHostPort(endpoint)
	number, portErr := strconv.Atoi(port)
	if err != nil || portErr != nil || number < 1 || number > 65535 || (net.ParseIP(host) == nil && !shortcutHostname.MatchString(host)) {
		return ConnectionTarget{}, errors.New("隧道公开地址无效")
	}
	target := ConnectionTarget{Kind: kind, Address: net.JoinHostPort(host, port), Host: host, Port: port}
	if kind == "web" {
		target.Address = "http://" + target.Address
		if tunnel.Protocol == "http" {
			target.Address = tunnel.AccessURL
		}
	}
	return target, nil
}

// OpenTunnel 每次启动前重新核对设备权限和生效版本，不能用旧列表或其他服务器的隧道标识启动连接。
func (a *App) OpenTunnel(serverID, tunnelID, kind string) error {
	return a.OpenTunnelAs(serverID, tunnelID, kind, "")
}

// OpenTunnelAs 在核对最新隧道状态后设置可选 SSH 用户名，密码始终由系统工具处理。
func (a *App) OpenTunnelAs(serverID, tunnelID, kind, user string) error {
	response, err := a.workbenchCall(serverID, "key-workspace", "")
	if err != nil {
		return err
	}
	if response.Workspace == nil {
		return errors.New("后台版本尚不支持快捷连接，请更新完整客户端包")
	}
	if !response.Status.Connected || !response.Workspace.Connected {
		return errors.New("设备当前未连接，请先恢复本机连接")
	}
	for _, tunnel := range response.Workspace.Items {
		if tunnel.ID != tunnelID {
			continue
		}
		// 新服务端的全部入口都受访问控制，不能再把裸公网端口交给系统工具绕过身份验证。
		if tunnel.AccessControlled {
			return a.openAuthorizedTunnel(serverID, tunnelID, kind, user)
		}
		target, err := connectionTarget(tunnel, kind)
		if err != nil {
			return err
		}
		if err := connectionUser(&target, user); err != nil {
			return err
		}
		if a.openConnection == nil {
			return errors.New("原生连接入口尚未就绪")
		}
		return a.openConnection(target)
	}
	return errors.New("隧道已移除或不属于当前设备，请刷新工作台")
}
