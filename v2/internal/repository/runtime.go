package repository

import (
	"context"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// RuntimeItem 只供可信后台调和器使用；HTTP 没有无范围资源读取入口。
type RuntimeItem struct {
	Owner   string
	Tunnel  domain.Tunnel
	Allowed bool
}

// RuntimeItems 统一推导账户、设备和凭据有效性，停用账户的既有连接同样会被回收。
func (s *Store) RuntimeItems(ctx context.Context) ([]RuntimeItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,owner_user_id FROM tunnels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	list := []RuntimeItem{}
	for rows.Next() {
		var item RuntimeItem
		if err = rows.Scan(&item.Tunnel.ID, &item.Owner); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, item)
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return nil, rowErr
	}
	for i := range list {
		item := &list[i]
		item.Tunnel, err = s.Tunnel(ctx, item.Owner, item.Tunnel.ID)
		if err != nil {
			return nil, err
		}
		err = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM devices d JOIN users u ON u.id=d.owner_user_id JOIN device_credentials c ON c.device_id=d.id WHERE d.id=? AND d.owner_user_id=? AND d.status='registered' AND u.active=1)`, item.Tunnel.DeviceID, item.Owner).Scan(&item.Allowed)
		if err != nil {
			return nil, err
		}
		// 尚未登记的设备应显示等待上线，只有撤销或停用才作强制终止。
		if !item.Allowed {
			var invalid bool
			if err = s.db.QueryRowContext(ctx, `SELECT d.status='revoked' OR u.active=0 FROM devices d JOIN users u ON u.id=d.owner_user_id WHERE d.id=? AND d.owner_user_id=?`, item.Tunnel.DeviceID, item.Owner).Scan(&invalid); err != nil {
				return nil, err
			}
			item.Allowed = !invalid
		}
	}
	return list, nil
}

// RecordRuntime 用当前期望版本做条件写入，过期回执不能把暂停或更新覆盖成运行中。
func (s *Store) RecordRuntime(ctx context.Context, item RuntimeItem, state string, applied int64, message string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.ExecContext(ctx, `UPDATE tunnels SET state=?,applied_version=?,last_error=? WHERE id=? AND owner_user_id=? AND version=?`, state, applied, message, item.Tunnel.ID, item.Owner, item.Tunnel.Version)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	status := "pending"
	if state == "running" || state == "paused" || state == "device_revoked" {
		status = "applied"
	} else if state == "apply_failed" {
		status = "failed"
	}
	if _, err = tx.ExecContext(ctx, `UPDATE outbox_events SET status=? WHERE tunnel_id=? AND owner_user_id=? AND version=?`, status, item.Tunnel.ID, item.Owner, item.Tunnel.Version); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE outbox_events SET status='failed' WHERE tunnel_id=? AND owner_user_id=? AND version<? AND status='pending'`, item.Tunnel.ID, item.Owner, item.Tunnel.Version); err != nil {
		return err
	}
	return tx.Commit()
}

// ResetRuntime 在服务重启后清除上一次进程的运行状态，随后按期望配置重建。
func (s *Store) ResetRuntime(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tunnels SET state=CASE WHEN state='device_revoked' THEN state ELSE 'pending_engine' END,applied_version=0,last_error=''`)
	return err
}
