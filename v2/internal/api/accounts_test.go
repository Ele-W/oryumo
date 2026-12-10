package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestAccountLifecycle 覆盖平台与个人权限、首次直接登录、停用恢复及旧登录失效。
func TestAccountLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.store.InitAdmin(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	f.login()
	admin := f.expect(f.a, "GET", "/session", nil, 200)["user"].(map[string]any)
	if admin["role"] != "admin" {
		t.Fatal("显式初始化管理员失败")
	}
	f.expect(f.b, "GET", "/admin/users", nil, 403)
	f.expect(f.a, "PUT", "/admin/users/"+admin["id"].(string)+"/status", map[string]bool{"active": false}, 404)
	// 七个中文字符虽超过八个字节，仍应拒绝；八个字符即可直接登录。
	f.expect(f.a, "POST", "/admin/users", map[string]string{"username": "short-user", "password": "一二三四五六七"}, 400)
	initial := map[string]string{"username": "charlie", "password": "一二三四五六七八"}
	if status, _ := f.call(f.a, "POST", "/admin/users", initial, false); status != 403 {
		t.Fatal("缺少写入授权仍可开户")
	}
	account := f.expect(f.a, "POST", "/admin/users", initial, 201)
	f.expect(f.a, "POST", "/admin/users", initial, 409)
	base := "/admin/users/" + account["id"].(string)
	signIn := func(name, password string, want int) {
		f.expect(f.b, "POST", "/auth/login", map[string]string{"username": name, "password": password}, want)
	}
	signIn("charlie", initial["password"], 200)
	f.expect(f.b, "GET", "/devices", nil, 200)
	f.expect(f.b, "PUT", "/account/password", map[string]string{"current_password": "incorrect", "new_password": f.password}, 400)
	f.expect(f.b, "PUT", "/account/password", map[string]string{"current_password": initial["password"], "new_password": f.password}, 204)
	f.expect(f.b, "GET", "/session", nil, http.StatusUnauthorized)
	signIn("charlie", initial["password"], 401)
	signIn("charlie", f.password, 200)
	f.expect(f.b, "GET", "/devices", nil, 200)
	f.expect(f.a, "PUT", base+"/status", map[string]bool{"active": false}, 204)
	signIn("charlie", f.password, 401)
	f.expect(f.a, "PUT", base+"/status", map[string]bool{"active": true}, 204)
	f.expect(f.b, "GET", "/session", nil, 401)
	signIn("charlie", f.password, 200)
	// 超过旧字节上限的密码也必须完整参与验证。
	longPrefix := strings.Repeat("长", 30)
	f.expect(f.a, "PUT", base+"/password", map[string]string{"password": longPrefix + "甲"}, 204)
	f.expect(f.b, "GET", "/session", nil, 401)
	signIn("charlie", f.password, 401)
	signIn("charlie", longPrefix+"乙", 401)
	signIn("charlie", longPrefix+"甲", 200)
	f.expect(f.b, "GET", "/devices", nil, 200)
}
