package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/url"
)

// loadManagementTLS 为独立 HTTPS 入口加载证书，不改变外部反向代理模式的现有行为。
func loadManagementTLS(certFile, keyFile, origin string) (*tls.Config, error) {
	if certFile == "" && keyFile == "" {
		return nil, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, errors.New("管理面 HTTPS 证书和私钥必须同时配置")
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("启用管理面独立 HTTPS 时，-origin 必须是完整的 HTTPS 来源")
	}
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("读取管理面 HTTPS 证书失败：%w", err)
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}, nil
}
