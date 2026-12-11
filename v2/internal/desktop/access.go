package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strconv"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// accessCatalog 固定使用当前账号来源，或指定设备的已绑定来源，不跨服务器复用身份。
func (a *App) accessCatalog(source string) (domain.SharedCatalog, error) {
	a.mu.Lock()
	signed := a.client != nil
	a.mu.Unlock()
	var list domain.SharedCatalog
	if signed {
		res, err := a.Request("GET", "/shared/catalog", "")
		if err != nil {
			return list, err
		}
		if res.Status != 200 || json.Unmarshal([]byte(res.Body), &list) != nil {
			return list, errors.New("无法读取授权资源，请检查登录与白名单")
		}
	} else {
		res, err := a.deviceRequest(source, "GET", "/shared/catalog", "")
		if err != nil {
			return list, err
		}
		if res.Status != 200 || json.Unmarshal([]byte(res.Body), &list) != nil {
			return list, errors.New("无法读取设备授权资源，请检查白名单")
		}
	}
	return list, nil
}

// authorizedEndpoint 为受白名单保护的资源建立本用户回环入口，每条实际连接仍由服务器重新授权。
func (a *App) authorizedEndpoint(id, source string, web bool) (string, error) {
	if !localAccessSupported {
		return "", errors.New("当前平台尚未支持用户隔离的本机访问入口")
	}
	list, err := a.accessCatalog(source)
	if err != nil {
		return "", err
	}
	var t domain.Tunnel
	for _, item := range list.Items {
		if item.ID == id {
			t = item
			break
		}
	}
	if t.ID == "" || !t.Enabled || t.State != "running" || t.Version != t.AppliedVersion {
		return "", errors.New("无权访问或隧道尚未生效")
	}
	a.mu.Lock()
	client := a.client
	a.mu.Unlock()
	var open func(context.Context) (net.Conn, error)
	if client != nil {
		open = func(ctx context.Context) (net.Conn, error) { return client.AccessStream(ctx, id) }
	} else {
		dir, _, err := a.workbenchBackground(source)
		if err != nil {
			return "", err
		}
		open = func(ctx context.Context) (net.Conn, error) { return localagent.OpenStream(ctx, dir, id) }
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// 持有同一窗口锁验证身份未切换，避免旧账号入口混入新会话。
	if a.client != client {
		return "", errors.New("访问身份已切换，请重试")
	}
	key := "authorized/" + source + "/" + id
	if web {
		key += "/web"
	}
	if p := a.privatePorts[key]; p != nil {
		return p.address, nil
	}
	if len(a.privatePorts) >= 128 {
		return "", errors.New("本机入口数量已达上限，请重新打开客户端")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &localAccess{address: l.Addr().String(), listener: userListener{l}, cancel: cancel}
	if web {
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			entry.close()
			return "", err
		}
		entry.address = net.JoinHostPort(hex.EncodeToString(nonce[:])+".localhost", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
		if t.Target == "" {
			t.Target = t.PublicEndpoint
			if t.Target == "" {
				t.Target = "localhost"
			}
		}
		go serveAccessWeb(ctx, entry, open, t)
	} else {
		go serveAccessTCP(ctx, entry, open)
	}
	if a.privatePorts == nil {
		a.privatePorts = map[string]*localAccess{}
	}
	a.privatePorts[key] = entry
	return entry.address, nil
}

// openAuthorizedTunnel 只启动受支持的系统连接工具，不能由界面指定程序路径或任意目标。
func (a *App) openAuthorizedTunnel(source, id, kind, user string) error {
	endpoint, err := a.authorizedEndpoint(id, source, kind == "web")
	if err != nil {
		return err
	}
	t := domain.Tunnel{Protocol: "tcp", PublicEndpoint: endpoint, Enabled: true, State: "running", Version: 1, AppliedVersion: 1}
	target, err := connectionTarget(t, kind)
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
