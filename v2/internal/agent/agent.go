// Package agent 运行不依赖窗口的 V2 反向通道，所有目标拨号都发生在设备侧。
package agent

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// Config 的凭据来自登记兑换；开发明文连接只允许显式回环 IP。
type Config struct {
	Bridge        string
	Token         string
	TLS           *tls.Config
	RetryInterval time.Duration
	OnConnection  func(bool)
	// 每次连接失败通知后台保存脱敏原因，自动重连期间也能向用户解释离线状态。
	OnError func(error)
}

// applied 保存已验证的目标和活动数据连接；新版本生效时旧连接会被关闭。
type applied struct {
	version     int64
	target      string
	connections map[net.Conn]struct{}
}

// Run 自动重连，退出上下文后关闭控制连接、目标和数据连接。
func Run(ctx context.Context, cfg Config) error {
	if len(cfg.Token) != 64 || (cfg.TLS == nil && !wire.LoopbackAddress(cfg.Bridge)) {
		return errors.New("设备凭据无效，或非回环连接没有启用 TLS")
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = time.Second
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		err := connect(ctx, cfg)
		if err != nil && ctx.Err() == nil && cfg.OnError != nil {
			cfg.OnError(err)
		}
		if errors.Is(err, ErrUnauthorized) {
			return err
		}
		timer := time.NewTimer(cfg.RetryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

// ErrUnauthorized 阻止已撤销设备无限重试认证，并供后台提供明确的重新接入提示。
var ErrUnauthorized = errors.New("设备凭据已撤销或无效，请重新登记")

// dial 每条反向数据连接均使用与控制通道相同的证书校验策略。
func dial(ctx context.Context, cfg Config) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 10 * time.Second}
	if cfg.TLS != nil {
		return (&tls.Dialer{NetDialer: dialer, Config: cfg.TLS}).DialContext(ctx, "tcp", cfg.Bridge)
	}
	return dialer.DialContext(ctx, "tcp", cfg.Bridge)
}

// connect 单个控制会话的配置与连接均不跨会话复用，防止晚到命令恢复旧隧道。
func connect(parent context.Context, cfg Config) error {
	c, err := dial(parent, cfg)
	if err != nil {
		return err
	}
	defer c.Close()
	wire.Deadline(c)
	if err = wire.Write(c, wire.Message{Kind: "control", Token: cfg.Token}); err != nil {
		return err
	}
	hello, err := wire.Read(c)
	if err != nil {
		return err
	}
	if !hello.OK {
		return ErrUnauthorized
	}
	if cfg.OnConnection != nil {
		cfg.OnConnection(true)
		defer cfg.OnConnection(false)
	}
	wire.ClearDeadline(c)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	var mu, writeMu sync.Mutex
	var wg sync.WaitGroup
	configs := map[string]*applied{}
	streamGate := make(chan struct{}, 256)
	defer func() {
		cancel()
		mu.Lock()
		for _, a := range configs {
			for c := range a.connections {
				c.Close()
			}
		}
		mu.Unlock()
		wg.Wait()
	}()
	respond := func(m wire.Message) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return wire.Write(c, m)
	}
	for {
		c.SetReadDeadline(time.Now().Add(30 * time.Second))
		m, err := wire.Read(c)
		if err != nil {
			return err
		}
		switch m.Kind {
		case "ping":
			if err = respond(wire.Message{ID: m.ID, OK: true}); err != nil {
				return err
			}
		case "stop":
			mu.Lock()
			a := configs[m.TunnelID]
			if a != nil && a.version <= m.Version {
				for c := range a.connections {
					c.Close()
				}
				delete(configs, m.TunnelID)
			}
			mu.Unlock()
			if err = respond(wire.Message{ID: m.ID, Version: m.Version, OK: true}); err != nil {
				return err
			}
		case "apply":
			if len(m.TunnelID) != 64 || m.Version < 1 {
				return errors.New("服务端配置标识无效")
			}
			probeCtx, probeCancel := context.WithTimeout(ctx, 3*time.Second)
			probe, probeErr := (&net.Dialer{}).DialContext(probeCtx, "tcp", m.Target)
			probeCancel()
			if probeErr != nil {
				if err = respond(wire.Message{ID: m.ID, Version: m.Version, Error: "target_unreachable"}); err != nil {
					return err
				}
				continue
			}
			probe.Close()
			mu.Lock()
			old := configs[m.TunnelID]
			if old != nil && old.version > m.Version {
				mu.Unlock()
				respond(wire.Message{ID: m.ID, Version: m.Version, Error: "stale_version"})
				continue
			}
			if old == nil || old.version != m.Version {
				if old != nil {
					for c := range old.connections {
						c.Close()
					}
				}
				configs[m.TunnelID] = &applied{version: m.Version, target: m.Target, connections: map[net.Conn]struct{}{}}
			}
			mu.Unlock()
			if err = respond(wire.Message{ID: m.ID, Version: m.Version, OK: true}); err != nil {
				return err
			}
		case "open":
			select {
			case streamGate <- struct{}{}:
			default:
				respond(wire.Message{ID: m.ID, Error: "capacity_exceeded"})
				continue
			}
			mu.Lock()
			a := configs[m.TunnelID]
			valid := a != nil && a.version == m.Version && len(a.connections) < 128
			mu.Unlock()
			if !valid {
				<-streamGate
				respond(wire.Message{ID: m.ID, Error: "config_unavailable"})
				continue
			}
			wg.Go(func() {
				defer func() { <-streamGate }()
				openCtx, openCancel := context.WithTimeout(ctx, 5*time.Second)
				defer openCancel()
				target, err := (&net.Dialer{}).DialContext(openCtx, "tcp", a.target)
				if err != nil {
					respond(wire.Message{ID: m.ID, Error: "target_unreachable"})
					return
				}
				defer target.Close()
				mu.Lock()
				if configs[m.TunnelID] != a || len(a.connections) >= 128 {
					mu.Unlock()
					respond(wire.Message{ID: m.ID, Error: "config_unavailable"})
					return
				}
				a.connections[target] = struct{}{}
				mu.Unlock()
				defer func() { mu.Lock(); delete(a.connections, target); mu.Unlock() }()
				data, err := dial(openCtx, cfg)
				if err != nil {
					respond(wire.Message{ID: m.ID, Error: "data_unavailable"})
					return
				}
				defer data.Close()
				wire.Deadline(data)
				if err = wire.Write(data, wire.Message{Kind: "data", Token: cfg.Token, Ticket: m.Ticket}); err != nil {
					respond(wire.Message{ID: m.ID, Error: "data_unavailable"})
					return
				}
				ready, err := wire.Read(data)
				if err != nil || !ready.OK {
					respond(wire.Message{ID: m.ID, Error: "data_unavailable"})
					return
				}
				wire.ClearDeadline(data)
				if err = respond(wire.Message{ID: m.ID, OK: true}); err != nil {
					return
				}
				wire.Relay(ctx, data, target)
			})
		default:
			return errors.New("不支持的服务端命令")
		}
	}
}
