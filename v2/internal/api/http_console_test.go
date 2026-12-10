package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHTTPConsoleAccounts 从非回环来源验证首登改密和管理权限，不借用开发环境的回环例外。
func TestHTTPConsoleAccounts(t *testing.T) {
	f := newFixture(t)
	if err := f.store.InitAdmin(context.Background(), "alice"); err != nil {
		t.Fatal(err)
	}
	const origin = "http://console.example:28000"
	web, err := New(f.service, Config{Origin: origin, HTTPConsole: true})
	if err != nil {
		t.Fatal(err)
	}
	type browser map[string]*http.Cookie
	admin, user := browser{}, browser{}
	// 模拟新网页的同源请求；只保存浏览器能实际接收的非 Secure Cookie。
	call := func(jar browser, method, path string, body any, want int) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, origin+"/api/v2"+path, strings.NewReader(string(data)))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Oryumo-Web", "1")
		r.Header.Set("Content-Type", "application/json")
		for _, c := range jar {
			r.AddCookie(c)
		}
		if csrf := jar["oryumo_v2_csrf_http"]; csrf != nil {
			r.Header.Set("X-CSRF-Token", csrf.Value)
		}
		response := httptest.NewRecorder()
		web.ServeHTTP(response, r)
		if response.Code != want {
			t.Fatalf("%s %s 期望 %d，实际 %d", method, path, want, response.Code)
		}
		for _, c := range response.Result().Cookies() {
			if c.Secure || !strings.HasSuffix(c.Name, "_http") {
				t.Fatal("HTTP 网页 Cookie 与 TLS 入口冲突")
			}
			if c.MaxAge < 0 {
				delete(jar, c.Name)
			} else {
				jar[c.Name] = c
			}
		}
	}
	account := map[string]string{"username": "webclient", "password": "Temporary-console-password"}
	call(admin, "POST", "/auth/login", map[string]string{"username": "alice", "password": f.password}, 200)
	call(admin, "GET", "/admin/users", nil, 200)
	call(admin, "POST", "/admin/users", account, 201)
	call(user, "POST", "/auth/login", account, 200)
	call(user, "GET", "/devices", nil, 200)
	call(user, "PUT", "/account/password", map[string]string{"current_password": account["password"], "new_password": f.password}, 204)
	account["password"] = f.password
	call(user, "POST", "/auth/login", account, 200)
	call(user, "GET", "/devices", nil, 200)
	call(user, "GET", "/admin/users", nil, 403)
	call(user, "POST", "/tunnels/unused/access", nil, 403)
	call(user, "POST", "/auth/logout", nil, 204)
	call(user, "GET", "/session", nil, 401)
}

// TestBrowserRememberDuration 对照 Cookie 与实际会话的期限，并覆盖首登、旧客户端和退出。
func TestBrowserRememberDuration(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	admin, _, err := f.store.PasswordRecord(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.CreateClient(ctx, admin.ID, "initial", f.password, false); err != nil {
		t.Fatal(err)
	}
	web, err := New(f.service, Config{Origin: "http://ui.example", HTTPConsole: true})
	if err != nil {
		t.Fatal(err)
	}
	const day = 24 * 60 * 60
	// 两种入口使用同一期限。明文桌面可展示名称，但不能通过名称取得私密访问资格。
	for _, desktop := range []bool{false, true} {
		for _, tc := range []struct {
			name          string
			preference    any
			age, lifetime int
		}{
			{"alice", true, 30 * day, 30 * day}, {"alice", false, 0, day / 2}, {"initial", true, 30 * day, 30 * day}, {"alice", nil, day / 2, day / 2},
		} {
			body := map[string]any{"username": tc.name, "password": f.password}
			if tc.preference != nil {
				body["remember"] = tc.preference
			}
			data, _ := json.Marshal(body)
			r := httptest.NewRequest("POST", "http://ui.example/api/v2/auth/login", strings.NewReader(string(data)))
			if desktop {
				r.Header.Set("X-Oryumo-Desktop", "desk-a")
			} else {
				r.Header.Set("X-Oryumo-Web", "1")
			}
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			start := time.Now().Unix()
			web.ServeHTTP(w, r)
			cookies := w.Result().Cookies()
			if w.Code != 200 || len(cookies) != 2 {
				t.Fatal("登录未签发会话", w.Code)
			}
			for _, cookie := range cookies {
				if cookie.MaxAge != tc.age {
					t.Fatalf("Cookie 期限为 %d，期望 %d", cookie.MaxAge, tc.age)
				}
			}
			current, _, err := f.store.Session(ctx, cookies[0].Value)
			if err != nil {
				t.Fatal(err)
			}
			login, err := f.store.CurrentLogin(ctx, current.ID, cookies[0].Value)
			if err != nil || login.Expires < start+int64(tc.lifetime) || login.Expires > time.Now().Unix()+int64(tc.lifetime) {
				t.Fatal("服务端会话期限不匹配", err)
			}
			if desktop {
				items, err := f.store.Logins(ctx, current.ID, cookies[0].Value)
				if err != nil || len(items) != 1 || items[0].Name != "desk-a" || login.Name != "" {
					t.Fatal("展示名称或访问权限不正确", err)
				}
			}
			if err = f.service.EndLogin(ctx, current.ID, cookies[0].Value); err != nil {
				t.Fatal(err)
			}
			if _, _, err = f.store.Session(ctx, cookies[0].Value); err == nil {
				t.Fatal("已退出会话仍然有效")
			}
		}
	}
}

// TestHTTPConsoleBookmark 旧书签只跳转到配置的 HTTP 首页，桌面 API 继续返回自己的响应。
func TestHTTPConsoleBookmark(t *testing.T) {
	f := newFixture(t)
	const desk = "https://desktop.example:28003"
	const web = "http://console.example:28000"
	s, err := New(f.service, Config{Origin: desk, SecureCookie: true, WebRedirect: web})
	if err != nil {
		t.Fatal(err)
	}
	for path, status := range map[string]int{"/?discard=1": 302, "/index.html": 302, "/assets/missing.js": 404, "/api/v2/session": 401} {
		response := httptest.NewRecorder()
		s.ServeHTTP(response, httptest.NewRequest("GET", desk+path, nil))
		if response.Code != status || (status == 302 && response.Header().Get("Location") != web+"/") {
			t.Fatalf("入口路由错误 %s，状态 %d", path, response.Code)
		}
	}
}
