// Package engine 将 V2 配置映射到真实 Go 反向通道；数据转发不读取旧版全局文件模型。
package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// Result 记录真实生效版本；变更失败时可以保留上一工作版本。
type Result struct {
	State          string
	AppliedVersion int64
	Error          string
}

// Engine 是用例和调和器依赖的窄接口，未来旧协议适配不能绕过此边界。
type Engine interface {
	Apply(context.Context, domain.Tunnel, bool) Result
	Online(string) bool
	StopTunnel(string)
	DisconnectUnauthorizedDevice(string)
}

// Config 的监听地址只能由管理员配置，用户目标仅由 Agent 在设备侧访问。
type Config struct {
	// AuthorizePublic 按真实连接地址检查公开入口；受控资源缺少检查器时拒绝访问。
	AuthorizePublic func(context.Context, domain.Tunnel, string) bool
	AgentListen     string
	PublicIP        string
	HTTPListen      string
	TLS             *tls.Config
	Authenticate    func(context.Context, string) (string, error)
	// 仅记录业务数据连接已成功读写的字节，不包含控制通道和 TLS 握手。
	RecordTraffic func(domain.Tunnel, int, int)
}

// Reverse 使用独立控制连接和一次性数据票据；没有对服务器本地目标的直接拨号回退。
type Reverse struct {
	config       Config
	listener     net.Listener
	httpListener net.Listener
	httpServer   *http.Server
	opMu         sync.Mutex
	mu           sync.Mutex
	sessions     map[string]*session
	routes       map[string]*route
	bindings     map[string]net.Listener
	pending      map[string]*pendingStream
	ctx          context.Context
	cancel       context.CancelFunc
	closed       bool
	gate         chan struct{}
	wg           sync.WaitGroup
}

