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
	runSlowApplyKeepsExistingStream(t, 3500*time.Millisecond, 5*time.Second, false)
}

// TestApplyTimeoutKeepsOtherTunnelAndQuarantinesChangedRoute 模拟修改一条隧道时回执超时，健康连接保留而不确定入口必须关闭。
func TestApplyTimeoutKeepsOtherTunnelAndQuarantinesChangedRoute(t *testing.T) {
	runSlowApplyKeepsExistingStream(t, 350*time.Millisecond, 100*time.Millisecond, true)
}

// runSlowApplyKeepsExistingStream 共用真实控制通道与反向回显，分别验证慢探测和回执丢失的隔离行为。
func runSlowApplyKeepsExistingStream(t *testing.T, probeDelay, applyBudget time.Duration, changedRoute bool) {
	t.Helper()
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
					// 根据场景模拟较慢探测或超过本次操作预算的迟到回执，不能据此关闭其他隧道。
					timer := time.NewTimer(probeDelay)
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
	var uncertain net.Conn
	if changedRoute {
		// 先建立第二条公开入口，再修改它；超时后不能继续暴露版本尚未确认的旧连接。
		probe, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		slow.PublicEndpoint = probe.Addr().String()
		probe.Close()
		initial := slow
		initial.Private, initial.Target = false, "healthy.example:3389"
		operation, done := context.WithTimeout(ctx, 2*time.Second)
		value := backend.Apply(operation, initial, true)
		done()
		if value.State != "running" {
			t.Fatal("待修改入口未建立", value)
		}
		uncertain, err = net.Dial("tcp", initial.PublicEndpoint)
		if err != nil {
			t.Fatal(err)
		}
		defer uncertain.Close()
		uncertain.SetDeadline(time.Now().Add(time.Second))
		if _, err = uncertain.Write([]byte("old")); err != nil {
			t.Fatal(err)
		}
		if _, err = io.ReadFull(uncertain, make([]byte, 3)); err != nil {
			t.Fatal(err)
		}
		slow.Private = false
		slow.Version++
	}
	result := make(chan Result, 1)
	go func() {
		operation, done := context.WithTimeout(ctx, applyBudget)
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
	if uncertain != nil {
		uncertain.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := uncertain.Read(make([]byte, 1)); err == nil {
			t.Fatal("回执超时后不确定的旧业务连接仍然开放")
		}
		if open, err := net.DialTimeout("tcp", slow.PublicEndpoint, 300*time.Millisecond); err == nil {
			open.Close()
			t.Fatal("回执超时后仍能连接不确定入口")
		}
		// 迟到的失败回执不会恢复入口；明确的新一次成功应用才允许重新开放。
		slow.Target = "healthy.example:3389"
		operation, done := context.WithTimeout(ctx, time.Second)
		value := backend.Apply(operation, slow, true)
		done()
		if value.State != "running" || value.AppliedVersion != slow.Version {
			t.Fatal("隔离后无法按当前配置安全恢复", value)
		}
		echo()
	}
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
