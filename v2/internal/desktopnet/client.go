// Package desktopnet 为桌面和本机后台提供固定来源的 HTTP 客户端，凭据不进入前端脚本。
package desktopnet

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/wire"
)

// Profile 只允许明确的单个管理面与 Bridge；CA 为用户选择的公开证书内容。
type Profile struct {
	Server           string `json:"server"`
	Bridge           string `json:"bridge"`
	CA               string `json:"ca"`
	InsecureLoopback bool   `json:"insecure_loopback"`
}

// Proof 只在当前 UI 调用期间传递，绝不写入本机状态文件。
type Proof struct {
	Cookie string `json:"cookie"`
	CSRF   string `json:"csrf"`
}

// Response 用固定结构跨原生绑定返回结果，不包含 Cookie 和 HTTP 原始错误细节。
type Response struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// Normalize 同时接受 HTTP 与 HTTPS 管理入口，Agent 的明文例外仍只接受明确回环 IP。
func Normalize(p Profile) (Profile, error) {
	p.Server = strings.TrimSuffix(strings.TrimSpace(p.Server), "/")
	u, err := url.Parse(p.Server)
	if err != nil || u.Host == "" || u.Path != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return p, errors.New("服务器地址必须为不带路径的 HTTP/HTTPS 来源")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return p, errors.New("服务器地址必须使用 HTTP 或 HTTPS")
	}
	if p.InsecureLoopback && !wire.LoopbackAddress(p.Bridge) {
		return p, errors.New("开发明文 Bridge 必须为明确的回环 IP")
	}
	host, port, bridgeErr := net.SplitHostPort(p.Bridge)
	number, portErr := strconv.Atoi(port)
	if bridgeErr != nil || portErr != nil || number < 1 || number > 65535 || host == "" || strings.ContainsAny(host, "/@?#\\ \r\n") {
		return p, errors.New("Agent 通道必须使用主机:端口格式")
	}
	if len(p.CA) > 1<<20 {
		return p, errors.New("CA 证书过大")
	}
	return p, nil
}

// TLSConfig 不提供跳过证书校验的开关，Bridge 与管理面共用用户提供的根证书。
func TLSConfig(p Profile) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13}
	if p.CA != "" {
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(p.CA)) {
			return nil, errors.New("CA 证书无效")
		}
		cfg.RootCAs = pool
	}
	return cfg, nil
}

// HTTP 禁止重定向，防止服务器切换来源时携带登录或登记凭据。
func HTTP(p Profile) (*http.Client, error) {
	cfg, err := TLSConfig(p)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, MaxIdleConns: 4}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("不允许重定向管理请求") }}, nil
}

// Call 对响应大小设限；错误响应也只能是脱敏 API 结果，不暴露本机路径。
func Call(client *http.Client, p Profile, proof Proof, method, path, body, account string) (Response, error) {
	return CallContext(context.Background(), client, p, proof, method, path, body, account)
}

// CallContext 允许诊断与工作台使用总超时，沿用固定来源、凭据隔离和响应体大小限制。
func CallContext(ctx context.Context, client *http.Client, p Profile, proof Proof, method, path, body, account string) (Response, error) {
	r, err := http.NewRequestWithContext(ctx, method, p.Server+"/api/v2"+path, bytes.NewBufferString(body))
	if err != nil {
		return Response{}, errors.New("请求参数无效")
	}
	if path == "/auth/login" {
		// 使用兼容旧服务端的请求头标注登录电脑，仅作为会话标签。
		host, _ := os.Hostname()
		r.Header.Set("X-Oryumo-Desktop", url.QueryEscape(host))
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if proof.Cookie != "" {
		r.Header.Set("Cookie", proof.Cookie)
	}
	if proof.CSRF != "" {
		r.Header.Set("X-CSRF-Token", proof.CSRF)
	}
	if account != "" {
		r.Header.Set("X-ORYUMO-Account", account)
	}
	res, err := client.Do(r)
	if err != nil {
		return Response{}, errors.New("暂时无法连接服务器，请检查网络、地址和证书")
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, (2<<20)+1))
	if err != nil || len(b) > 2<<20 {
		return Response{}, errors.New("服务器响应读取失败或过大")
	}
	return Response{Status: res.StatusCode, Body: string(b)}, nil
}

