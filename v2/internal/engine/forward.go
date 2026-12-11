package engine

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// route 对应一个已经确认的配置版本；连接追踪使暂停能关闭已有流量而非只拒绝新连接。
type route struct {
	engine      *Reverse
	session     *session
	config      domain.Tunnel
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.Mutex
	connections map[net.Conn]struct{}
	closed      bool
	failed      atomic.Bool
	proxy       *httputil.ReverseProxy
}

// pendingStream 将一次性票据绑定到具体会话和隧道，不能跨设备兑换或重放。
type pendingStream struct {
	route      *route
	ctx        context.Context
	connection chan net.Conn
	consumed   bool
}

// newRoute 为 HTTP 请求创建独立受控拨号器，绝不使用公开代理传入的任意目标。
func newRoute(e *Reverse, s *session, t domain.Tunnel) *route {
	ctx, cancel := context.WithCancel(e.ctx)
	r := &route{engine: e, session: s, config: t, ctx: ctx, cancel: cancel, connections: map[net.Conn]struct{}{}}
	if t.Protocol == "http" {
		target := &url.URL{Scheme: "http", Host: t.Target}
		transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return r.open(ctx) }, DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 1 << 20}
		r.proxy = &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) { p.SetURL(target); p.SetXForwarded() }, Transport: transport, FlushInterval: -1, ErrorLog: log.New(io.Discard, "", 0), ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			r.failed.Store(true)
			http.Error(w, "本地服务暂时不可访问", http.StatusBadGateway)
		}}
	}
	return r
}

// track 与 close 共用一把锁，确保暂停同时到达的新连接也会被拒绝。
func (r *route) track(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || len(r.connections) >= 256 {
		c.Close()
		return false
	}
	r.connections[c] = struct{}{}
	return true
}
func (r *route) untrack(c net.Conn) { r.mu.Lock(); delete(r.connections, c); r.mu.Unlock() }
func (r *route) close() {
	r.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for c := range r.connections {
		c.Close()
	}
	clear(r.connections)
}

// trackedConn 在 HTTP 传输关闭时同步释放追踪槽位。
type trackedConn struct {
	net.Conn
	route *route
	once  sync.Once
}

// Read 统计设备返回给访问者的下载字节，包含同时返回 EOF 时已经读出的数据。
func (c *trackedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if record := c.route.engine.config.RecordTraffic; record != nil && n > 0 {
		record(c.route.config, 0, n)
	}
	return n, err
}

// Write 统计实际送往设备的上传字节。公开 TCP、HTTP 及私密连接共用此处。
func (c *trackedConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if record := c.route.engine.config.RecordTraffic; record != nil && n > 0 {
		record(c.route.config, n, 0)
	}
	return n, err
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.route.untrack(c.Conn) })
	return err
}

// CloseWrite 透传半关闭，不能因追踪包装丢失 TCP/TLS 的半关闭能力。
func (c *trackedConn) CloseWrite() error {
	if half, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return half.CloseWrite()
	}
	return c.Close()
}

// open 要求 Agent 在设备侧连接本地目标，再用一次性票据回连服务端传输字节。
func (r *route) open(parent context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(parent, 7*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	ticket, err := auth.Secret()
	if err != nil {
		return nil, err
	}
	p := &pendingStream{route: r, ctx: ctx, connection: make(chan net.Conn, 1)}
	r.engine.mu.Lock()
	r.engine.pending[ticket] = p
	r.engine.mu.Unlock()
	defer func() {
		r.engine.mu.Lock()
		delete(r.engine.pending, ticket)
		r.engine.mu.Unlock()
		// 回连刚好晚于取消时，关闭没有被业务层领取的连接。
		select {
		case c := <-p.connection:
			c.Close()
		default:
		}
	}()
	_, err = r.session.call(ctx, wire.Message{Kind: "open", TunnelID: r.config.ID, Version: r.config.Version, Ticket: ticket})
	if err != nil {
		if r.ctx.Err() == nil {
			r.failed.Store(true)
		}
		return nil, err
	}
	select {
	case c := <-p.connection:
		if !r.track(c) {
			return nil, errors.New("隧道已暂停或连接数已满")
		}
		return &trackedConn{Conn: c, route: r}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// acceptData 在票据消费后先发送控制确认，再交付原始连接，禁止重复票据接管数据。
func (e *Reverse) acceptData(c net.Conn, device, ticket string) {
	e.mu.Lock()
	p := e.pending[ticket]
	if p == nil || p.consumed || p.route.session.device != device || e.sessions[device] != p.route.session || p.ctx.Err() != nil {
		e.mu.Unlock()
		c.Close()
		return
	}
	p.consumed = true
	e.mu.Unlock()
	if err := wire.Write(c, wire.Message{OK: true}); err != nil {
		c.Close()
		return
	}
	wire.ClearDeadline(c)
	e.mu.Lock()
	active := e.pending[ticket] == p && p.ctx.Err() == nil
	if active {
		p.connection <- c
	}
	e.mu.Unlock()
	if !active {
		c.Close()
	}
}

// acceptPublic 监听对象跨成功配置更新复用；每次接入读取当前生效版本。
func (e *Reverse) acceptPublic(id string, l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		e.mu.Lock()
		r := e.routes[id]
		e.mu.Unlock()
		if r == nil || r.config.Private || !e.publicAllowed(r, c.RemoteAddr().String()) || !r.track(c) {
			c.Close()
			continue
		}
		e.wg.Go(func() {
			defer r.untrack(c)
			defer c.Close()
			target, err := r.open(r.ctx)
			if err != nil {
				return
			}
			defer target.Close()
			wire.Relay(r.ctx, c, target)
		})
	}
}

// serveHTTP 仅按数据库已经分配并应用的完整 Host 路由；未知 Host 不回落到任何账户。
func (e *Reverse) serveHTTP(w http.ResponseWriter, request *http.Request) {
	host := strings.ToLower(request.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")
	e.mu.Lock()
	var found *route
	for _, r := range e.routes {
		if !r.config.Private && r.config.Protocol == "http" && r.config.PublicEndpoint == host {
			found = r
			break
		}
	}
	e.mu.Unlock()
	if found == nil || !e.publicAllowed(found, request.RemoteAddr) {
		http.NotFound(w, request)
		return
	}
	found.proxy.ServeHTTP(w, request)
}

// publicAllowed 不读取任何代理身份头；数据库故障和缺少检查器均不会放行受控资源。
func (e *Reverse) publicAllowed(r *route, remote string) bool {
	if e.config.AuthorizePublic != nil {
		return e.config.AuthorizePublic(r.ctx, r.config, remote)
	}
	return false
}
