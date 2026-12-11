package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// tunnelColumns 统一读取字段，避免列表、详情和版本快照发生字段漂移。
const tunnelColumns = `id,device_id,name,protocol,target,public_endpoint,enabled,version,state,created_at,applied_version,last_error,private`

// scanner 使普通查询和事务查询共用同一个解码函数。
type scanner interface{ Scan(...any) error }

// scanTunnel 按统一列顺序读取隧道；后台查询的附加字段留在调用者，不进入客户端模型。
func scanTunnel(row scanner, extra ...any) (domain.Tunnel, error) {
	var t domain.Tunnel
	fields := []any{&t.ID, &t.DeviceID, &t.Name, &t.Protocol, &t.Target, &t.PublicEndpoint, &t.Enabled, &t.Version, &t.State, &t.CreatedAt, &t.AppliedVersion, &t.LastError, &t.Private}
	err := row.Scan(append(fields, extra...)...)
	t.AccessControlled = true
	return t, resourceError(err)
}

// Tunnels 对列表同样应用账户范围；不能先全量读取再在 HTTP 层过滤。
func (s *Store) Tunnels(ctx context.Context, owner string) ([]domain.Tunnel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE owner_user_id=? ORDER BY created_at DESC,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.Tunnel{}
	for rows.Next() {
		t, err := scanTunnel(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

// Tunnel 根据会话所有者查询；不存在与其他账户持有的 ID 返回相同错误。
func (s *Store) Tunnel(ctx context.Context, owner, id string) (domain.Tunnel, error) {
	return scanTunnel(s.db.QueryRowContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE id=? AND owner_user_id=?`, id, owner))
}

// DeviceWorkspace 在数据库查询中同时限制账户和设备，越权设备与不存在设备返回相同错误。
func (s *Store) DeviceWorkspace(ctx context.Context, owner, deviceID string) (domain.DeviceWorkspace, error) {
	var id string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM devices WHERE id=? AND owner_user_id=?`, deviceID, owner).Scan(&id); err != nil {
		return domain.DeviceWorkspace{}, resourceError(err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE owner_user_id=? AND device_id=? ORDER BY created_at DESC,id`, owner, id)
	if err != nil {
		return domain.DeviceWorkspace{}, err
	}
	defer rows.Close()
	workspace := domain.DeviceWorkspace{DeviceID: id, Items: []domain.Tunnel{}, CheckedAt: time.Now().Unix()}
	for rows.Next() {
		tunnel, err := scanTunnel(rows)
		if err != nil {
			return domain.DeviceWorkspace{}, err
		}
		workspace.Items = append(workspace.Items, tunnel)
	}
	return workspace, rows.Err()
}

// DeviceKeyWorkspace 根据有效设备令牌推导账户和设备，调用者不能通过参数切换读取对象。
func (s *Store) DeviceKeyWorkspace(ctx context.Context, token string) (domain.DeviceWorkspace, error) {
	id, err := s.DeviceIdentity(ctx, token)
	if err != nil {
		return domain.DeviceWorkspace{}, err
	}
	var owner string
	if err := s.db.QueryRowContext(ctx, `SELECT owner_user_id FROM device_credentials WHERE device_id=? AND token_hash=?`, id, auth.Digest(token)).Scan(&owner); err != nil {
		return domain.DeviceWorkspace{}, resourceError(err)
	}
	return s.DeviceWorkspace(ctx, owner, id)
}

// revision 在同一事务写入配置快照、待处理事件和脱敏审计。
func revision(ctx context.Context, tx *sql.Tx, owner, action string, t domain.Tunnel) error {
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	if _, err = tx.ExecContext(ctx, `INSERT INTO config_revisions(owner_user_id,tunnel_id,version,snapshot,created_at) VALUES(?,?,?,?,?)`, owner, t.ID, t.Version, string(b), now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO outbox_events(owner_user_id,tunnel_id,version,created_at) VALUES(?,?,?,?)`, owner, t.ID, t.Version, now); err != nil {
		return err
	}
	return audit(ctx, tx, owner, action, t.ID)
}

// freePublicPort 在写事务内从允许范围中选取最小空闲入口。
func freePublicPort(ctx context.Context, tx *sql.Tx, policy domain.Policy) (int, error) {
	var port int
	err := tx.QueryRowContext(ctx, `WITH candidates(port) AS (SELECT ? UNION ALL SELECT CAST(value AS INTEGER)+1 FROM public_bindings WHERE kind='tcp' AND CAST(value AS INTEGER) BETWEEN ? AND ?-1)
            SELECT port FROM candidates WHERE NOT EXISTS(SELECT 1 FROM public_bindings WHERE kind='tcp' AND value=CAST(port AS TEXT)) ORDER BY port LIMIT 1`, policy.PortMin, policy.PortMin, policy.PortMax).Scan(&port)
	if err == sql.ErrNoRows {
		return 0, domain.ErrPortPoolFull
	}
	if err != nil {
		return 0, err
	}

	return port, nil
}

// reserveBinding 只给公开隧道分配入口，暂停和切成私密可保留原有地址。
func reserveBinding(ctx context.Context, tx *sql.Tx, t domain.Tunnel, port int) error {
	value := t.PublicEndpoint
	if t.Protocol == "tcp" {
		value = strconv.Itoa(port)
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO public_bindings(kind,value,tunnel_id) VALUES(?,?,?)", t.Protocol, value, t.ID)
	return constraint(err)
}

// CreateTunnel 归属、配额、入口唯一占用和初始版本在一个事务中完成。
func (s *Store) CreateTunnel(ctx context.Context, owner string, in domain.TunnelInput, endpoint string, policy domain.Policy, deviceToken ...string) (domain.Tunnel, error) {
	id, err := auth.Secret()
	if err != nil {
		return domain.Tunnel{}, err
	}
	t := domain.Tunnel{AccessControlled: true, ID: id, DeviceID: in.DeviceID, Name: in.Name, Protocol: in.Protocol, Target: in.Target, PublicEndpoint: endpoint, Enabled: in.Enabled, Version: 1, State: "pending_engine", CreatedAt: time.Now().Unix()}
	if !t.Enabled {
		t.State = "paused"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return t, err
	}
	defer tx.Rollback()
	if err = checkDeviceMutation(ctx, tx, owner, in.DeviceID, "", deviceToken); err != nil {
		return t, err
	}
	// 用原始输入生成摘要，自动分配出的端口不参与比较。已成功的重试直接返回首次记录。
	var fingerprint string
	if in.RequestID != "" {
		payload, err := json.Marshal(in)
		if err != nil {
			return t, err
		}
		fingerprint = auth.Digest(string(payload))
		var previousID, previousHash string
		err = tx.QueryRowContext(ctx, "SELECT tunnel_id,fingerprint FROM tunnel_requests WHERE owner_user_id=? AND request_id=?", owner, in.RequestID).Scan(&previousID, &previousHash)
		if err == nil {
			if previousHash != fingerprint {
				return t, domain.ErrConflict
			}
			current, err := scanTunnel(tx.QueryRowContext(ctx, "SELECT "+tunnelColumns+" FROM tunnels WHERE owner_user_id=? AND id=?", owner, previousID))
			if errors.Is(err, domain.ErrNotFound) {
				return t, domain.ErrDraftRetired
			}
			return current, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return t, err
		}
	}
	var status string
	var devicePrivate bool
	if err = tx.QueryRowContext(ctx, `SELECT status,private FROM devices WHERE id=? AND owner_user_id=? AND status!='revoked'`, in.DeviceID, owner).Scan(&status, &devicePrivate); err != nil {
		return t, resourceError(err)
	}
	// 在创建事务内继承整台设备的私密限制。
	t.Private = devicePrivate || in.Private
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tunnels WHERE owner_user_id=?`, owner).Scan(&count); err != nil {
		return t, err
	}
	if count >= policy.TunnelLimit {
		return t, domain.ErrQuota
	}
	if t.Private {
		t.PublicEndpoint = ""
	} else {
		if t.Protocol == "http" && endpoint == "" {
			return t, domain.ErrInvalid
		}
		if in.Protocol == "tcp" && in.PublicPort == 0 {
			in.PublicPort, err = freePublicPort(ctx, tx, policy)
			if err != nil {
				return t, err
			}
			t.PublicEndpoint = net.JoinHostPort(policy.PublicHost, strconv.Itoa(in.PublicPort))
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO tunnels(id,owner_user_id,device_id,name,protocol,target,public_endpoint,enabled,version,state,created_at,private) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, t.ID, owner, t.DeviceID, t.Name, t.Protocol, t.Target, t.PublicEndpoint, t.Enabled, t.Version, t.State, t.CreatedAt, t.Private); err != nil {
		return t, err
	}
	if !t.Private {
		if err = reserveBinding(ctx, tx, t, in.PublicPort); err != nil {
			return t, err
		}
	}
	if in.RequestID != "" {
		if _, err = tx.ExecContext(ctx, "INSERT INTO tunnel_requests(owner_user_id,request_id,tunnel_id,fingerprint) VALUES(?,?,?,?)", owner, in.RequestID, t.ID, fingerprint); err != nil {
			return t, err
		}
	}
	if err = revision(ctx, tx, owner, "tunnel.create", t); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

// UpdateTunnel 在事务内比较版本，失效页面不能覆盖他人刚保存的配置。
func (s *Store) UpdateTunnel(ctx context.Context, owner, id string, in domain.TunnelUpdate, deviceToken ...string) (domain.Tunnel, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Tunnel{}, err
	}
	defer tx.Rollback()
	if err = checkDeviceMutation(ctx, tx, owner, "", id, deviceToken); err != nil {
		return domain.Tunnel{}, err
	}
	t, err := scanTunnel(tx.QueryRowContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE id=? AND owner_user_id=?`, id, owner))
	if err != nil {
		return t, err
	}
	if t.Version != in.Version {
		return t, domain.ErrConflict
	}
	if t.State == "device_revoked" {
		return t, domain.ErrConflict
	}
	t.Name, t.Target, t.Enabled = in.Name, in.Target, in.Enabled
	t.Version++
	t.State = "pending_engine"
	t.LastError = ""
	if _, err = tx.ExecContext(ctx, `UPDATE tunnels SET name=?,target=?,enabled=?,version=?,state=?,last_error='' WHERE id=? AND owner_user_id=?`, t.Name, t.Target, t.Enabled, t.Version, t.State, id, owner); err != nil {
		return t, err
	}
	if err = revision(ctx, tx, owner, "tunnel.update", t); err != nil {
		return t, err
	}
	return t, tx.Commit()
}

// Revisions 在查询快照前先验证隧道归属，不能通过历史接口绕过隔离。
func (s *Store) Revisions(ctx context.Context, owner, id string) ([]domain.Revision, error) {
	if _, err := s.Tunnel(ctx, owner, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT version,snapshot,created_at FROM config_revisions WHERE tunnel_id=? AND owner_user_id=? ORDER BY version DESC LIMIT 100`, id, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.Revision{}
	for rows.Next() {
		var r domain.Revision
		var snapshot string
		if err = rows.Scan(&r.Version, &snapshot, &r.CreatedAt); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(snapshot), &r.Snapshot); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// RevokeDevice 同时撤销所有本设备凭据并将关联隧道变更纳入版本与事件事务。
// 用例层在提交后断开 V2 引擎连接；旧版 oryumo-client 的连接不由此独立模块管理。
func (s *Store) RevokeDevice(ctx context.Context, owner, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	if err = tx.QueryRowContext(ctx, `SELECT status FROM devices WHERE id=? AND owner_user_id=?`, id, owner).Scan(&status); err != nil {
		return resourceError(err)
	}
	if status == "revoked" {
		return nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE devices SET status='revoked',connection_paused=0 WHERE id=? AND owner_user_id=?`, id, owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM enrollment_codes WHERE device_id=? AND owner_user_id=?`, id, owner); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_credentials WHERE device_id=? AND owner_user_id=?`, id, owner); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE device_id=? AND owner_user_id=?`, id, owner)
	if err != nil {
		return err
	}
	list := []domain.Tunnel{}
	for rows.Next() {
		t, scanErr := scanTunnel(rows)
		if scanErr != nil {
			rows.Close()
			return scanErr
		}
		list = append(list, t)
	}
	rowErr := rows.Err()
	rows.Close()
	if rowErr != nil {
		return rowErr
	}
	for _, t := range list {
		t.Version++
		t.Enabled = false
		t.State = "device_revoked"
		if _, err = tx.ExecContext(ctx, `UPDATE tunnels SET enabled=0,state=?,version=? WHERE id=? AND owner_user_id=?`, t.State, t.Version, t.ID, owner); err != nil {
			return err
		}
		if err = revision(ctx, tx, owner, "tunnel.device_revoke", t); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, owner, "device.revoke", id); err != nil {
		return err
	}
	return tx.Commit()
}