// Verify 用服务器验证的会话推导账户，IPC 调用者不能直接指定可信所有者。
func Verify(p Profile, proof Proof) (domain.User, error) {
	client, err := HTTP(p)
	if err != nil {
		return domain.User{}, err
	}
	defer client.CloseIdleConnections()
	res, err := Call(client, p, proof, "GET", "/session", "", "")
	if err != nil {
		return domain.User{}, err
	}
	var session struct {
		User domain.User `json:"user"`
	}
	if res.Status != 200 || json.Unmarshal([]byte(res.Body), &session) != nil || session.User.ID == "" {
		return domain.User{}, errors.New("登录授权已失效，请重新登录")
	}
	return session.User, nil
}

// Client 的 CookieJar 仅存在 Go 内存，窗口退出后不残留网页登录令牌。
type Client struct {
	Profile Profile
	HTTP    *http.Client
	Account string
}

func New(p Profile) (*Client, error) {
	p, err := Normalize(p)
	if err != nil {
		return nil, err
	}
	httpClient, err := HTTP(p)
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	httpClient.Jar = jar
	return &Client{Profile: p, HTTP: httpClient}, nil
}

// SessionProof 只供本机受保护 IPC 使用，不通过任何原生绑定返回给 JavaScript。
func (c *Client) SessionProof() Proof {
	u, _ := url.Parse(c.Profile.Server)
	parts := []string{}
	proof := Proof{}
	for _, cookie := range c.HTTP.Jar.Cookies(u) {
		if cookie.Name == "oryumo_v2_session" || cookie.Name == "oryumo_v2_csrf" {
			parts = append(parts, cookie.Name+"="+cookie.Value)
		}
		if cookie.Name == "oryumo_v2_csrf" {
			proof.CSRF = cookie.Value
		}
	}
	proof.Cookie = strings.Join(parts, "; ")
	return proof
}

// Allowed 限制前端只能使用已经实现的资源路径，不能将 Go 绑定变成通用网络代理。
func Allowed(method, path string) bool {
	if strings.ContainsAny(path, "?#%\\") {
		return false
	}
	// 只开放个人收藏的读取及单条资源的修改，不扩大代理可访问的地址范围。
	if method == "GET" && (path == "/logins" || path == "/traffic") || method == "DELETE" && loginPath.MatchString(path) || method == "PUT" && privacyPath.MatchString(path) {
		return true
	}
	if method == "PATCH" && favoritePath.MatchString(path) {
		return true
	}
	if method == "GET" && (path == "/session" || path == "/devices" || path == "/tunnels" || path == "/activity" || path == "/favorites" || path == "/shared/catalog") {
		return true
	}
	if method == "POST" && (path == "/tunnels" || path == "/devices" || path == "/auth/logout") {
		return true
	}
	if method == "GET" && deviceWorkspacePath.MatchString(path) {
		return true
	}
	if tunnelPath.MatchString(path) {
		return method == "GET" || ((method == "PATCH" || method == "DELETE") && !strings.HasSuffix(path, "/revisions"))
	}
	if method == "PATCH" && deviceResourcePath.MatchString(path) {
		return true
	}
	return method == "POST" && devicePath.MatchString(path)
}

// 私密资源与登录会话使用独立的标识白名单。
var privateTunnelID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var loginPath = regexp.MustCompile(`^/logins/[a-f0-9]{32}$`)
var privacyPath = regexp.MustCompile(`^/(devices|tunnels)/[a-f0-9]{64}/privacy$`)
var favoritePath = regexp.MustCompile(`^/tunnels/[a-f0-9]{64}/favorite$`)
var tunnelPath = regexp.MustCompile(`^/tunnels/[a-f0-9]{64}(/revisions)?$`)
var devicePath = regexp.MustCompile(`^/devices/[a-f0-9]{64}/(revoke|enrollment)$`)
var deviceWorkspacePath = regexp.MustCompile(`^/devices/[a-f0-9]{64}/tunnels$`)
var deviceResourcePath = regexp.MustCompile(`^/devices/[a-f0-9]{64}$`)

// Request 始终使用登录后固定的账户范围，认证失败时丢弃该内存客户端。
func (c *Client) Request(method, path, body string) (Response, error) {
	if c.Account == "" || !Allowed(method, path) || len(body) > 32<<10 {
		return Response{}, errors.New("请求未获授权")
	}
	return Call(c.HTTP, c.Profile, c.SessionProof(), method, path, body, c.Account)
}
