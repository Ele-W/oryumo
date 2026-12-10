package api

import (
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
)

// TestPersonalSync 验证同一账户的两个独立会话、不同账户的隔离和旧版收藏迁移重试。
func TestPersonalSync(t *testing.T) {
	f := newFixture(t)
	f.login()
	jar, _ := cookiejar.New(nil)
	second := &http.Client{Jar: jar}
	f.expect(second, "POST", "/auth/login", map[string]string{"username": "alice", "password": f.password}, 200)
	d, _ := f.device(f.a, "办公室")
	id := f.expect(f.a, "POST", "/tunnels", input(d, 0), 201)["id"].(string)
	path := "/tunnels/" + id + "/favorite"
	f.expect(f.b, "PATCH", path, map[string]bool{"enabled": true}, 404)
	if code, _ := f.call(f.a, "PATCH", path, map[string]bool{"enabled": true}, false); code != 403 {
		t.Fatal("未验证防伪凭证", code)
	}
	f.expect(f.a, "PATCH", path, map[string]bool{"enabled": true, "if_unset": true}, 204)
	items := f.expect(second, "GET", "/favorites", nil, 200)["items"].([]any)
	if len(items) != 1 || items[0] != id {
		t.Fatal("第二台设备未获得收藏", items)
	}
	f.expect(second, "PATCH", path, map[string]bool{"enabled": false}, 204)
	f.expect(f.a, "PATCH", path, map[string]bool{"enabled": true, "if_unset": true}, 204)
	if len(f.expect(f.a, "GET", "/favorites", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("重试迁移恢复了已经取消的收藏")
	}
	f.expect(f.a, "PATCH", path, map[string]bool{"enabled": true}, 204)
	if len(f.expect(f.b, "GET", "/favorites", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("收藏串入另一个账户")
	}
	f.expect(second, "DELETE", "/tunnels/"+id, map[string]int{"version": 1}, 204)
	if len(f.expect(f.a, "GET", "/favorites", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("删除隧道后残留收藏")
	}
}

// TestAutoPorts 验证并发创建避开固定预留，池满有可识别错误，删除后释放入口。
func TestAutoPorts(t *testing.T) {
	f := newFixture(t)
	f.login()
	f.service.Policy.PortMax = 20002
	a, _ := f.device(f.a, "第一台")
	b, _ := f.device(f.b, "第二台")
	held := input(a, 20001)
	held["enabled"] = false
	fixed := f.expect(f.a, "POST", "/tunnels", held, 201)
	type result struct {
		status int
		body   map[string]any
	}
	created := make(chan result, 2)
	for _, user := range []struct {
		client *http.Client
		id     string
	}{{f.a, a}, {f.b, b}} {
		go func() {
			code, body := f.call(user.client, "POST", "/tunnels", input(user.id, 0), true)
			created <- result{code, body}
		}()
	}
	used := map[any]bool{fixed["public_endpoint"]: true}
	for range 2 {
		r := <-created
		if r.status != 201 || used[r.body["public_endpoint"]] {
			t.Fatal("并发分配冲突", r)
		}
		used[r.body["public_endpoint"]] = true
	}
	full := f.expect(f.a, "POST", "/tunnels", input(a, 0), 409)
	if full["error"].(map[string]any)["code"] != "port_pool_full" {
		t.Fatal("端口耗尽时错误不明确")
	}
	f.expect(f.a, "DELETE", "/tunnels/"+fixed["id"].(string), map[string]int{"version": 1}, 204)
	if f.expect(f.b, "POST", "/tunnels", input(b, 0), 201)["public_endpoint"] != fixed["public_endpoint"] {
		t.Fatal("已释放的入口未被重新分配")
	}
}

// TestDraftReplay 验证应答丢失后的重传、参数冲突和已删除隧道的重放。
func TestDraftReplay(t *testing.T) {
	f := newFixture(t)
	f.login()
	device, _ := f.device(f.a, "草稿设备")
	data := input(device, 0)
	data["request_id"] = strings.Repeat("a", 64)
	saved := f.expect(f.a, "POST", "/tunnels", data, 201)
	replay := f.expect(f.a, "POST", "/tunnels", data, 201)
	if replay["id"] != saved["id"] || replay["public_endpoint"] != saved["public_endpoint"] {
		t.Fatal("重试产生了新隧道")
	}
	data["name"] = "另一条"
	f.expect(f.a, "POST", "/tunnels", data, 409)
	data["name"] = saved["name"]
	f.expect(f.a, "DELETE", "/tunnels/"+saved["id"].(string), map[string]int{"version": 1}, 204)
	f.expect(f.a, "POST", "/tunnels", data, 410)
}
