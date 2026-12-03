// oryumo-v2 启动独立管理面、设备反向通道与 TCP/HTTP 转发，不加载旧版身份文件。
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/api"
	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
	"github.com/Ele-W/oryumo/v2/internal/repository"
	"golang.org/x/term"
)

// main 将启动失败统一记录；密码不会通过命令行参数或日志输出。
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run 在 HTTP 退出后关闭存储，支持 Ctrl+C 的有限等待停机。
func run() error {
	listen := flag.String("listen", "127.0.0.1:8090", "管理面监听地址")
	origin := flag.String("origin", "http://127.0.0.1:8090", "浏览器使用的完整来源，不带路径")
	dbPath := flag.String("db", "data/oryumo-v2.db", "独立 SQLite 数据库路径")
	webDir := flag.String("web-dir", "../apps/web/dist", "编译后的 Web 目录")
	publicHost := flag.String("public-host", "127.0.0.1", "预留入口使用的服务器主机名")
	domainSuffix := flag.String("domain-suffix", "", "HTTP 平台域名后缀，留空则关闭 HTTP 配置")
	portMin := flag.Int("port-min", 20000, "TCP 可申请端口起点")
	portMax := flag.Int("port-max", 29999, "TCP 可申请端口终点")
	deviceLimit := flag.Int("device-limit", 10, "单账户有效设备配额")
	tunnelLimit := flag.Int("tunnel-limit", 50, "单账户隧道配额")
	createUser := flag.String("create-user", "", "创建本地账户后退出，不启动服务")
	agentListen := flag.String("agent-listen", "127.0.0.1:8025", "V2 Agent 反向通道监听")
	agentCert := flag.String("agent-cert", "", "Agent 通道 TLS 证书，非回环必填")
	agentKey := flag.String("agent-key", "", "Agent 通道 TLS 私钥")
	agentPublic := flag.String("agent-public-address", "", "导出配置中的 Agent 主机:端口，默认使用管理入口主机与通道监听端口")
	clientCA := flag.String("client-ca", "", "导出配置随附的公开 CA PEM 文件；自签名通道证书自动随附")
	webCert := flag.String("web-cert", "", "独立 HTTPS 管理证书，留空时可使用反向代理")
	webKey := flag.String("web-key", "", "独立 HTTPS 管理私钥")
	webHTTPListen := flag.String("web-http-listen", "", "可选 HTTP 管理入口监听")
	webHTTPOrigin := flag.String("web-http-origin", "", "可选 HTTP 管理入口公开来源")
	publicIP := flag.String("public-ip", "127.0.0.1", "TCP 转发绑定 IP，由管理员配置")
	httpListen := flag.String("http-listen", "127.0.0.1:8081", "HTTP Host 路由监听，配置域名后缀后开启")
	httpPort := flag.Int("http-public-port", 8081, "HTTP 外部访问端口")
	flag.Parse()
	store, err := repository.Open(*dbPath)
	if err != nil {
		return fmt.Errorf("打开 V2 数据库失败：%w", err)
	}
	defer store.Close()
	if *createUser != "" {
		password := os.Getenv("ORYUMO_INITIAL_PASSWORD")
		if password == "" {
			fmt.Print("请输入新账户密码（12–72 字节，输入不回显）：")
			b, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Println()
			if err != nil {
				return fmt.Errorf("读取密码失败：%w", err)
			}
			password = string(b)
		}
		if err = application.Credentials(*createUser, password); err != nil {
			return err
		}
		if _, err = store.CreateUser(context.Background(), *createUser, password); err != nil {
			return err
		}
		fmt.Printf("已创建账户：%s\n", *createUser)
		return nil
	}
	service, err := application.New(store, domain.Policy{PublicHost: *publicHost, DomainSuffix: *domainSuffix, PortMin: *portMin, PortMax: *portMax, DeviceLimit: *deviceLimit, TunnelLimit: *tunnelLimit, HTTPPort: *httpPort})
	if err != nil {
		return err
	}
	// 管理入口与 Agent 使用独立证书配置，HTTP/HTTPS 选择不改变反向通道的 TLS 要求。
	managementTLS, err := loadManagementTLS(*webCert, *webKey, *origin)
	if err != nil {
		return err
	}
	var transportTLS *tls.Config
	if *agentCert != "" || *agentKey != "" {
		certificate, loadErr := tls.LoadX509KeyPair(*agentCert, *agentKey)
		if loadErr != nil {
			return fmt.Errorf("读取 Agent TLS 证书失败：%w", loadErr)
		}
		transportTLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}}
	}
	publicHTTP := ""
	if *domainSuffix != "" {
		publicHTTP = *httpListen
	}
	backend, err := engine.Start(engine.Config{AgentListen: *agentListen, PublicIP: *publicIP, HTTPListen: publicHTTP, TLS: transportTLS, Authenticate: store.DeviceIdentity})
	if err != nil {
		return fmt.Errorf("启动穿透引擎失败：%w", err)
	}
	defer backend.Close()
	worker, err := reconcile.Start(context.Background(), store, backend)
	if err != nil {
		return err
	}
	defer worker.Close()
	service.Engine = backend
	service.Notify = worker.Wake
	if _, err = os.Stat(*webDir + "/index.html"); err != nil {
		log.Printf("尚未找到 Web 构建结果，请先在 apps/web 执行 npm ci 和 npm run build")
	}
	clientProfile, err := exportedClientProfile(*origin, *agentPublic, backend.AgentAddress(), *clientCA, transportTLS, managementTLS)
	if err != nil {
		return err
	}
	handler, err := api.New(service, api.Config{Origin: *origin, SecureCookie: strings.HasPrefix(*origin, "https://"), WebDir: *webDir, ClientProfile: &clientProfile})
	if err != nil {
		return err
	}
	managementListener, err := net.Listen("tcp", *listen)
	if err != nil {
		return fmt.Errorf("管理端口无法绑定：%w", err)
	}
	defer managementListener.Close()
	server := &http.Server{Addr: *listen, Handler: handler, TLSConfig: managementTLS, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10}
	defer server.Close()
	plainServer, plainListener, err := plainManagement(service, *webHTTPListen, *webHTTPOrigin, *webDir, clientProfile)
	if err != nil {
		return err
	}
	if plainServer != nil {
		defer plainServer.Close()
		defer plainListener.Close()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// 两个入口各自校验公开来源，共享设备、隧道和数据库；任意入口退出都能完成停机。
	done := make(chan error, 2)
	go func() {
		if managementTLS != nil {
			done <- server.ServeTLS(managementListener, "", "")
		} else {
			done <- server.Serve(managementListener)
		}
	}()
	if plainServer != nil {
		go func() { done <- plainServer.Serve(plainListener) }()
	}
	log.Printf("V2 管理面已启动：%s；Agent 通道：%s；HTTP 入口：%s", *origin, backend.AgentAddress(), backend.HTTPAddress())
	select {
	case err = <-done:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if plainServer != nil {
			if err := plainServer.Shutdown(shutdown); err != nil {
				return err
			}
		}
		if err = server.Shutdown(shutdown); err != nil {
			server.Close()
			return err
		}
		return nil
	}
}
