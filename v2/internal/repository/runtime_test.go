package repository

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestVersionOneMigration 使用真实首阶段表结构，证明升级不会丢失归属、入口与待处理事件。
func TestVersionOneMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-v1.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA foreign_keys=ON;` + schema); err != nil {
		t.Fatal(err)
	}
	legacy := &Store{db: db}
	ctx := context.Background()
	u, err := legacy.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := legacy.CreateDevice(ctx, u.ID, "旧设备", "windows", 10)
	if err != nil {
		t.Fatal(err)
	}
	// 固定写入第一版表结构，避免迁移样本随当前创建接口的新增列而变化。
	tunnel := domain.Tunnel{ID: "legacy-tunnel", DeviceID: d.ID, Name: "已有配置", Protocol: "tcp", Target: "127.0.0.1:3000", PublicEndpoint: "edge:20000", Enabled: true, Version: 1, State: "pending_engine"}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO tunnels VALUES(?,?,?,?,?,?,?,?,?,?,?)", tunnel.ID, u.ID, d.ID, tunnel.Name, tunnel.Protocol, tunnel.Target, tunnel.PublicEndpoint, true, 1, tunnel.State, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO public_bindings VALUES('tcp','20000',?)", tunnel.ID); err != nil {
		t.Fatal(err)
	}
	if err = revision(ctx, tx, u.ID, "tunnel.create", tunnel); err != nil {
		t.Fatal(err)
	}
	err = tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	legacy.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	current, err := s.Tunnel(ctx, u.ID, tunnel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Name != "已有配置" || current.AppliedVersion != 0 || current.State != "pending_engine" {
		t.Fatal("升级改坏了期望配置或伪造了生效状态")
	}
	for _, table := range []string{"public_bindings", "config_revisions", "outbox_events"} {
		var count int
		if err = s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil || count != 1 {
			t.Fatal("升级丢失关联记录：", table, err)
		}
	}
	var violations, version int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil || violations != 0 {
		t.Fatal("升级后外键不一致", err)
	}
	if err = s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 8 {
		t.Fatal("升级版本错误", err)
	}
	// 历史设备迁移后默认可连接，随后设置的暂停必须在重新打开数据库后继续生效。
	devices, err := s.Devices(ctx, u.ID)
	if err != nil || len(devices) != 1 || devices[0].ID != d.ID || devices[0].ConnectionPaused {
		t.Fatal("迁移更改了历史设备的连接许可", err)
	}
	if err = s.SetDevicePaused(ctx, u.ID, d.ID, true); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	devices, err = reopened.Devices(ctx, u.ID)
	if err != nil || len(devices) != 1 || !devices[0].ConnectionPaused {
		t.Fatal("重启后设备暂停状态丢失", err)
	}
}

// TestStaleReceiptIgnored 证明旧的成功回执不会把新暂停版本重新标成运行中。
func TestStaleReceiptIgnored(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "receipt.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := s.CreateDevice(ctx, u.ID, "设备", "linux", 10)
	if err != nil {
		t.Fatal(err)
	}
	tunnel, err := s.CreateTunnel(ctx, u.ID, domain.TunnelInput{DeviceID: d.ID, Name: "隧道", Protocol: "tcp", Target: "127.0.0.1:3000", PublicPort: 20000, Enabled: true}, "edge:20000", domain.Policy{TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	old := RuntimeItem{Owner: u.ID, Tunnel: tunnel, Allowed: true}
	if _, err = s.UpdateTunnel(ctx, u.ID, tunnel.ID, domain.TunnelUpdate{Name: tunnel.Name, Target: tunnel.Target, Enabled: false, Version: 1}); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordRuntime(ctx, old, "running", 1, ""); err != nil {
		t.Fatal(err)
	}
	current, err := s.Tunnel(ctx, u.ID, tunnel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != 2 || current.AppliedVersion != 0 || current.State == "running" || current.Enabled {
		t.Fatal("旧回执覆盖了新暂停版本")
	}
}
