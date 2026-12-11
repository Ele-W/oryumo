package desktopnet

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"github.com/Ele-W/oryumo/v2/internal/wire"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// PrivateStream 为一条真实业务连接重新验证当前账号，不缓存访问凭证或复用其他隧道的流。
func (c *Client) PrivateStream(ctx context.Context, id string) (net.Conn, error) {
	proof := c.SessionProof()
	return accessStream(ctx, c.Profile, id, "/tunnels/", http.Header{"Cookie": []string{proof.Cookie}, "X-CSRF-Token": []string{proof.CSRF}, "X-ORYUMO-Account": []string{c.Account}})
}

// accessStream 共用经过证书校验的升级握手，所有身份材料只发送给固定服务器来源。
func accessStream(ctx context.Context, profile Profile, id, prefix string, headers http.Header) (net.Conn, error) {
	if !privateTunnelID.MatchString(id) {
		return nil, errors.New("隧道标识无效")
	}
	u, err := url.Parse(profile.Server)
	if err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	addr := net.JoinHostPort(u.Hostname(), port)
	dial := net.Dialer{Timeout: 8 * time.Second}
	var conn net.Conn
	handshake, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if u.Scheme == "https" {
		cfg, err := TLSConfig(profile)
		if err != nil {
			return nil, err
		}
		cfg.ServerName = u.Hostname()
		conn, err = (&tls.Dialer{NetDialer: &dial, Config: cfg}).DialContext(handshake, "tcp", addr)
		if err != nil {
			return nil, err
		}
	} else if wire.LoopbackAddress(addr) {
		conn, err = dial.DialContext(handshake, "tcp", addr)
	} else {
		return nil, errors.New("请使用 HTTPS 登录后访问私密隧道")
	}
	if err != nil {
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			conn.Close()
		}
	}()
	deadline, _ := handshake.Deadline()
	conn.SetDeadline(deadline)
	req, err := http.NewRequest("POST", profile.Server+"/api/v2"+prefix+id+"/access", nil)
	if err != nil {
		return nil, err
	}
	req.Header = headers.Clone()
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "oryumo-stream")
	if err = req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	res, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != 101 || !strings.EqualFold(res.Header.Get("Upgrade"), "oryumo-stream") {
		return nil, fmt.Errorf("服务器拒绝私密连接（HTTP %d），请检查登录和设备状态", res.StatusCode)
	}
	// 目标可能在确认之后主动发送欢迎信息，缓冲区内的首批数据必须保留。
	wire.ClearDeadline(conn)
	ready = true
	return &bufferedStream{Conn: conn, reader: reader}, nil
}

// bufferedStream 保留握手时预读的业务数据及底层半关闭语义。
type bufferedStream struct {
	net.Conn
	reader *bufio.Reader
}

func (s *bufferedStream) Read(data []byte) (int, error) { return s.reader.Read(data) }
func (s *bufferedStream) CloseWrite() error {
	if c, ok := s.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return s.Conn.Close()
}