// Start 先完成监听绑定再返回；非回环 Agent 入口必须使用 TLS。
func Start(config Config) (*Reverse, error) {
	if config.Authenticate == nil || net.ParseIP(config.PublicIP) == nil {
		return nil, errors.New("引擎认证器或公开监听 IP 无效")
	}
	if config.TLS == nil && !wire.LoopbackAddress(config.AgentListen) {
		return nil, errors.New("非回环 Agent 通道必须配置 TLS 证书")
	}
	l, err := net.Listen("tcp", config.AgentListen)
	if err != nil {
		return nil, err
	}
	if config.TLS != nil {
		l = tls.NewListener(l, config.TLS)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &Reverse{config: config, listener: l, sessions: map[string]*session{}, routes: map[string]*route{}, bindings: map[string]net.Listener{}, pending: map[string]*pendingStream{}, ctx: ctx, cancel: cancel, gate: make(chan struct{}, 128)}
	if config.HTTPListen != "" {
		e.httpListener, err = net.Listen("tcp", config.HTTPListen)
		if err != nil {
			l.Close()
			cancel()
			return nil, err
		}
		e.httpServer = &http.Server{Handler: http.HandlerFunc(e.serveHTTP), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
		e.wg.Go(func() { e.httpServer.Serve(e.httpListener) })
	}
	e.wg.Go(e.acceptLoop)
	return e, nil
}

// AgentAddress 和 HTTPAddress 用于本地验证及运行信息，不暴露凭据。
func (e *Reverse) AgentAddress() string { return e.listener.Addr().String() }
func (e *Reverse) HTTPAddress() string {
	if e.httpListener == nil {
		return ""
	}
	return e.httpListener.Addr().String()
}

// Online 只表示当前存在控制连接，不把数据库中的 registered 当作在线。
func (e *Reverse) Online(device string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.sessions[device]
	if s == nil {
		return false
	}
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// acceptLoop 对尚未认证的连接设上限，防止无限占用握手协程。
func (e *Reverse) acceptLoop() {
	for {
		c, err := e.listener.Accept()
		if err != nil {
			return
		}
		select {
		case e.gate <- struct{}{}:
			e.wg.Go(func() { defer func() { <-e.gate }(); e.handshake(c) })
		default:
			c.Close()
		}
	}
}

// handshake 先认证设备，再消费一次性数据票据；客户端无法指定目标地址或账户。
func (e *Reverse) handshake(c net.Conn) {
	wire.Deadline(c)
	m, err := wire.Read(c)
	if err != nil || len(m.Token) != 64 {
		c.Close()
		return
	}
	ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
	id, err := e.config.Authenticate(ctx, m.Token)
	cancel()
	if err != nil {
		// 已发布的 Agent 遇到明确的认证失败会永久退出。暂停时关闭握手，
		// 让它沿用现有断线重试逻辑，恢复许可后可凭原身份重新连接。
		if !errors.Is(err, domain.ErrDevicePaused) {
			wire.Write(c, wire.Message{Error: "设备凭据无效或已撤销"})
		}
		c.Close()
		return
	}
	if m.Kind == "data" {
		e.acceptData(c, id, m.Ticket)
		return
	}
	if m.Kind != "control" {
		c.Close()
		return
	}
	e.opMu.Lock()
	// 在发布控制会话前重新验证，封闭“认证通过后设备恰好被撤销”的竞争窗口。
	verify, cancelVerify := context.WithTimeout(e.ctx, 3*time.Second)
	_, err = e.config.Authenticate(verify, m.Token)
	cancelVerify()
	if err != nil {
		e.opMu.Unlock()
		c.Close()
		return
	}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		e.opMu.Unlock()
		c.Close()
		return
	}
	old := e.sessions[id]
	e.mu.Unlock()
	if old != nil {
		e.disconnectLocked(id, old, "相同设备的新连接接管")
	}
	s := &session{conn: c, device: id, token: m.Token, waiters: map[string]chan wire.Message{}, done: make(chan struct{}), started: time.Now()}
	if err = wire.Write(c, wire.Message{OK: true}); err != nil {
		e.opMu.Unlock()
		c.Close()
		return
	}
	wire.ClearDeadline(c)
	e.mu.Lock()
	e.sessions[id] = s
	e.mu.Unlock()
	e.opMu.Unlock()
	// 设备标识与连接来源足够关联抓包元数据，不记录任何设备凭据。
	log.Printf("设备控制连接建立：device=%s，peer=%s", id, c.RemoteAddr())
	s.readLoop()
	e.opMu.Lock()
	e.disconnectLocked(id, s, "控制通道读取已结束")
	e.opMu.Unlock()
}

// StopTunnel 同步关闭公开监听和已建立的数据连接，保持数据库中的入口预留。
func (e *Reverse) StopTunnel(id string) { e.opMu.Lock(); defer e.opMu.Unlock(); e.stopLocked(id) }

// removeRouteLocked 只隔离指定隧道的服务端入口和既有连接，不把单条配置异常扩大为整台设备断线。
// 调用方必须持有生命周期锁；没有路由时 Agent 即便收到迟到配置，也无法对外提供未确认入口。
func (e *Reverse) removeRouteLocked(id string) *route {
	e.mu.Lock()
	r := e.routes[id]
	l := e.bindings[id]
	delete(e.routes, id)
	delete(e.bindings, id)
	e.mu.Unlock()
	if l != nil {
		l.Close()
	}
	if r != nil {
		r.close()
	}
	return r
}

// stopLocked 用于明确的暂停、撤权与删除，保留同步关闭设备侧连接及失败时回收的严格语义。
func (e *Reverse) stopLocked(id string) {
	r := e.removeRouteLocked(id)
	if r != nil {
		// 同步通知设备侧关闭本地目标，不能只关闭服务端半边连接。
		ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
		_, err := r.session.call(ctx, wire.Message{Kind: "stop", TunnelID: id, Version: r.config.Version})
		cancel()
		if err != nil {
			r.session.closeWithReason("隧道停止回执失败", err)
		}
	}
}

// DisconnectUnauthorizedDevice 在会话切换锁内核对当前凭据，延迟到达的暂停或换钥操作
// 只能断开仍然无权连接的会话，不能误断已经恢复或用新密钥接入的设备。
func (e *Reverse) DisconnectUnauthorizedDevice(id string) {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	e.mu.Lock()
	s := e.sessions[id]
	e.mu.Unlock()
	if s != nil {
		ctx, cancel := context.WithTimeout(e.ctx, 3*time.Second)
		defer cancel()
		if _, err := e.config.Authenticate(ctx, s.token); err != nil {
			e.disconnectLocked(id, s, "设备身份不再允许连接")
		}
	}
}
func (e *Reverse) disconnectLocked(id string, expected *session, reason string) {
	if expected == nil {
		return
	}
	e.mu.Lock()
	if e.sessions[id] != expected {
		e.mu.Unlock()
		return
	}
	delete(e.sessions, id)
	ids := []string{}
	for id, r := range e.routes {
		if r.session == expected {
			ids = append(ids, id)
		}
	}
	e.mu.Unlock()
	expected.closeWithReason(reason, nil)
	for _, id := range ids {
		e.stopLocked(id)
	}
}

// Apply 先检查目标可达，再发布监听；同版本重复应用不重启正常连接。
func (e *Reverse) Apply(ctx context.Context, t domain.Tunnel, allowed bool) Result {
	e.opMu.Lock()
	defer e.opMu.Unlock()
	if !allowed {
		e.stopLocked(t.ID)
		return Result{State: "device_revoked", AppliedVersion: t.Version}
	}
	if !t.Enabled {
		e.stopLocked(t.ID)
		return Result{State: "paused", AppliedVersion: t.Version}
	}
	e.mu.Lock()
	s := e.sessions[t.DeviceID]
	old := e.routes[t.ID]
	e.mu.Unlock()
	previous := int64(0)
	// 权限切换先关闭旧入口，目标失联也不得恢复公开连接。
	if old != nil && old.config.Private != t.Private {
		e.stopLocked(t.ID)
		old = nil
	}
	if old != nil {
		previous = old.config.Version
	}
	if s == nil {
		e.stopLocked(t.ID)
		return Result{State: "waiting_device"}
	}
	if old != nil && old.session == s && old.config.Version == t.Version && !old.failed.Load() {
		return Result{State: "running", AppliedVersion: t.Version}
	}
	var listener net.Listener
	if !t.Private && t.Protocol == "tcp" {
		e.mu.Lock()
		listener = e.bindings[t.ID]
		e.mu.Unlock()
		if listener == nil {
			_, port, err := net.SplitHostPort(t.PublicEndpoint)
			if err != nil {
				return Result{State: "apply_failed", AppliedVersion: previous, Error: "公开端口格式无效"}
			}
			n, err := strconv.Atoi(port)
			if err != nil || n < 1 {
				return Result{State: "apply_failed", Error: "公开端口格式无效"}
			}
			listener, err = net.Listen("tcp", net.JoinHostPort(e.config.PublicIP, port))
			if err != nil {
				return Result{State: "apply_failed", AppliedVersion: previous, Error: "公开端口监听失败，可能已被其他程序占用"}
			}
		}
	} else if !t.Private && (t.Protocol != "http" || e.httpListener == nil) {
		return Result{State: "apply_failed", AppliedVersion: previous, Error: "HTTP 入口未启动"}
	}
	result, err := s.call(ctx, wire.Message{Kind: "apply", TunnelID: t.ID, Version: t.Version, Target: t.Target, Enabled: true})
	if err != nil || result.Version != t.Version {
		e.mu.Lock()
		existing := e.bindings[t.ID]
		e.mu.Unlock()
		if listener != nil && listener != existing {
			listener.Close()
		}
		message := "设备未确认配置，请检查连接"
		if result.Error == "target_unreachable" {
			message = "本地目标无法连接，请检查服务和端口"
		} else {
			// 未知回执只能关闭本条不确定入口，不能误断同设备上的其他健康远程桌面。
			// 不继续沿用旧路由，也不发布未确认的新路由；后续调和必须取得明确回执才能恢复。
			e.removeRouteLocked(t.ID)
			message = "本条隧道配置尚未确认，入口已隔离，正在重试"
			if errors.Is(err, context.DeadlineExceeded) {
				message = "本条隧道配置回执超时，入口已隔离，其他隧道继续运行"
			}
			log.Printf("隧道配置应用回执失败：device=%s，tunnel=%s，期望版本=%d，回执版本=%d，原因=%s", t.DeviceID, t.ID, t.Version, result.Version, connectionFailureClass(err))
			previous = 0
		}
		return Result{State: "apply_failed", AppliedVersion: previous, Error: message}
	}
	r := newRoute(e, s, t)
	e.mu.Lock()
	e.routes[t.ID] = r
	start := listener != nil && e.bindings[t.ID] == nil
	if listener != nil {
		e.bindings[t.ID] = listener
	}
	e.mu.Unlock()
	if old != nil {
		old.close()
	}
	if start {
		e.wg.Go(func() { e.acceptPublic(t.ID, listener) })
	}
	return Result{State: "running", AppliedVersion: t.Version}
}

// Ping 验证控制连接存活，认证撤销由调和器从数据库快照推导。
func (e *Reverse) Ping(ctx context.Context) {
	e.mu.Lock()
	list := []*session{}
	for _, s := range e.sessions {
		list = append(list, s)
	}
	e.mu.Unlock()
	var checks sync.WaitGroup
	for _, s := range list {
		checks.Go(func() {
			// 身份校验独立设置上限；数据库等待不能消耗后面的设备心跳回执预算。
			check, cancel := context.WithTimeout(ctx, 3*time.Second)
			_, err := e.config.Authenticate(check, s.token)
			cancel()
			phase := "设备身份校验"
			if err == nil {
				// 已发行 Agent 同步探测目标最多需要三秒，心跳必须额外容纳公网往返及调度延迟。
				// 八秒仍小于控制通道三十秒的读取上限，失联设备会继续按有限时间回收。
				phase = "设备心跳回执"
				check, cancel = context.WithTimeout(ctx, 8*time.Second)
				_, err = s.call(check, wire.Message{Kind: "ping"})
				cancel()
			}
			if err != nil {
				// 只记录阶段和公开设备标识，禁止把设备令牌或来自设备的原始错误内容写入日志。
				if ctx.Err() == nil {
					log.Printf("设备连接检查失败：device=%s，阶段=%s，超时=%t", s.device, phase, errors.Is(err, context.DeadlineExceeded))
				}
				// 心跳针对采样时的会话；旧心跳失败不能断开刚接管的新连接。
				e.opMu.Lock()
				e.disconnectLocked(s.device, s, phase+"失败")
				e.opMu.Unlock()
			}
		})
	}
	checks.Wait()
}

// Close 在等待握手协程前先关闭会话，避免停机残留监听或业务连接。
func (e *Reverse) Close() error {
	e.cancel()
	e.listener.Close()
	if e.httpServer != nil {
		e.httpServer.Close()
	}
	e.opMu.Lock()
	e.mu.Lock()
	e.closed = true
	sessions := []*session{}
	for _, s := range e.sessions {
		sessions = append(sessions, s)
	}
	e.mu.Unlock()
	for _, s := range sessions {
		e.disconnectLocked(s.device, s, "服务端停止")
	}
	e.opMu.Unlock()
	e.wg.Wait()
	return nil
}
