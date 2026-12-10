package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
)

// plainManagement 为显式启用的 HTTP 页面建立独立来源边界，不改变主入口或 Agent 的 TLS 校验。
// 默认两个参数都为空；只填写一项或填写 HTTPS 来源时拒绝启动，避免配置与实际协议不符。
func plainManagement(service *application.Service, listen, origin string, config api.Config) (*http.Server, net.Listener, error) {
	if listen == "" && origin == "" {
		return nil, nil, nil
	}
	if listen == "" || !strings.HasPrefix(origin, "http://") {
		return nil, nil, errors.New("HTTP 管理入口必须同时填写监听地址和完整 HTTP 来源")
	}
	// 网页请求按本入口的公开来源校验，独立 HTTP 模式保留导出配置中的桌面 TLS 地址。
	config.Origin = origin
	handler, err := api.New(service, config)
	if err != nil {
		return nil, nil, err
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return nil, nil, fmt.Errorf("HTTP 管理端口无法绑定，未操作其他服务：%w", err)
	}
	server := &http.Server{Addr: listen, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	return server, listener, nil
}
