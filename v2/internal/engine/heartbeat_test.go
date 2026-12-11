package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// TestHeartbeatDuringSlowApplyKeepsExistingStream 模拟旧 Agent 同步探测离线目标加网络延迟，验证其他已建立连接不能被误断。
func TestHeartbeatDuringSlowApplyKeepsExistingStream(t *testing.T) {
	token := strings.Repeat("a", 64)
	backend, err := Start(Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1",
		AuthorizePublic: func(context.Context, domain.Tunnel, string) bool { return true },
		Authenticate: func(_ context.Context, value string) (string, error) {
			if value != token {
				return "", errors.New("测试身份不匹配")
			}
			return token, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	control, err := net.Dial("tcp", backend.AgentAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	wire.Deadline(control)
	if err = wire.Write(control, wire.Message{Kind: "control", Token: token}); err != nil {
		t.Fatal(err)
	}
	if reply, err := wire.Read(control); err != nil || !reply.OK {
		t.Fatal("测试控制通道未就绪", err)
	}
	wire.ClearDeadline(control)
	blocked := make(chan struct{})
	go func() {
		for {
			message, err := wire.Read(control)
			if err != nil {
				return
			}
			reply := wire.Message{ID: message.ID, Version: message.Version, OK: true}
			switch message.Kind {
			case "apply":
				if message.Target == "slow.example:3389" {
					close(blocked)
					// 线上目标探测上限三秒，增加半秒模拟公网往返与系统调度，不能据此认为整台设备离线。
					timer := time.NewTimer(3500 * time.Millisecond)
					select {
					case <-timer.C:
					case <-ctx.Done():
						timer.Stop()
						return
					}
					reply.OK, reply.Error = false, "target_unreachable"
				}
			case "open":
				// 使用真实票据、反向 TCP 数据连接和双向回显，确认健康业务流确实没有被心跳关闭。
				data, err := net.Dial("tcp", backend.AgentAddress())
				if err != nil {
					return
				}
				wire.Deadline(data)
				if wire.Write(data, wire.Message{Kind: "data", Token: token, Ticket: message.Ticket}) != nil {
					data.Close()
					return
				}
				ready, err := wire.Read(data)
				if err != nil || !ready.OK {
					data.Close()
					return
				}
				wire.ClearDeadline(data)
				go func() { defer data.Close(); io.Copy(data, data) }()
			}
			if wire.Write(control, reply) != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(time.Second)
	for !backend.Online(token) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := probe.Addr().String()
	probe.Close()
	tunnel := domain.Tunnel{ID: strings.Repeat("b", 64), DeviceID: token, Protocol: "tcp", Target: "healthy.example:3389", PublicEndpoint: address, Version: 1, Enabled: true}
	apply, stop := context.WithTimeout(ctx, 5*time.Second)
	if result := backend.Apply(apply, tunnel, true); result.State != "running" {
		stop()
		t.Fatal("健康路由未建立", result)
	}
	stop()
	connection, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	echo := func() {
		t.Helper()
		connection.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := connection.Write([]byte("rdp-live")); err != nil {
			t.Fatal("现有连接写入失败", err)
		}
		buffer := make([]byte, 8)
		if _, err := io.ReadFull(connection, buffer); err != nil || string(buffer) != "rdp-live" {
			t.Fatal("现有连接已被断开", err)
		}
	}
	echo()
	slow := tunnel
	slow.ID, slow.Target, slow.Private = strings.Repeat("c", 64), "slow.example:3389", true
	result := make(chan Result, 1)
	go func() {
		operation, done := context.WithTimeout(ctx, 5*time.Second)
		defer done()
		result <- backend.Apply(operation, slow, true)
	}()
	select {
	case <-blocked:
	case <-time.After(time.Second):
		t.Fatal("慢目标探测没有开始")
	}
	backend.Ping(ctx)
	if value := <-result; value.State != "apply_failed" {
		t.Fatal("慢目标应独立报告失败", value)
	}
	if !backend.Online(token) {
		t.Fatal("慢目标探测导致健康设备心跳被误判离线")
	}
	echo()
}

// TestHeartbeatRevocationDoesNotWaitForGrace 验证增加心跳容错不会延迟设备撤权，身份失效仍立即回收会话。
func TestHeartbeatRevocationDoesNotWaitForGrace(t *testing.T) {
	var revoked atomic.Bool
	device := strings.Repeat("d", 64)
	backend, err := Start(Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", Authenticate: func(context.Context, string) (string, error) {
		if revoked.Load() {
			return "", domain.ErrUnauthorized
		}
		return device, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	control, err := net.Dial("tcp", backend.AgentAddress())
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	wire.Deadline(control)
	if err = wire.Write(control, wire.Message{Kind: "control", Token: device}); err != nil {
		t.Fatal(err)
	}
	if reply, err := wire.Read(control); err != nil || !reply.OK {
		t.Fatal("测试控制通道未就绪", err)
	}
	deadline := time.Now().Add(time.Second)
	for !backend.Online(device) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	revoked.Store(true)
	start := time.Now()
	backend.Ping(context.Background())
	if backend.Online(device) || time.Since(start) > time.Second {
		t.Fatal("撤权被错误地延迟到心跳容错期结束")
	}
}
