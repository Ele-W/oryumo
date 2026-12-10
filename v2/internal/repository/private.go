package repository

import (
	"context"
	"database/sql"
	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"net"
	"strconv"
	"time"
)

// SetPrivacy 在同一事务更新设备策略和受影响的隧道版本；运行快照锁保证旧监听不能复活。
func (s *Store) SetPrivacy(ctx context.Context, owner, id string, device, private bool, version int64, policy domain.Policy, stop func(string)) error {
	s.runtimeGate.Lock()
	defer s.runtimeGate.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var changed []domain.Tunnel
	if device {
		var prev bool
		if err = tx.QueryRowContext(ctx, "SELECT private FROM devices WHERE owner_user_id=? AND id=?", owner, id).Scan(&prev); err != nil {
			return resourceError(err)
		}
		if prev == private {
			return nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE devices SET private=? WHERE owner_user_id=? AND id=?", private, owner, id); err != nil {
			return err
		}
		// 解除整机限制时保留单条私密状态，重新公开必须明确选中该隧道。
		if private {
			rows, err := tx.QueryContext(ctx, "SELECT "+tunnelColumns+" FROM tunnels WHERE owner_user_id=? AND device_id=? AND private=0", owner, id)
			if err != nil {
				return err
			}
			for rows.Next() {
				t, err := scanTunnel(rows)
				if err != nil {
					rows.Close()
					return err
				}
				changed = append(changed, t)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
		}
		if err = audit(ctx, tx, owner, "device.privacy", id); err != nil {
			return err
		}
	} else {
		t, err := scanTunnel(tx.QueryRowContext(ctx, "SELECT "+tunnelColumns+" FROM tunnels WHERE owner_user_id=? AND id=?", owner, id))
		if err != nil {
			return err
		}
		if t.Version != version {
			return domain.ErrConflict
		}
		if t.Private == private {
			return nil
		}
		var forced bool
		if err = tx.QueryRowContext(ctx, "SELECT private FROM devices WHERE owner_user_id=? AND id=?", owner, t.DeviceID).Scan(&forced); err != nil {
			return err
		}
		if forced && !private {
			return domain.ErrConflict
		}
		changed = append(changed, t)
	}
	for i := range changed {
		t := &changed[i]
		t.Private = private
		t.Version++
		// 首次主动公开才分配入口；以前发布过的服务沿用原预留。
		if !private && t.PublicEndpoint == "" {
			port := 0
			if t.Protocol == "tcp" {
				port, err = freePublicPort(ctx, tx, policy)
				if err != nil {
					return err
				}
				t.PublicEndpoint = net.JoinHostPort(policy.PublicHost, strconv.Itoa(port))
			} else {
				if policy.DomainSuffix == "" {
					return domain.ErrInvalid
				}
				t.PublicEndpoint = "service-" + t.ID[:12] + "." + owner[:32] + "." + owner[32:] + "." + policy.DomainSuffix
			}
			if err = reserveBinding(ctx, tx, *t, port); err != nil {
				return err
			}
		}
		if t.State != "device_revoked" {
			t.State = "pending_engine"
		}
		if _, err = tx.ExecContext(ctx, "UPDATE tunnels SET private=?,version=?,state=?,public_endpoint=?,last_error='' WHERE owner_user_id=? AND id=?", private, t.Version, t.State, t.PublicEndpoint, owner, t.ID); err != nil {
			return err
		}
		t.LastError = ""
		if err = revision(ctx, tx, owner, "tunnel.privacy", *t); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.generation++
	for _, t := range changed {
		if stop != nil {
			stop(t.ID)
		}
	}
	return nil
}

// LoginSession 只包含可供用户识别和撤销的标识，不包含可用于认证的令牌。
type LoginSession struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Expires int64  `json:"expires_at"`
	Current bool   `json:"current"`
}

// CurrentLogin 同时复查用户、令牌与有效期，避免撤销与私密连接建立之间存在间隙。
func (s *Store) CurrentLogin(ctx context.Context, owner, token string) (LoginSession, error) {
	var info LoginSession
	err := s.db.QueryRowContext(ctx, "SELECT s.session_id,s.client_name,s.expires_at FROM sessions s JOIN users u ON s.owner_user_id=u.id WHERE u.active=1 AND u.id=? AND s.token_hash=? AND s.expires_at>?", owner, auth.Digest(token), time.Now().Unix()).Scan(&info.ID, &info.Name, &info.Expires)
	if err == sql.ErrNoRows {
		err = domain.ErrUnauthorized
	}
	return info, err
}

// Logins 列出本账号仍有效的登录，从不可复用的会话标识识别本机。
func (s *Store) Logins(ctx context.Context, owner, token string) ([]LoginSession, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT session_id,COALESCE(NULLIF(display_name,''),client_name),expires_at,token_hash=? FROM sessions WHERE owner_user_id=? AND expires_at>? ORDER BY expires_at DESC,session_id", auth.Digest(token), owner, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []LoginSession{}
	for rows.Next() {
		var i LoginSession
		if err = rows.Scan(&i.ID, &i.Name, &i.Expires, &i.Current); err != nil {
			return nil, err
		}
		list = append(list, i)
	}
	return list, rows.Err()
}

// RevokeLogin 只删除所属账号选定的登录，会话撤销与审计共同提交。
func (s *Store) RevokeLogin(ctx context.Context, owner, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var deleted string
	if err = tx.QueryRowContext(ctx, "DELETE FROM sessions WHERE owner_user_id=? AND session_id=? RETURNING session_id", owner, id).Scan(&deleted); err != nil {
		return resourceError(err)
	}
	if err = audit(ctx, tx, owner, "session.revoke", id); err != nil {
		return err
	}
	return tx.Commit()
}
