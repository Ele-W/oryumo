package repository

import (
	"context"
	"database/sql"
	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// DeviceOwner 用真实凭据确定本设备及所属账号，调用方不能自行指定管理范围。
func (s *Store) DeviceOwner(ctx context.Context, token string) (string, string, error) {
	id, err := s.DeviceIdentity(ctx, token)
	if err != nil {
		return "", "", err
	}
	var owner string
	err = s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM devices WHERE id=?`, id).Scan(&owner)
	return owner, id, resourceError(err)
}

// checkDeviceMutation 在实际写入事务中再次核对凭据和范围，阻止撤销后重放及同账号跨设备修改。
func checkDeviceMutation(ctx context.Context, tx *sql.Tx, owner, deviceID, tunnelID string, tokens []string) error {
	if len(tokens) == 0 {
		return nil
	}
	if len(tokens) != 1 || len(tokens[0]) != 64 {
		return domain.ErrUnauthorized
	}
	var bound string
	err := tx.QueryRowContext(ctx, `SELECT d.id FROM device_credentials c JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=d.owner_user_id WHERE c.token_hash=? AND d.owner_user_id=? AND d.status='registered' AND d.connection_paused=0 AND u.active=1`, auth.Digest(tokens[0]), owner).Scan(&bound)
	if err == sql.ErrNoRows {
		return domain.ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if tunnelID != "" {
		if err = tx.QueryRowContext(ctx, `SELECT device_id FROM tunnels WHERE id=? AND owner_user_id=?`, tunnelID, owner).Scan(&deviceID); err != nil {
			return resourceError(err)
		}
	}
	if bound != deviceID {
		return domain.ErrNotFound
	}
	return nil
}
