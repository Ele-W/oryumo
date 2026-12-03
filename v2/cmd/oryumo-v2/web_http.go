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
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

// plainManagement 为显式启用的 HTTP 页面建立独立来源边界，不改变主入口或 Agent 的 TLS 校验。
// 默认两个参数都为空；只填写一项或填写 HTTPS 来源时拒绝启动，避免配置与实际协议不符。
func plainManagement(service *application.Service, listen, origin, webDir string, profiles ...desktopnet.Profile) (*http.Server, net.Listener, error) {
	if listen == "" && origin == "" {
		return nil, nil, nil
	}
	if listen == "" || !strings.HasPrefix(origin, "http://") {
		return nil, nil, errors.New("HTTP 管理入口必须同时填写监听地址和完整 HTTP 来源")
	}
	config := api.Config{Origin: origin, SecureCookie: false, WebDir: webDir}
	if len(profiles) > 0 {
		// 复用 Agent 公开地址和 CA，API 初始化时独立绑定此 HTTP 入口的来源。
		config.ClientProfile = &profiles[0]
	}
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
