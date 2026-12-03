// oryumo-agent 通过一次性登记获得设备身份，在设备侧连接目标并建立真实反向数据通道。
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/agent"
	"github.com/Ele-W/oryumo/v2/internal/desktop"
	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
	"github.com/Ele-W/oryumo/v2/internal/wire"
	"golang.org/x/term"
)

// credentials 明确绑定服务端与 Bridge，禁止不知情地把已有凭据发送给另一台服务器。
type credentials struct {
	DeviceID string `json:"device_id"`
	Token    string `json:"device_token"`
	Server   string `json:"server"`
	Bridge   string `json:"bridge"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// run 支持重新启动复用凭据；初次登记码从环境或不回显终端输入，不进入命令行。
func run() error {
	server := flag.String("server", "http://127.0.0.1:8090", "V2 管理面地址")
	bridge := flag.String("bridge", "127.0.0.1:8025", "V2 Agent 反向通道地址")
	file := flag.String("credentials", "data/agent-credentials.json", "当前 OS 用户的设备凭据文件")
	ca := flag.String("ca", "", "可选私有 CA 证书")
	serverName := flag.String("tls-server-name", "", "可选 Bridge 证书主机名")
	loopback := flag.Bool("insecure-loopback", false, "仅在显式回环 IP 使用开发明文通道")
	desktopService := flag.Bool("desktop-service", false, "运行当前 OS 用户的桌面后台服务")
	desktopBridge := flag.Bool("desktop-bridge", false, "在桌面窗口的继承管道上提供本机接口")
	applyUpdate := flag.String("desktop-apply-update", "", "应用已经校验并准备好的桌面更新")
	bindingHandoff := flag.String("desktop-binding-handoff", "", "通过继承管道交接 macOS 设备绑定")
	paused := flag.Bool("desktop-paused", false, "打开后台服务并保持设备暂停")
	stateDir := flag.String("state-dir", "", "桌面后台独立数据目录")
	flag.Parse()
	switch {
	case *applyUpdate != "":
		return desktopupdate.Run(*applyUpdate)
	case *bindingHandoff != "":
		return localagent.ApplyUpdateBinding(*stateDir, *bindingHandoff, os.Stdin)
	case *desktopBridge:
		return desktop.RunBridge(os.Stdin, os.Stdout, *stateDir)
	case *desktopService:
		if *stateDir == "" {
			return errors.New("桌面后台必须指定独立数据目录")
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return localagent.RunWithStartMode(ctx, *stateDir, !*paused)
	}
	u, err := url.Parse(*server)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return errors.New("管理面地址必须为不带路径的 HTTP/HTTPS 来源")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && *loopback && wire.LoopbackAddress(u.Host)) {
		return errors.New("远程登记必须使用 HTTPS；开发模式需显式回环地址和 -insecure-loopback")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13}
	if *ca != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		pem, err := os.ReadFile(*ca)
		if err != nil {
			return err
		}
		if !roots.AppendCertsFromPEM(pem) {
			return errors.New("CA 证书内容无效")
		}
		tlsConfig.RootCAs = roots
	}
	transportTLS := tlsConfig.Clone()
	transportTLS.ServerName = *serverName
	if *loopback {
		if !wire.LoopbackAddress(*bridge) {
			return errors.New("明文 Bridge 必须使用显式回环 IP")
		}
		transportTLS = nil
	}
	var saved credentials
	b, err := os.ReadFile(*file)
	if err == nil {
		if err = json.Unmarshal(b, &saved); err != nil {
			return errors.New("设备凭据文件损坏，请恢复备份或撤销后重新登记")
		}
		if saved.Server != *server || saved.Bridge != *bridge {
			return errors.New("已有设备绑定不同服务器，请明确解除或更换独立凭据文件")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		code := os.Getenv("ORYUMO_ENROLLMENT_CODE")
		if code == "" {
			fmt.Print("请输入一次性设备登记码（输入不回显）：")
			secret, readErr := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Println()
			if readErr != nil {
				return readErr
			}
			code = string(secret)
		}
		payload, _ := json.Marshal(map[string]string{"code": code})
		client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsConfig}, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return errors.New("登记不允许重定向") }}
		response, requestErr := client.Post(*server+"/api/v2/devices/enroll", "application/json", bytes.NewReader(payload))
		if requestErr != nil {
			return fmt.Errorf("登记请求失败：%w", requestErr)
		}
		if response.StatusCode != 200 {
			response.Body.Close()
			return fmt.Errorf("登记失败（HTTP %d），请检查登记码是否过期或已使用", response.StatusCode)
		}
		err = json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&saved)
		response.Body.Close()
		if err != nil {
			return err
		}
		saved.Server = *server
		saved.Bridge = *bridge
		if len(saved.Token) != 64 || len(saved.DeviceID) != 64 {
			return errors.New("服务端返回了无效设备身份")
		}
		if err = os.MkdirAll(filepath.Dir(*file), 0700); err != nil {
			return err
		}
		encoded, _ := json.MarshalIndent(saved, "", "  ")
		f, err := os.OpenFile(*file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if _, err = f.Write(encoded); err != nil {
			f.Close()
			return err
		}
		if err = f.Sync(); err != nil {
			f.Close()
			return err
		}
		if err = f.Close(); err != nil {
			return err
		}
	} else {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("V2 Agent 已启动，连接 %s；关闭前台控制台不影响本进程", *bridge)
	return agent.Run(ctx, agent.Config{Bridge: *bridge, Token: saved.Token, TLS: transportTLS})
}
