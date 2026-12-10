package repository

import "context"

// Favorites 只列出当前账户主动收藏的隧道，删除隧道时由复合外键清理标记。
func (s *Store) Favorites(ctx context.Context, owner string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT tunnel_id FROM tunnel_favorites WHERE owner_user_id=? AND enabled=1 ORDER BY tunnel_id", owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// SetFavorite 用单条写入同时检查隧道归属。历史标记只在首次导入时生效，保留其他设备后来取消收藏的决定。
func (s *Store) SetFavorite(ctx context.Context, owner, id string, enabled, ifUnset bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var found string
	if err = tx.QueryRowContext(ctx, "SELECT id FROM tunnels WHERE owner_user_id=? AND id=?", owner, id).Scan(&found); err != nil {
		return resourceError(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tunnel_favorites(owner_user_id,tunnel_id,enabled) VALUES(?,?,?) ON CONFLICT(owner_user_id,tunnel_id) DO UPDATE SET enabled=excluded.enabled WHERE NOT ?`, owner, id, enabled, ifUnset)
	if err != nil {
		return err
	}
	return tx.Commit()
}
