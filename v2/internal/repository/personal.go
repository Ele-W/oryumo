package repository

import (
	"context"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// RuntimeGeneration 在读取期望状态前记录删除代次。
func (s *Store) RuntimeGeneration() uint64 {
	s.runtimeGate.RLock()
	defer s.runtimeGate.RUnlock()
	return s.generation
}

// ApplySnapshot 只允许仍有效的快照更新引擎；不在数据库事务内等待网络。
func (s *Store) ApplySnapshot(generation uint64, apply func()) bool {
	s.runtimeGate.RLock()
	defer s.runtimeGate.RUnlock()
	if generation != s.generation {
		return false
	}
	apply()
	return true
}

// RenameDevice 仅修改当前账户指定设备的展示名称，同时记录审计。
func (s *Store) RenameDevice(ctx context.Context, owner, id, name string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var changed string
	if err = tx.QueryRowContext(ctx, `UPDATE devices SET name=? WHERE owner_user_id=? AND id=? RETURNING id`, name, owner, id).Scan(&changed); err != nil {
		return resourceError(err)
	}
	if err = audit(ctx, tx, owner, "device.rename", id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteTunnel 核对所有权与版本后，原子清理历史、事件和入口预留，再使旧运行快照失效。
func (s *Store) DeleteTunnel(ctx context.Context, owner, id string, expected int64, deviceToken ...string) error {
	s.runtimeGate.Lock()
	defer s.runtimeGate.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkDeviceMutation(ctx, tx, owner, "", id, deviceToken); err != nil {
		return err
	}
	var version int64
	if err = tx.QueryRowContext(ctx, `SELECT version FROM tunnels WHERE owner_user_id=? AND id=?`, owner, id).Scan(&version); err != nil {
		return resourceError(err)
	}
	if expected != version {
		return domain.ErrConflict
	}
	// 外键要求先清理版本事件，再清理对应版本；隧道删除时自动释放公开入口。
	for _, query := range []string{
		`DELETE FROM outbox_events WHERE owner_user_id=? AND tunnel_id=?`,
		`DELETE FROM config_revisions WHERE owner_user_id=? AND tunnel_id=?`,
		`DELETE FROM tunnels WHERE owner_user_id=? AND id=?`,
	} {
		if _, err = tx.ExecContext(ctx, query, owner, id); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, owner, "tunnel.delete", id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.generation++
	return nil
}
