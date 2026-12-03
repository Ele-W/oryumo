// Package repository 实现单实例 SQLite 存储；所有用户资源方法都要求明确的账户范围。
package repository

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"golang.org/x/crypto/bcrypt"
	"modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed migration_v2.sql
var migrationV2 string

// Store 只持有数据库连接；旧版 Bridge 和全局文件模型不能进入本层。
type Store struct{ db *sql.DB }

// Open 使用单连接串行化写事务，确保配额检查与资源预留没有并发间隙。
func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if _, err = db.Exec(`PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000; PRAGMA journal_mode=WAL;`); err != nil {
		db.Close()
		return nil, err
	}
	var version int
	if err = db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		db.Close()
		return nil, err
	}
	if version > 2 {
		db.Close()
		return nil, fmt.Errorf("数据库版本 %d 高于当前程序支持的版本", version)
	}
	if version == 0 {
		tx, err := db.Begin()
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err = tx.Exec(schema); err != nil {
			tx.Rollback()
			db.Close()
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 2 {
		// SQLite 的外键开关只能在事务外修改，迁移结束后必须重新打开。
		if _, err = db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
			db.Close()
			return nil, err
		}
		tx, beginErr := db.Begin()
		if beginErr != nil {
			db.Close()
			return nil, beginErr
		}
		if _, err = tx.Exec(migrationV2); err == nil {
			var violations int
			err = tx.QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations)
			if err == nil && violations > 0 {
				err = errors.New("数据库迁移发现资源外键不一致")
			}
		}
		if err != nil {
			tx.Rollback()
			db.Close()
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			db.Close()
			return nil, err
		}
		if _, err = db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

// Close 释放连接；调用者必须先等待 HTTP 请求结束。
func (s *Store) Close() error { return s.db.Close() }

// Ping 验证实际数据库连接，供服务端就绪检查使用，失败时不暴露数据库路径。
func (s *Store) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

// constraint 将唯一键竞争转换为稳定的业务错误，其他存储故障仍交由上层记录。
func constraint(err error) error {
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && (sqliteErr.Code() == 1555 || sqliteErr.Code() == 2067) {
		return domain.ErrConflict
	}
	return err
}

// resourceError 统一处理越权和不存在，避免资源枚举。
func resourceError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	return err
}

// audit 与资源变更处于同一事务；失败时整个操作回滚。
func audit(ctx context.Context, tx *sql.Tx, owner, action, resource string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_events(owner_user_id,action,resource_id,created_at) VALUES(?,?,?,?)`, owner, action, resource, time.Now().Unix())
	return err
}

// CreateUser 仅由本地管理命令调用；不提供公开注册或默认管理员口令。
func (s *Store) CreateUser(ctx context.Context, username, password string) (domain.User, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return domain.User{}, err
	}
	id, err := auth.Secret()
	if err != nil {
		return domain.User{}, err
	}
	u := domain.User{ID: id, Username: username}
	_, err = s.db.ExecContext(ctx, `INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,?,?)`, id, username, hash, time.Now().Unix())
	return u, constraint(err)
}

// PasswordRecord 仅供登录用例使用；调用失败时登录层仍执行一次密码比对。
func (s *Store) PasswordRecord(ctx context.Context, username string) (domain.User, []byte, error) {
	var u domain.User
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,username,password_hash FROM users WHERE username=? AND active=1`, username).Scan(&u.ID, &u.Username, &hash)
	return u, hash, err
}

// CreateSession 清除过期会话后写入新摘要，原始令牌只返回调用者。
func (s *Store) CreateSession(ctx context.Context, owner, token, csrf string, expires int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at<=?`, time.Now().Unix()); err != nil {
		return err
	}
	// 条件写入防止账户在密码验证后被停用仍获得新会话。
	r, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,csrf_hash,owner_user_id,expires_at) SELECT ?,?,?,? WHERE EXISTS(SELECT 1 FROM users WHERE id=? AND active=1)`, auth.Digest(token), auth.Digest(csrf), owner, expires, owner)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrUnauthorized
	}
	if err = audit(ctx, tx, owner, "session.login", owner); err != nil {
		return err
	}
	return tx.Commit()
}

// Session 每次重新检查账户状态；已停用账户的旧 Cookie 不能继续使用。
func (s *Store) Session(ctx context.Context, token string) (domain.User, string, error) {
	var u domain.User
	var csrfHash string
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,s.csrf_hash FROM sessions s JOIN users u ON u.id=s.owner_user_id WHERE s.token_hash=? AND s.expires_at>? AND u.active=1`, auth.Digest(token), time.Now().Unix()).Scan(&u.ID, &u.Username, &csrfHash)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrUnauthorized
	}
	return u, csrfHash, err
}

// Logout 按当前账户和令牌精确撤销会话，不影响独立设备凭据。
func (s *Store) Logout(ctx context.Context, owner, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE owner_user_id=? AND token_hash=?`, owner, auth.Digest(token))
	return err
}

