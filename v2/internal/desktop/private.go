package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"
)

// localAccess 对应当前办公账号选中的一项服务，退出账号后停止接收及转发。
type localAccess struct {
	address  string
	listener net.Listener
	cancel   context.CancelFunc
}

func (p *localAccess) close() { p.cancel(); p.listener.Close() }

// userListener 按本机发起连接的进程归属过滤，多用户工作站不会共享访问端口。
type userListener struct{ net.Listener }

func (l userListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if sameDesktopUser(c) {
			return c, nil
		}
		c.Close()
	}
}

// privateEndpoint 创建前核对当前账号和配置回执；首次和后续实际连接均重新验证会话。
func (a *App) privateEndpoint(id string, web bool) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	client := a.client
	if client == nil {
		return "", errors.New("请先登录所属账号")
	}
	if !localAccessSupported {
		return "", errors.New("此平台暂未支持受用户隔离的本机私密入口")
	}
	key := id
	if web {
		key += "/web"
	}
	if origin, err := url.Parse(client.Profile.Server); err != nil || (origin.Scheme != "https" && !wire.LoopbackAddress(origin.Host)) {
		return "", errors.New("请改用 HTTPS 登录以访问私密服务")
	}
	// 获取实际目标用于网页 Host，入口归属由服务器对每次业务连接重新校验。
	resp, err := client.Request("GET", "/tunnels/"+id, "")
	if err != nil {
		return "", err
	}
	var t domain.Tunnel
	if resp.Status != 200 || json.Unmarshal([]byte(resp.Body), &t) != nil || t.ID != id || !t.Private || !t.Enabled || t.State != "running" || t.Version != t.AppliedVersion {
		return "", errors.New("请检查登录、私密权限和隧道生效状态")
	}
	if p := a.privatePorts[key]; p != nil {
		return p.address, nil
	}
	if len(a.privatePorts) >= 128 {
		return "", errors.New("本次登录的本机入口已达上限，请退出后重新登录")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	entry := &localAccess{address: l.Addr().String(), listener: userListener{l}, cancel: cancel}
	if web {
		// 随机独立源和严格 Host 校验防止其他网页用重绑定域名借用登录用户的访问权限。
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			entry.close()
			return "", err
		}
		entry.address = net.JoinHostPort(hex.EncodeToString(nonce[:])+".localhost", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
		go servePrivateWeb(ctx, entry, client, t)
	} else {
		go servePrivateTCP(ctx, entry, client, id)
	}
	if a.privatePorts == nil {
		a.privatePorts = make(map[string]*localAccess)
	}
	a.privatePorts[key] = entry
	return entry.address, nil
}

// servePrivateTCP 每个本机连接对应一个独立的远端认证流，仅使用服务端已配置的目标。
func servePrivateTCP(ctx context.Context, p *localAccess, c *desktopnet.Client, id string) {
	serveAccessTCP(ctx, p, func(ctx context.Context) (net.Conn, error) { return c.PrivateStream(ctx, id) })
}

// serveAccessTCP 共用有界转发循环，身份由每条流的打开函数重新验证。
func serveAccessTCP(ctx context.Context, p *localAccess, open func(context.Context) (net.Conn, error)) {
	slots := make(chan struct{}, 64)
	for {
		local, err := p.listener.Accept()
		if err != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer local.Close()
				remote, err := open(ctx)
				if err == nil {
					defer remote.Close()
					wire.Relay(ctx, local, remote)
				}
			}()
		default:
			local.Close()
		}
	}
}

// servePrivateWeb 向默认浏览器提供独立的回环源。网页访问沿用目标服务自身的鉴权。
func servePrivateWeb(ctx context.Context, p *localAccess, c *desktopnet.Client, t domain.Tunnel) {
	serveAccessWeb(ctx, p, func(ctx context.Context) (net.Conn, error) { return c.PrivateStream(ctx, t.ID) }, t)
}

// serveAccessWeb 为网页生成独立回环来源，限制 Host 并逐连接执行访问身份验证。
func serveAccessWeb(ctx context.Context, p *localAccess, open func(context.Context) (net.Conn, error), t domain.Tunnel) {
	target := &url.URL{Scheme: "http", Host: t.Target}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return open(ctx) }, DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second}
	proxy := &httputil.ReverseProxy{Rewrite: func(req *httputil.ProxyRequest) { req.SetURL(target) }, Transport: transport}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != p.address || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "该本机入口仅供当前登录使用", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	stop := context.AfterFunc(ctx, func() { srv.Close(); transport.CloseIdleConnections() })
	defer stop()
	defer srv.Close()
	srv.Serve(p.listener)
}
