package pmux

import (
	"testing"
	"time"
)

// TestPortMux_Close 使用动态端口，验证关闭主监听器能解除等待中的连接接收。
func TestPortMux_Close(t *testing.T) {
	// 构造函数已经启动监听，不能再次调用 Start 重复占用同一端口。
	portMux := NewPortMux(0, "console.example.com")
	listener := portMux.GetHttpListener()
	accepted := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if connection != nil {
			connection.Close()
		}
		accepted <- err
	}()
	if err := portMux.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-accepted:
		if err == nil {
			t.Fatal("监听器关闭后 Accept 应返回错误")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("监听器关闭后 Accept 仍未退出")
	}
}