// Devices 仅列出当前账户设备，空结果始终编码为空数组。
func (s *Store) Devices(ctx context.Context, owner string) ([]domain.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,platform,status,created_at FROM devices WHERE owner_user_id=? ORDER BY created_at DESC,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.Device{}
	for rows.Next() {
		var d domain.Device
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &d.Status, &d.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, d)
	}
	return list, rows.Err()
}

// CreateDevice 原子检查配额并生成十分钟登记码，数据库只保存摘要。
func (s *Store) CreateDevice(ctx context.Context, owner, name, platform string, limit int) (domain.Device, string, error) {
	id, err := auth.Secret()
	if err != nil {
		return domain.Device{}, "", err
	}
	code, err := auth.Secret()
	if err != nil {
		return domain.Device{}, "", err
	}
	d := domain.Device{ID: id, Name: name, Platform: platform, Status: "pending", CreatedAt: time.Now().Unix()}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return d, "", err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM devices WHERE owner_user_id=? AND status!='revoked'`, owner).Scan(&count); err != nil {
		return d, "", err
	}
	if count >= limit {
		return d, "", domain.ErrQuota
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO devices(id,owner_user_id,name,platform,status,created_at) VALUES(?,?,?,?,?,?)`, d.ID, owner, d.Name, d.Platform, d.Status, d.CreatedAt); err != nil {
		return d, "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO enrollment_codes(code_hash,owner_user_id,device_id,expires_at) VALUES(?,?,?,?)`, auth.Digest(code), owner, d.ID, d.CreatedAt+600); err != nil {
		return d, "", err
	}
	if err = audit(ctx, tx, owner, "device.create", d.ID); err != nil {
		return d, "", err
	}
	if err = tx.Commit(); err != nil {
		return d, "", err
	}
	return d, code, nil
}

// RenewEnrollment 只允许未撤销设备更新登记码，并使旧登记码立即失效。
func (s *Store) RenewEnrollment(ctx context.Context, owner, id string) (string, error) {
	code, err := auth.Secret()
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM devices WHERE id=? AND owner_user_id=?`, id, owner).Scan(&status); err != nil {
		return "", resourceError(err)
	}
	if status != "pending" {
		return "", domain.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM enrollment_codes WHERE device_id=? AND owner_user_id=?`, id, owner); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO enrollment_codes(code_hash,owner_user_id,device_id,expires_at) VALUES(?,?,?,?)`, auth.Digest(code), owner, id, time.Now().Unix()+600); err != nil {
		return "", err
	}
	if err = audit(ctx, tx, owner, "device.enrollment_renew", id); err != nil {
		return "", err
	}
	return code, tx.Commit()
}

// Enroll 原子消费登记码；重复兑换、过期码、停用账户统一返回认证失败。
func (s *Store) Enroll(ctx context.Context, code string) (string, string, error) {
	token, err := auth.Secret()
	if err != nil {
		return "", "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	var owner, id string
	err = tx.QueryRowContext(ctx, `SELECT e.owner_user_id,e.device_id FROM enrollment_codes e JOIN devices d ON d.id=e.device_id JOIN users u ON u.id=e.owner_user_id WHERE e.code_hash=? AND e.expires_at>? AND d.status='pending' AND u.active=1`, auth.Digest(code), time.Now().Unix()).Scan(&owner, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", domain.ErrUnauthorized
	}
	if err != nil {
		return "", "", err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM enrollment_codes WHERE code_hash=?`, auth.Digest(code)); err != nil {
		return "", "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO device_credentials(token_hash,owner_user_id,device_id) VALUES(?,?,?)`, auth.Digest(token), owner, id); err != nil {
		return "", "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE devices SET status='registered' WHERE id=? AND owner_user_id=?`, id, owner); err != nil {
		return "", "", err
	}
	if err = audit(ctx, tx, owner, "device.enroll", id); err != nil {
		return "", "", err
	}
	return id, token, tx.Commit()
}

// DeviceIdentity 仅认证设备身份，不把设备凭据当作用户会话或配置读取权限。
func (s *Store) DeviceIdentity(ctx context.Context, token string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT d.id FROM device_credentials c JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=c.owner_user_id WHERE c.token_hash=? AND d.status='registered' AND u.active=1`, auth.Digest(token)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrUnauthorized
	}
	return id, err
}

// Events 仅返回本账户最近一百条脱敏操作记录。
func (s *Store) Events(ctx context.Context, owner string) ([]domain.AuditEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,action,resource_id,created_at FROM audit_events WHERE owner_user_id=? ORDER BY id DESC LIMIT 100`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.AuditEvent{}
	for rows.Next() {
		var e domain.AuditEvent
		if err = rows.Scan(&e.ID, &e.Action, &e.ResourceID, &e.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}
