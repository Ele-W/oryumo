package repository

import (
	"context"
	"database/sql"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// InitAdmin 仅供本机运维显式指定首位管理员。保留原身份和密码，并注销提权前的会话。
func (s *Store) InitAdmin(ctx context.Context, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, role string
	if err = tx.QueryRowContext(ctx, "SELECT id,role FROM users WHERE username=? AND active=1", name).Scan(&id, &role); err != nil {
		return resourceError(err)
	}
	if role == "admin" {
		return nil
	}
	result, err := tx.ExecContext(ctx, "UPDATE users SET role='admin' WHERE id=? AND NOT EXISTS(SELECT 1 FROM users WHERE role='admin')", id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return domain.ErrConflict
	}
	if err = revokeAccountSessions(ctx, tx, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, id, "account.init_admin", id); err != nil {
		return err
	}
	return tx.Commit()
}

// Accounts 只返回客户端账户的状态，平台管理员不能通过此列表操作其他管理员。
func (s *Store) Accounts(ctx context.Context) ([]domain.Account, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,username,role,must_change,active,created_at FROM users WHERE role='client' ORDER BY username COLLATE NOCASE")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.Account{}
	for rows.Next() {
		var item domain.Account
		if err = rows.Scan(&item.ID, &item.Username, &item.Role, &item.MustChange, &item.Active, &item.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

// CreateClient 在同一事务创建普通用户并记录操作者，创建后即可使用该密码登录。
// 本机首户引导要求已有管理员且尚无客户端用户；普通后台开户继续采用常规密码规则。
func (s *Store) CreateClient(ctx context.Context, actor, name, password string, first bool) (domain.User, error) {
	var u domain.User
	hash, err := auth.HashPassword(password)
	if err != nil {
		return u, err
	}
	id, err := auth.Secret()
	if err != nil {
		return u, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return u, err
	}
	defer tx.Rollback()
	if first {
		err = tx.QueryRowContext(ctx, "SELECT id FROM users WHERE role='admin' AND active=1 AND NOT EXISTS(SELECT 1 FROM users WHERE role='client') LIMIT 1").Scan(&actor)
		if err == sql.ErrNoRows {
			return u, domain.ErrConflict
		}
		if err != nil {
			return u, err
		}
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,?,?)", id, name, hash, time.Now().Unix())
	if err != nil {
		return u, constraint(err)
	}
	if err = audit(ctx, tx, actor, "account.create", id); err != nil {
		return u, err
	}
	u = domain.User{ID: id, Username: name, Role: "client"}
	return u, tx.Commit()
}

// revokeAccountSessions 与密码或状态更新同事务执行，恢复账号也不会复活旧登录。
func revokeAccountSessions(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE owner_user_id=?", id)
	return err
}

// ReplacePassword 更新密码并销毁全部登录。本人改密使用已验证的旧哈希作并发条件。
func (s *Store) ReplacePassword(ctx context.Context, actor, id string, hash, verified []byte) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var result sql.Result
	action := "account.reset_password"
	if actor == id {
		action = "account.change_password"
		result, err = tx.ExecContext(ctx, "UPDATE users SET password_hash=?,must_change=0 WHERE id=? AND active=1 AND password_hash=?", hash, id, verified)
	} else {
		result, err = tx.ExecContext(ctx, "UPDATE users SET password_hash=?,must_change=0 WHERE id=? AND role='client'", hash, id)
	}
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return domain.ErrNotFound
	}
	if err = revokeAccountSessions(ctx, tx, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, action, id); err != nil {
		return err
	}
	return tx.Commit()
}

// SetAccountActive 串行化权限变更与运行时快照，停用同步收回设备连接及已在转发的隧道。
func (s *Store) SetAccountActive(ctx context.Context, actor, id string, active bool, disconnect, stop func(string)) error {
	s.runtimeGate.Lock()
	defer s.runtimeGate.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var previous bool
	if err = tx.QueryRowContext(ctx, "SELECT active FROM users WHERE id=? AND role='client'", id).Scan(&previous); err != nil {
		return resourceError(err)
	}
	if previous == active {
		return nil
	}
	if _, err = tx.ExecContext(ctx, "UPDATE users SET active=? WHERE id=?", active, id); err != nil {
		return err
	}
	var devices, tunnels []string
	action := "account.enable"
	if !active {
		action = "account.disable"
		if err = revokeAccountSessions(ctx, tx, id); err != nil {
			return err
		}
		// 提交前收集完整运行对象，避免客户端断开请求后遗漏需要停止的入口。
		rows, err := tx.QueryContext(ctx, "SELECT id,0 FROM devices WHERE owner_user_id=? UNION ALL SELECT id,1 FROM tunnels WHERE owner_user_id=?", id, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var key string
			var isTunnel bool
			if err = rows.Scan(&key, &isTunnel); err != nil {
				rows.Close()
				return err
			}
			if isTunnel {
				tunnels = append(tunnels, key)
			} else {
				devices = append(devices, key)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, actor, action, id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.generation++
	for _, key := range tunnels {
		if stop != nil {
			stop(key)
		}
	}
	for _, key := range devices {
		if disconnect != nil {
			disconnect(key)
		}
	}
	return nil
}
