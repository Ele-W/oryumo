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
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed migration_v2.sql
var migrationV2 string

// Store 管理账户数据，以及资源删除与运行快照之间的顺序。
type Store struct {
	db *sql.DB
	// 删除与已读取的调和快照互斥，防止旧快照在释放端口后重新建立监听。
	runtimeGate sync.RWMutex
	generation  uint64
	// 流量累加与数据库写入分用两把锁，转发时只执行内存加法。
	trafficMu      sync.Mutex
	flushMu        sync.Mutex
	pendingTraffic map[trafficKey]ByteCount
}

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
	if version > 9 {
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
	if version < 3 {
		// 已有设备默认允许连接，字段与版本号必须在同一事务中生效。
		tx, err := db.Begin()
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err = tx.Exec(`ALTER TABLE devices ADD COLUMN connection_paused INTEGER NOT NULL DEFAULT 0 CHECK(connection_paused IN (0,1)); PRAGMA user_version=3;`); err != nil {
			tx.Rollback()
			db.Close()
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 4 {
		// 收藏迁移与版本号一并提交，保留已有设备、隧道及端口预留。
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(`CREATE TABLE tunnel_favorites (owner_user_id TEXT NOT NULL, tunnel_id TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN (0,1)), PRIMARY KEY(owner_user_id,tunnel_id), FOREIGN KEY(tunnel_id,owner_user_id) REFERENCES tunnels(id,owner_user_id) ON DELETE CASCADE);
            -- 由账户和请求标识确定唯一次创建，隧道退役后保留回执以防离线草稿重放。
            CREATE TABLE tunnel_requests(owner_user_id TEXT NOT NULL REFERENCES users(id), request_id TEXT NOT NULL, tunnel_id TEXT NOT NULL, fingerprint TEXT NOT NULL, PRIMARY KEY(owner_user_id,request_id));
            PRAGMA user_version=4;`)
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 5 {
		// 保留旧入口策略，登录会话的展示标识与认证材料完全独立。
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(`ALTER TABLE devices ADD COLUMN private INTEGER NOT NULL DEFAULT 0 CHECK(private IN (0,1));
				ALTER TABLE tunnels ADD COLUMN private INTEGER NOT NULL DEFAULT 0 CHECK(private IN (0,1));
				ALTER TABLE sessions ADD COLUMN session_id TEXT;
				ALTER TABLE sessions ADD COLUMN client_name TEXT NOT NULL DEFAULT '';
				UPDATE sessions SET session_id=lower(hex(randomblob(16)));
				CREATE UNIQUE INDEX sessions_public_id ON sessions(session_id);
				PRAGMA user_version=5;`)
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 6 {
		// 所有旧账户默认保留普通权限。平台管理员必须由服务器操作员显式指定。
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(`ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'client' CHECK(role IN ('client','admin'));
				ALTER TABLE users ADD COLUMN must_change INTEGER NOT NULL DEFAULT 0 CHECK(must_change IN (0,1));
				PRAGMA user_version=6;`)
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 7 {
		// 按账号、隧道和自然日保留累计值；设备或隧道删除后历史用量仍可查询。
		tx, err := db.Begin()
		if err == nil {
			_, err = tx.Exec(`ALTER TABLE sessions ADD COLUMN display_name TEXT NOT NULL DEFAULT ''; CREATE TABLE traffic_daily(owner_id TEXT NOT NULL REFERENCES users(id),day TEXT NOT NULL,device_id TEXT NOT NULL,tunnel_id TEXT NOT NULL,upload INTEGER NOT NULL,download INTEGER NOT NULL,PRIMARY KEY(owner_id,day,tunnel_id)); PRAGMA user_version=7;`)
			if err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 8 {
		// 清除旧策略留下的首次改密标记，保留密码摘要、角色、停用状态及已有会话。
		tx, err := db.Begin()
		if err == nil {
			if _, err = tx.Exec(`UPDATE users SET must_change=0 WHERE must_change=1; PRAGMA user_version=8;`); err == nil {
				err = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version < 9 {
		// 白名单默认不授予额外权限，旧的公开入口升级后同样执行身份或来源地址检查。
		tx, migrationErr := db.Begin()
		if migrationErr == nil {
			_, migrationErr = tx.Exec(`ALTER TABLE devices ADD COLUMN access_version INTEGER NOT NULL DEFAULT 1;
		CREATE TABLE device_access_rules(device_id TEXT NOT NULL REFERENCES devices(id) ON DELETE CASCADE,kind TEXT NOT NULL CHECK(kind IN ('account','device','ip')),value TEXT NOT NULL,PRIMARY KEY(device_id,kind,value));
		PRAGMA user_version=9;`)
			if migrationErr == nil {
				migrationErr = tx.Commit()
			} else {
				tx.Rollback()
			}
		}
		if migrationErr != nil {
			db.Close()
			return nil, migrationErr
		}
	}
	return s, nil
}

// Close 释放连接；调用者必须先等待 HTTP 请求结束。
func (s *Store) Close() error { return errors.Join(s.FlushTraffic(context.Background()), s.db.Close()) }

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
	hash, err := auth.HashPassword(password)
	if err != nil {
		return domain.User{}, err
	}
	id, err := auth.Secret()
	if err != nil {
		return domain.User{}, err
	}
	u := domain.User{ID: id, Username: username, Role: "client"}
	_, err = s.db.ExecContext(ctx, `INSERT INTO users(id,username,password_hash,created_at) VALUES(?,?,?,?)`, id, username, hash, time.Now().Unix())
	return u, constraint(err)
}

// PasswordRecord 仅供登录用例使用；调用失败时登录层仍执行一次密码比对。
func (s *Store) PasswordRecord(ctx context.Context, username string) (domain.User, []byte, error) {
	var u domain.User
	var hash []byte
	err := s.db.QueryRowContext(ctx, `SELECT id,username,role,must_change,password_hash FROM users WHERE username=? AND active=1`, username).Scan(&u.ID, &u.Username, &u.Role, &u.MustChange, &hash)
	return u, hash, err
}

// CreateSession 清除过期会话后写入新摘要，原始令牌只返回调用者。
func (s *Store) CreateSession(ctx context.Context, owner, token, csrf string, expires int64, clientName string, verifiedHash []byte, displayName string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at<=?`, time.Now().Unix()); err != nil {
		return err
	}
	// 条件写入防止账户在密码验证后被停用仍获得新会话。
	// 保证并发重置密码时，刚通过旧密码比对的登录无法再创建新会话。
	// 私密访问标记与界面展示名分开保存，避免通过明文管理入口取得私密访问资格。
	r, err := tx.ExecContext(ctx, `INSERT INTO sessions(token_hash,csrf_hash,owner_user_id,expires_at,session_id,client_name,display_name) SELECT ?,?,?,?,lower(hex(randomblob(16))),?,? WHERE EXISTS(SELECT 1 FROM users WHERE id=? AND active=1 AND password_hash=?)`, auth.Digest(token), auth.Digest(csrf), owner, expires, clientName, displayName, owner, verifiedHash)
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
	err := s.db.QueryRowContext(ctx, `SELECT u.id,u.username,u.role,u.must_change,s.csrf_hash FROM sessions s JOIN users u ON u.id=s.owner_user_id WHERE s.token_hash=? AND s.expires_at>? AND u.active=1`, auth.Digest(token), time.Now().Unix()).Scan(&u.ID, &u.Username, &u.Role, &u.MustChange, &csrfHash)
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,platform,status,created_at,connection_paused,private FROM devices WHERE owner_user_id=? ORDER BY created_at DESC,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []domain.Device{}
	for rows.Next() {
		var d domain.Device
		if err := rows.Scan(&d.ID, &d.Name, &d.Platform, &d.Status, &d.CreatedAt, &d.ConnectionPaused, &d.Private); err != nil {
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

// RenewEnrollment 在同一事务签发新登记码并清除旧身份，设备、暂停设置及隧道归属继续保留。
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
	if status == "revoked" {
		return "", domain.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_credentials WHERE device_id=? AND owner_user_id=?`, id, owner); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE devices SET status='pending' WHERE id=? AND owner_user_id=?`, id, owner); err != nil {
		return "", err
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

// SetDevicePaused 只修改设备的连接许可，重复请求不会翻转状态或重复记入活动记录。
func (s *Store) SetDevicePaused(ctx context.Context, owner, id string, paused bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	var previous bool
	if err = tx.QueryRowContext(ctx, `SELECT status,connection_paused FROM devices WHERE id=? AND owner_user_id=?`, id, owner).Scan(&status, &previous); err != nil {
		return resourceError(err)
	}
	if status == "revoked" {
		return domain.ErrConflict
	}
	if previous == paused {
		return nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE devices SET connection_paused=? WHERE id=? AND owner_user_id=?`, paused, id, owner); err != nil {
		return err
	}
	action := "device.resume"
	if paused {
		action = "device.pause"
	}
	if err = audit(ctx, tx, owner, action, id); err != nil {
		return err
	}
	return tx.Commit()
}

// DeviceIdentity 区分暂停和无效凭据，供管理接口拒绝访问、引擎判断是否允许后续重连。
func (s *Store) DeviceIdentity(ctx context.Context, token string) (string, error) {
	var id string
	var paused bool
	// 已登记设备所属账号被停用时按临时暂停处理。握手仍拒绝接入，旧 Agent 会等待恢复。
	err := s.db.QueryRowContext(ctx, `SELECT d.id,(d.connection_paused=1 OR u.active=0) FROM device_credentials c JOIN devices d ON d.id=c.device_id JOIN users u ON u.id=c.owner_user_id WHERE c.token_hash=? AND d.status='registered'`, auth.Digest(token)).Scan(&id, &paused)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrUnauthorized
	}
	if err == nil && paused {
		return "", domain.ErrDevicePaused
	}
	return id, err
}

// DeleteDevice 在同一事务删除本账户设备及其隧道依赖，保留独立审计记录。
// 子表按外键依赖顺序删除，端口和域名预留随隧道的外键级联释放。
func (s *Store) DeleteDevice(ctx context.Context, owner, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const ownedTunnels = `SELECT id FROM tunnels WHERE owner_user_id=? AND device_id=?`
	for _, statement := range []string{
		`DELETE FROM outbox_events WHERE tunnel_id IN (` + ownedTunnels + `)`,
		`DELETE FROM config_revisions WHERE tunnel_id IN (` + ownedTunnels + `)`,
		`DELETE FROM tunnels WHERE owner_user_id=? AND device_id=?`,
		`DELETE FROM device_credentials WHERE owner_user_id=? AND device_id=?`,
		`DELETE FROM enrollment_codes WHERE owner_user_id=? AND device_id=?`,
	} {
		if _, err := tx.ExecContext(ctx, statement, owner, id); err != nil {
			return err
		}
	}
	// 没有匹配行时返回统一的未找到；之前的所有语句都在同一事务中回滚。
	var deletedID string
	if err := tx.QueryRowContext(ctx, `DELETE FROM devices WHERE owner_user_id=? AND id=? RETURNING id`, owner, id).Scan(&deletedID); err != nil {
		return resourceError(err)
	}
	if err := audit(ctx, tx, owner, "device.delete", deletedID); err != nil {
		return err
	}
	return tx.Commit()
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
