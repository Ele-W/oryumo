package mux

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"
)

// TestMultiplexedRoundTrip 验证迁入内部包后，两端仍能建立多条独立连接并双向传输。
func TestMultiplexedRoundTrip(t *testing.T) {
	left, right := net.Pipe()
	server := NewMux(left, "tcp", 60)
	client := NewMux(right, "tcp", 60)
	t.Cleanup(func() { server.Close(); client.Close() })

	// 接收端逐条回显不同长度的数据，覆盖分帧和连接关闭后的再次建连。
	serverErrors := make(chan error, 1)
	go func() {
		for range []int{0, 1, 2} {
			connection, err := server.Accept()
			if err != nil {
				serverErrors <- err
				return
			}
			_, err = io.Copy(connection, connection)
			connection.Close()
			if err != nil && err != io.EOF {
				serverErrors <- err
				return
			}
		}
		serverErrors <- nil
	}()
	for _, size := range []int{32, 4096, 65536} {
		connection, err := client.NewConn()
		if err != nil {
			t.Fatal(err)
		}
		connection.SetDeadline(time.Now().Add(10 * time.Second))
		payload := bytes.Repeat([]byte{'x'}, size)
		if _, err := connection.Write(payload); err != nil {
			t.Fatal(err)
		}
		actual := make([]byte, len(payload))
		if _, err := io.ReadFull(connection, actual); err != nil {
			t.Fatal(err)
		}
		connection.Close()
		if !bytes.Equal(payload, actual) {
			t.Fatal("复用连接返回的数据与发送内容不一致")
		}
	}
	select {
	case err := <-serverErrors:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("复用连接关闭后服务端没有及时退出")
	}
}
