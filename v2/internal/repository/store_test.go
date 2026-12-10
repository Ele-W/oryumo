package repository

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestPersistenceSecretsAndConstraints 使用文件数据库重开，检查真实持久化和数据层复合约束。
func TestPersistenceSecretsAndConstraints(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "store.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	u, err := s.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateUser(ctx, "bravo", "Another-password-456")
	if err != nil {
		t.Fatal(err)
	}
	d, code, err := s.CreateDevice(ctx, u.ID, "电脑", "windows", 10)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := s.Enroll(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	var passwordHash []byte
	var storedToken, storedSession string
	if err = s.db.QueryRow(`SELECT password_hash FROM users WHERE id=?`, u.ID).Scan(&passwordHash); err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSession(ctx, u.ID, "原始会话令牌", "原始 CSRF 令牌", time.Now().Add(time.Hour).Unix(), "", passwordHash, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(passwordHash), "$argon2id$") {
		t.Fatal("密码未使用带盐 Argon2id 摘要")
	}
	if err = s.db.QueryRow(`SELECT token_hash FROM device_credentials`).Scan(&storedToken); err != nil {
		t.Fatal(err)
	}
	if storedToken == token {
		t.Fatal("数据库保存了设备原始凭据")
	}
	if err = s.db.QueryRow(`SELECT token_hash FROM sessions`).Scan(&storedSession); err != nil {
		t.Fatal(err)
	}
	if storedSession == "原始会话令牌" {
		t.Fatal("数据库保存了原始会话")
	}
	// 直接绕过应用层写入错误归属，仍必须被数据库拒绝。
	_, err = s.db.Exec(`INSERT INTO tunnels(id,owner_user_id,device_id,name,protocol,target,public_endpoint,enabled,version,state,created_at) VALUES('wrong',?,?,'错误','tcp','127.0.0.1:1','edge:20000',1,1,'pending_engine',0)`, other.ID, d.ID)
	if err == nil {
		t.Fatal("数据库允许跨账户绑定设备")
	}
	tunnel, err := s.CreateTunnel(ctx, u.ID, domain.TunnelInput{DeviceID: d.ID, Name: "网站", Protocol: "tcp", Target: "127.0.0.1:3000", PublicPort: 20000, Enabled: true}, "edge:20000", domain.Policy{TunnelLimit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var versions, events int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM config_revisions`).Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM outbox_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if versions != 1 || events != 1 {
		t.Fatal("快照与 outbox 不一致")
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Tunnel(ctx, u.ID, tunnel.ID); err != nil {
		t.Fatal("重开后丢失配置：", err)
	}
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM outbox_events WHERE status='pending'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatal("重开后丢失待处理事件")
	}
	// 账户停用后，两类凭据均必须立即失效。
	if _, err = s.db.Exec(`UPDATE users SET active=0 WHERE id=?`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Session(ctx, "原始会话令牌"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("停用账户的会话仍有效")
	}
	if _, err = s.DeviceIdentity(ctx, token); !errors.Is(err, domain.ErrDevicePaused) {
		t.Fatal("停用账户的设备凭据仍有效")
	}
}

// TestAtomicQuotaAndExpiredCode 验证并发配额和过期码兑换均不会产生额外设备凭据。
func TestAtomicQuotaAndExpiredCode(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "quota.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, err := s.CreateDevice(ctx, u.ID, "电脑", "linux", 1); results <- err }()
	}
	wg.Wait()
	close(results)
	success, quota := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, domain.ErrQuota) {
			quota++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || quota != 1 {
		t.Fatal("并发设备配额失效")
	}
	d, code, err := s.CreateDevice(ctx, u.ID, "过期设备", "linux", 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE enrollment_codes SET expires_at=0 WHERE device_id=?`, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Enroll(ctx, code); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("过期登记码仍可兑换")
	}
	var count int
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM device_credentials`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("过期兑换产生了凭据")
	}
}

// TestOutboxFailureRollsBack 用真实数据库故障证明保存失败时不会留下隧道、版本或入口占用。
func TestOutboxFailureRollsBack(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "rollback.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "alice", "Strong-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := s.CreateDevice(ctx, u.ID, "电脑", "linux", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`CREATE TRIGGER fail_outbox BEFORE INSERT ON outbox_events BEGIN SELECT RAISE(ABORT,'注入写入故障'); END`); err != nil {
		t.Fatal(err)
	}
	in := domain.TunnelInput{DeviceID: d.ID, Name: "站点", Protocol: "tcp", Target: "127.0.0.1:3000", PublicPort: 20000, Enabled: true}
	if _, err = s.CreateTunnel(ctx, u.ID, in, "edge:20000", domain.Policy{TunnelLimit: 10}); err == nil {
		t.Fatal("outbox 写入失败仍报告保存成功")
	}
	for _, table := range []string{"tunnels", "public_bindings", "config_revisions", "outbox_events"} {
		var count int
		// 表名来自固定测试白名单，不包含外部输入。
		if err = s.db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("事务回滚后 %s 仍有残留", table)
		}
	}
	if _, err = s.db.Exec(`DROP TRIGGER fail_outbox`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateTunnel(ctx, u.ID, in, "edge:20000", domain.Policy{TunnelLimit: 10}); err != nil {
		t.Fatal("失败的事务占用了端口：", err)
	}
}
