package repository

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"golang.org/x/crypto/bcrypt"
)

// TestPasswordPolicyMigration 将待改密的旧账号连同已有会话写入版本七数据库，再按上线流程重开。
func TestPasswordPolicyMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "upgrade.db")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if store != nil {
			store.Close()
		}
	}()
	// 选择恰好 72 字节的旧密码，同时验证带额外后缀的输入不能匹配旧摘要。
	password := strings.Repeat("密", 24)
	user, err := store.CreateUser(ctx, "old-client", password)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec("UPDATE users SET password_hash=?,must_change=1 WHERE id=?", legacy, user.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.CreateSession(ctx, user.ID, "old-session", "old-csrf", time.Now().Add(time.Hour).Unix(), "", legacy, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec("DROP TABLE device_access_rules; ALTER TABLE devices DROP COLUMN access_version; PRAGMA user_version=7"); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	saved, hash, err := store.PasswordRecord(ctx, user.Username)
	if err != nil || saved.MustChange || saved.ID != user.ID || string(hash) != string(legacy) || !auth.PasswordMatches(hash, password) || auth.PasswordMatches(hash, password+"尾") {
		t.Fatal("旧账号升级未保留原密码和直接登录能力", err)
	}
	if session, _, err := store.Session(ctx, "old-session"); err != nil || session.ID != saved.ID || session.MustChange {
		t.Fatal("升级后原会话不可用", err)
	}
}

// TestFirstClientAndCredentialRotation 验证首户引导只成功一次，密码轮换后旧验证结果也不能签发会话。
func TestFirstClientAndCredentialRotation(t *testing.T) {
	ctx := context.Background()
	store, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	admin, err := store.CreateUser(ctx, "owner", "Test-operator-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.InitAdmin(ctx, admin.Username); err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateClient(ctx, "", "client-a", "Temp1234", true)
	if err != nil || user.MustChange {
		t.Fatal("首户应能直接登录", err)
	}
	if _, err = store.CreateClient(ctx, "", "client-b", "Temp5678", true); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("重复首户引导应拒绝", err)
	}
	_, old, err := store.PasswordRecord(ctx, user.Username)
	if err != nil {
		t.Fatal(err)
	}
	// 替换操作只接受仓储调用者已生成的新哈希，使用测试管理员的哈希模拟完成轮换。
	_, updated, err := store.PasswordRecord(ctx, admin.Username)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReplacePassword(ctx, admin.ID, user.ID, updated, nil); err != nil {
		t.Fatal(err)
	}
	if err = store.CreateSession(ctx, user.ID, "旧验证", "独立校验", time.Now().Add(time.Hour).Unix(), "", old, ""); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal("轮换前完成的密码校验签发了新会话", err)
	}
}
