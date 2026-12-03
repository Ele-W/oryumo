package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/clientconfig"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// exportedClientProfile 将实际监听端口与公开管理主机组合，NAT 或独立通道域名可显式覆盖。
// 仅导出公开证书，绝不读取私钥；明文例外必须同时满足本机管理入口和回环 Agent。
func exportedClientProfile(origin, advertised, listening, caFile string, agentTLS, webTLS *tls.Config) (desktopnet.Profile, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" {
		return desktopnet.Profile{}, errors.New("无法生成接入配置：管理入口来源无效")
	}
	if advertised == "" {
		_, port, err := net.SplitHostPort(listening)
		if err != nil {
			return desktopnet.Profile{}, errors.New("无法生成接入配置：Agent 监听地址无效")
		}
		advertised = net.JoinHostPort(u.Hostname(), port)
	}
	profile := desktopnet.Profile{Server: origin, Bridge: advertised, InsecureLoopback: agentTLS == nil && wire.LoopbackAddress(advertised)}
	managementIP := net.ParseIP(u.Hostname())
	if agentTLS == nil && (!profile.InsecureLoopback || managementIP == nil || !managementIP.IsLoopback()) {
		return profile, errors.New("远程接入配置需要 Agent TLS，请配置通道证书与公开地址")
	}
	if caFile != "" {
		file, err := os.Open(caFile)
		if err != nil {
			return profile, errors.New("无法读取客户端公开 CA 证书")
		}
		defer file.Close()
		// 对证书读取设上限，避免启动时无界分配内存。
		data, err := io.ReadAll(io.LimitReader(file, clientconfig.MaxSize+1))
		if err != nil || len(data) > clientconfig.MaxSize {
			return profile, errors.New("客户端公开 CA 证书无效或过大")
		}
		profile.CA, err = publicCertificates(data)
		if err != nil {
			return profile, err
		}
	}
	// 自签名部署自动随附可信证书；私有 CA 签发的证书链通过 -client-ca 提供根证书。
	for _, config := range []*tls.Config{agentTLS, webTLS} {
		if config == nil {
			continue
		}
		for _, chain := range config.Certificates {
			for _, der := range chain.Certificate {
				certificate, err := x509.ParseCertificate(der)
				if err == nil && certificate.CheckSignature(certificate.SignatureAlgorithm, certificate.RawTBSCertificate, certificate.Signature) == nil {
					block := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
					if !strings.Contains(profile.CA, block) {
						profile.CA += "\n" + block
					}
				}
			}
		}
	}
	profile, err = desktopnet.Normalize(profile)
	if err != nil {
		return profile, err
	}
	if _, err = desktopnet.TLSConfig(profile); err != nil {
		return profile, err
	}
	// PEM 编码主要包含可打印字符，此上限为 JSON 转义和登记信息保留足够空间。
	if len(profile.CA) > clientconfig.MaxSize/2 {
		return profile, errors.New("客户端公开 CA 证书过大，请仅提供必要证书")
	}
	return profile, nil
}

// publicCertificates 只接受有效公开证书，防止误选包含私钥的 PEM 文件后把私钥打进配置。
func publicCertificates(data []byte) (string, error) {
	var bundle strings.Builder
	for len(strings.TrimSpace(string(data))) > 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) > 0 {
			return "", errors.New("客户端 CA 文件只能包含公开 PEM 证书，不能包含私钥或其他内容")
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return "", errors.New("客户端 CA 文件中的公开证书无效")
		}
		bundle.Write(pem.EncodeToMemory(block))
		data = rest
	}
	if bundle.Len() == 0 {
		return "", errors.New("客户端 CA 文件未包含公开证书")
	}
	return bundle.String(), nil
}
