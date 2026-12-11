package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// TestDataTicketIsolation 用真实网络伪装错误设备，验证控制身份和一次性数据票据不能相互替代。
func TestDataTicketIsolation(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	e, err := Start(Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", AuthorizePublic: func(context.Context, domain.Tunnel, string) bool { return true }, Authenticate: func(_ context.Context, token string) (string, error) {
		if token == a || token == b {
			return token, nil
		}
		return "", errors.New("拒绝")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	control, err := net.Dial("tcp", e.AgentAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	wire.Deadline(control)
	if err = wire.Write(control, wire.Message{Kind: "control", Token: a}); err != nil {
		t.Fatal(err)
	}
	hello, err := wire.Read(control)
	if err != nil || !hello.OK {
		t.Fatal("控制认证失败", err)
	}
	wire.ClearDeadline(control)
	checks := make(chan error, 1)
	go func() {
		for {
			m, err := wire.Read(control)
			if err != nil {
				return
			}
			if m.Kind == "open" {
				// 其他合法设备持有相同票据，仍然不能接管 A 的数据连接。
				wrong, err := net.Dial("tcp", e.AgentAddress())
				if err != nil {
					checks <- err
					return
				}
				wire.Deadline(wrong)
				wire.Write(wrong, wire.Message{Kind: "data", Token: b, Ticket: m.Ticket})
				reply, readErr := wire.Read(wrong)
				wrong.Close()
				if readErr == nil && reply.OK {
					checks <- errors.New("其他设备成功兑换了 A 的票据")
					return
				}
				data, err := net.Dial("tcp", e.AgentAddress())
				if err != nil {
					checks <- err
					return
				}
				defer data.Close()
				wire.Deadline(data)
				wire.Write(data, wire.Message{Kind: "data", Token: a, Ticket: m.Ticket})
				ready, err := wire.Read(data)
				if err != nil || !ready.OK {
					checks <- errors.New("合法数据通道被拒绝")
					return
				}
				wire.ClearDeadline(data)
				wire.Write(control, wire.Message{ID: m.ID, OK: true})
				// 同一设备再次提交已经消费的票据也必须被拒绝。
				replay, err := net.Dial("tcp", e.AgentAddress())
				if err != nil {
					checks <- err
					return
				}
				wire.Deadline(replay)
				wire.Write(replay, wire.Message{Kind: "data", Token: a, Ticket: m.Ticket})
				reply, readErr = wire.Read(replay)
				replay.Close()
				if readErr == nil && reply.OK {
					checks <- errors.New("票据可被重复兑换")
					return
				}
				_, err = data.Write([]byte("账户 A 的数据"))
				checks <- err
				return
			}
			if err = wire.Write(control, wire.Message{ID: m.ID, Version: m.Version, OK: true}); err != nil {
				return
			}
		}
	}()
	until := time.Now().Add(time.Second)
	for !e.Online(a) && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result := e.Apply(ctx, domain.Tunnel{ID: strings.Repeat("c", 64), DeviceID: a, Protocol: "tcp", Target: "127.0.0.1:12345", PublicEndpoint: endpoint, Enabled: true, Version: 1}, true)
	if result.State != "running" {
		t.Fatal(result)
	}
	public, err := net.Dial("tcp", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer public.Close()
	public.SetReadDeadline(time.Now().Add(5 * time.Second))
	payload := make([]byte, len("账户 A 的数据"))
	if _, err = io.ReadFull(public, payload); err != nil {
		t.Fatal(err)
	}
	if string(payload) != "账户 A 的数据" {
		t.Fatal("数据通道串台")
	}
	if err = <-checks; err != nil {
		t.Fatal(err)
	}
}

// TestRemotePlaintextRejected 保证调试明文例外不能通过通配监听地址开放到远程。
func TestRemotePlaintextRejected(t *testing.T) {
	_, err := Start(Config{AgentListen: "0.0.0.0:0", PublicIP: "127.0.0.1", Authenticate: func(context.Context, string) (string, error) { return "", nil }})
	if err == nil {
		t.Fatal("非回环入口没有强制 TLS")
	}
}
