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

// RuntimeItems 同一次查询读取隧道及所属设备的许可，避免设备删除期间读到半份快照。
// 撤销或停用账户会强制停止隧道；临时暂停或待登记由控制会话的离线状态反映。
func (s *Store) RuntimeItems(ctx context.Context) ([]RuntimeItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tunnelColumns+`,owner_user_id,
		EXISTS(SELECT 1 FROM devices d JOIN users u ON u.id=d.owner_user_id
			WHERE d.id=tunnels.device_id AND d.owner_user_id=tunnels.owner_user_id AND d.status!='revoked' AND u.active=1)
		FROM tunnels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RuntimeItem{}
	for rows.Next() {
		var item RuntimeItem
		item.Tunnel, err = scanTunnel(rows, &item.Owner, &item.Allowed)
		if err != nil {
			return nil, err
		}
		item.Tunnel.TrafficOwner = item.Owner
		list = append(list, item)
	}
	return list, rows.Err()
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
