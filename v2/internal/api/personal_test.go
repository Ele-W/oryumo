package api

import "testing"

// TestPersonalWorkspaceChanges 确认改名、删除都按账户授权，旧版本不会释放入口。
func TestPersonalWorkspaceChanges(t *testing.T) {
	f := newFixture(t)
	f.login()
	device, _ := f.device(f.a, "办公室")
	var path = "/devices/" + device
	name := map[string]string{"name": "办公室主机"}
	f.expect(f.b, "PATCH", path, name, 404)
	f.expect(f.a, "PATCH", path, map[string]string{"name": ""}, 400)
	f.expect(f.a, "PATCH", path, name, 204)
	items := f.expect(f.a, "GET", "/devices", nil, 200)["items"].([]any)
	if items[0].(map[string]any)["name"] != "办公室主机" {
		t.Fatal("设备改名未保存")
	}
	id := f.expect(f.a, "POST", "/tunnels", input(device, 20000), 201)["id"].(string)
	path = "/tunnels/" + id
	gen := f.store.RuntimeGeneration()
	version := map[string]int{"version": 1}
	f.expect(f.b, "DELETE", path, version, 404)
	f.expect(f.a, "DELETE", path, map[string]int{"version": 2}, 409)
	f.expect(f.a, "DELETE", path, version, 204)
	f.expect(f.a, "GET", path, nil, 404)
	if f.store.ApplySnapshot(gen, func() { t.Fatal("过期快照仍可更新引擎") }) {
		t.Fatal("未使先前快照失效")
	}
	f.expect(f.a, "POST", "/tunnels", input(device, 20000), 201)
}
