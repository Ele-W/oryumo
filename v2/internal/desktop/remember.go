package desktop

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

// rememberedLogin 仅写入操作系统保护的凭据存储；公开配置和界面桥接均不接触票据。
type rememberedLogin struct {
	Profile desktopnet.Profile
	Account string
	Proof   desktopnet.Proof
	Expires int64
}

// restoredLogin 只向界面返回公开地址和服务器重新验证后的会话信息。
type restoredLogin struct {
	Profile  desktopnet.Profile  `json:"profile"`
	Response desktopnet.Response `json:"response"`
}

// saveRemembered 在本机仅存会话凭据，不存密码；服务端仍是有效期和撤销状态的最终依据。
func (a *App) saveRemembered(c *desktopnet.Client) error {
	record := rememberedLogin{Profile: c.Profile, Account: c.Account, Proof: c.SessionProof(), Expires: time.Now().Add(30 * 24 * time.Hour).Unix()}
	if record.Proof.Cookie == "" || record.Proof.CSRF == "" {
		return errors.New("未取得可记住的登录凭据")
	}
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if err = localagent.WriteLogin(a.dir, data); err != nil {
		return err
	}
	a.remembered = data
	return nil
}

// restorePersonal 重新打开工作台时在线验证原会话。网络故障保留票据，过期或踢出才删除。
func (a *App) restorePersonal() (*restoredLogin, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data, err := localagent.ReadLogin(a.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var saved rememberedLogin
	expired := func() (*restoredLogin, error) {
		if err := localagent.ForgetLogin(a.dir, data); err != nil {
			return nil, err
		}
		return &restoredLogin{Profile: saved.Profile, Response: desktopnet.Response{Status: 401, Body: `{"error":{"message":"此设备的登录已结束，请重新登录"}}`}}, nil
	}
	if json.Unmarshal(data, &saved) != nil || saved.Expires <= time.Now().Unix() {
		return expired()
	}
	c, err := desktopnet.New(saved.Profile)
	if err != nil {
		return nil, err
	}
	origin, _ := url.Parse(c.Profile.Server)
	// 只还原这两个精确命名的 Cookie，且始终绑定到保存时的来源。
	header := http.Request{Header: make(http.Header)}
	header.Header.Set("Cookie", saved.Proof.Cookie)
	cookies := []*http.Cookie{}
	for _, cookie := range header.Cookies() {
		if cookie.Name == "oryumo_v2_session" || cookie.Name == "oryumo_v2_csrf" {
			cookies = append(cookies, cookie)
		}
	}
	c.HTTP.Jar.SetCookies(origin, cookies)
	c.Account = saved.Account
	res, err := c.Request("GET", "/session", "")
	if err != nil || res.Status != 200 {
		c.HTTP.CloseIdleConnections()
		if res.Status == 401 {
			return expired()
		}
		if err != nil {
			return nil, err
		}
		return &restoredLogin{Profile: saved.Profile, Response: res}, nil
	}
	var s struct {
		User domain.User `json:"user"`
	}
	if json.Unmarshal([]byte(res.Body), &s) != nil || s.User.ID == "" || s.User.ID != saved.Account || s.User.MustChange {
		c.HTTP.CloseIdleConnections()
		return expired()
	}
	a.clearClient()
	a.client = c
	a.remembered = data
	return &restoredLogin{Profile: saved.Profile, Response: res}, nil
}
