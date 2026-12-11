package desktopnet

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
)

// DeviceRequest 仅允许固定的本设备管理接口和共享列表，不接受任意 URL，凭据始终留在后台 Agent。
func DeviceRequest(ctx context.Context, p Profile, token, method, path, body string) (Response, error) {
	allowed := method == "GET" && path == "/shared/catalog"
	allowed = allowed || (method == "POST" && path == "/agent/tunnels")
	if strings.HasPrefix(path, "/agent/tunnels/") && privateTunnelID.MatchString(strings.TrimPrefix(path, "/agent/tunnels/")) && (method == "PATCH" || method == "DELETE") {
		allowed = true
	}
	if !allowed {
		return Response{}, errors.New("设备请求范围无效")
	}
	client, err := HTTP(p)
	if err != nil {
		return Response{}, err
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, method, p.Server+"/api/v2"+path, strings.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
		return Response{}, errors.New("无法连接设备所属服务器")
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, (120<<10)+1))
	if err != nil || len(data) > 120<<10 {
		return Response{}, errors.New("设备请求回执读取失败或过大")
	}
	return Response{Status: res.StatusCode, Body: string(data)}, nil
}

// DeviceAccessStream 使用后台持有的设备凭据建立单条授权业务流，不暴露令牌给窗口。
func DeviceAccessStream(ctx context.Context, p Profile, token, id string) (net.Conn, error) {
	return accessStream(ctx, p, id, "/shared/tunnels/", http.Header{"Authorization": []string{"Bearer " + token}})
}

// AccessStream 使用当前账号会话访问白名单共享服务，每次连接重新进行服务端授权。
func (c *Client) AccessStream(ctx context.Context, id string) (net.Conn, error) {
	proof := c.SessionProof()
	return accessStream(ctx, c.Profile, id, "/shared/tunnels/", http.Header{"Cookie": []string{proof.Cookie}, "X-CSRF-Token": []string{proof.CSRF}, "X-ORYUMO-Account": []string{c.Account}})
}
