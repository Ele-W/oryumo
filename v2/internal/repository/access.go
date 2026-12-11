package repository

import (
	"context"
	"database/sql"
	"net"
	"net/netip"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// AccessDevices 仅供管理员授权页面读取，不包含设备令牌、登记码和内网目标。
func (s *Store) AccessDevices(ctx context.Context) ([]domain.AccessDevice, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,d.name,d.platform,d.status,d.private,d.connection_paused,d.created_at,u.id,u.username,u.active,d.access_version FROM devices d JOIN users u ON u.id=d.owner_user_id ORDER BY u.username,d.name,d.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.AccessDevice{}
	for rows.Next() {
		var d domain.AccessDevice
		if err = rows.Scan(&d.ID, &d.Name, &d.Platform, &d.Status, &d.Private, &d.ConnectionPaused, &d.CreatedAt, &d.OwnerID, &d.OwnerName, &d.OwnerActive, &d.Access.Version); err != nil {
			return nil, err
		}
		d.Access.Rules = []domain.AccessRule{}
		items = append(items, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// 单连接数据库先关闭设备游标，再批量读取规则，不能在游标内执行嵌套查询。
	index := map[string]int{}
	for i, d := range items {
		index[d.ID] = i
	}
	rules, err := s.db.QueryContext(ctx, `SELECT device_id,kind,value FROM device_access_rules ORDER BY device_id,kind,value`)
	if err != nil {
		return nil, err
	}
	defer rules.Close()
	for rules.Next() {
		var id string
		var r domain.AccessRule
		if err = rules.Scan(&id, &r.Kind, &r.Value); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			items[i].Access.Rules = append(items[i].Access.Rules, r)
		}
	}
	return items, rules.Err()
}

// DeviceAccess 不把不存在设备与未配置规则混为一谈。
func (s *Store) DeviceAccess(ctx context.Context, id string) (domain.DeviceAccess, error) {
	a := domain.DeviceAccess{Rules: []domain.AccessRule{}}
	if err := s.db.QueryRowContext(ctx, `SELECT access_version FROM devices WHERE id=?`, id).Scan(&a.Version); err != nil {
		return a, resourceError(err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind,value FROM device_access_rules WHERE device_id=? ORDER BY kind,value`, id)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var r domain.AccessRule
		if err = rows.Scan(&r.Kind, &r.Value); err != nil {
			return a, err
		}
		a.Rules = append(a.Rules, r)
	}
	return a, rows.Err()
}

// accessPrefix 规范化单个 IPv4、IPv6 或 CIDR；禁止主机名、端口及含糊的地址表示。
func accessPrefix(value string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(value); err == nil && a.Zone() == "" {
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(value)
	if err != nil || p.Addr().Zone() != "" || p.Addr().Is4In6() {
		return netip.Prefix{}, domain.ErrInvalid
	}
	return p.Masked(), nil
}

// SetDeviceAccess 在一个事务校验全部主体并替换规则。更新版本及关闭旧路由与调和快照互斥，撤权响应前断开旧连接。
func (s *Store) SetDeviceAccess(ctx context.Context, admin, id string, in domain.DeviceAccess, stop func(string)) error {
	if len(in.Rules) > 256 {
		return domain.ErrInvalid
	}
	s.runtimeGate.Lock()
	defer s.runtimeGate.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int64
	if err = tx.QueryRowContext(ctx, `SELECT access_version FROM devices WHERE id=?`, id).Scan(&version); err != nil {
		return resourceError(err)
	}
	if in.Version != version {
		return domain.ErrConflict
	}
	seen := map[domain.AccessRule]bool{}
	for i := range in.Rules {
		r := &in.Rules[i]
		switch r.Kind {
		case "account", "device":
			var exists bool
			query := `SELECT EXISTS(SELECT 1 FROM users WHERE id=? AND active=1)`
			if r.Kind == "device" {
				query = `SELECT EXISTS(SELECT 1 FROM devices d JOIN users u ON u.id=d.owner_user_id WHERE d.id=? AND d.status='registered' AND u.active=1)`
			}
			if err = tx.QueryRowContext(ctx, query, r.Value).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return domain.ErrInvalid
			}
		case "ip":
			p, e := accessPrefix(strings.TrimSpace(r.Value))
			if e != nil {
				return e
			}
			r.Value = p.String()
		default:
			return domain.ErrInvalid
		}
		if seen[*r] {
			return domain.ErrInvalid
		}
		seen[*r] = true
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM device_access_rules WHERE device_id=?`, id); err != nil {
		return err
	}
	for _, r := range in.Rules {
		if _, err = tx.ExecContext(ctx, `INSERT INTO device_access_rules(device_id,kind,value) VALUES(?,?,?)`, id, r.Kind, r.Value); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE devices SET access_version=access_version+1 WHERE id=?`, id); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+tunnelColumns+`,owner_user_id FROM tunnels WHERE device_id=? AND private=0`, id)
	if err != nil {
		return err
	}
	var tunnels []domain.Tunnel
	var owners []string
	for rows.Next() {
		var owner string
		t, e := scanTunnel(rows, &owner)
		if e != nil {
			rows.Close()
			return e
		}
		tunnels = append(tunnels, t)
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for i, t := range tunnels {
		t.Version++
		if t.State != "device_revoked" {
			t.State = "pending_engine"
		}
		if _, err = tx.ExecContext(ctx, `UPDATE tunnels SET version=?,state=?,last_error='' WHERE id=?`, t.Version, t.State, t.ID); err != nil {
			return err
		}
		t.LastError = ""
		if err = revision(ctx, tx, owners[i], "device.access", t); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, admin, "device.access", id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.generation++
	for _, t := range tunnels {
		if stop != nil {
			stop(t.ID)
		}
	}
	return nil
}

// CanAccess 检查资源归属与额外白名单。私密资源只接受所属账号或本设备，规则不能绕过整机私密。
func (s *Store) CanAccess(ctx context.Context, t domain.Tunnel, a domain.AccessActor) (bool, error) {
	var owner string
	var private bool
	err := s.db.QueryRowContext(ctx, `SELECT d.owner_user_id,d.private OR t.private FROM devices d JOIN users u ON u.id=d.owner_user_id JOIN tunnels t ON t.device_id=d.id WHERE t.id=? AND d.id=? AND d.status='registered' AND d.connection_paused=0 AND u.active=1`, t.ID, t.DeviceID).Scan(&owner, &private)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return s.deviceAllowed(ctx, t.DeviceID, owner, private, a)
}

// deviceAllowed 共用设备列表和隧道访问的授权规则；没有隧道的设备仍可按白名单展示。
func (s *Store) deviceAllowed(ctx context.Context, id, owner string, private bool, a domain.AccessActor) (bool, error) {
	if (a.AccountID != "" && a.AccountID == owner) || (a.DeviceID != "" && a.DeviceID == id) {
		return true, nil
	}
	if private {
		return false, nil
	}
	rules, err := s.DeviceAccess(ctx, id)
	if err != nil {
		return false, err
	}
	ip, _ := netip.ParseAddr(a.IP)
	ip = ip.Unmap()
	for _, r := range rules.Rules {
		if (r.Kind == "account" && a.AccountID != "" && r.Value == a.AccountID) || (r.Kind == "device" && a.DeviceID != "" && r.Value == a.DeviceID) {
			return true, nil
		}
		if r.Kind == "ip" && ip.IsValid() {
			p, e := accessPrefix(r.Value)
			if e == nil && p.Contains(ip) {
				return true, nil
			}
		}
	}
	return false, nil
}

// AccessTunnel 根据真实访问者读取单条资源，拒绝时与未知 ID 返回相同错误。
func (s *Store) AccessTunnel(ctx context.Context, a domain.AccessActor, id string) (domain.Tunnel, error) {
	t, err := scanTunnel(s.db.QueryRowContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	allowed, err := s.CanAccess(ctx, t, a)
	if err != nil {
		return domain.Tunnel{}, err
	}
	if !allowed {
		return domain.Tunnel{}, domain.ErrNotFound
	}
	return t, nil
}

// AuthorizePublic 只使用底层连接的来源地址；公网直连不接受伪造的账号、设备或代理头。
func (s *Store) AuthorizePublic(ctx context.Context, t domain.Tunnel, remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	allowed, err := s.CanAccess(ctx, t, domain.AccessActor{IP: host})
	return err == nil && allowed && !t.Private
}

// SharedCatalog 先在服务端筛选，再脱敏授权使用者的内网目标；不会将未授权列表发给客户端过滤。
func (s *Store) SharedCatalog(ctx context.Context, a domain.AccessActor) (domain.SharedCatalog, error) {
	result := domain.SharedCatalog{Devices: []domain.Device{}, Items: []domain.Tunnel{}}
	rows, err := s.db.QueryContext(ctx, `SELECT `+tunnelColumns+` FROM tunnels ORDER BY created_at,id`)
	if err != nil {
		return result, err
	}
	var all []domain.Tunnel
	for rows.Next() {
		t, e := scanTunnel(rows)
		if e != nil {
			rows.Close()
			return result, e
		}
		all = append(all, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, t := range all {
		allowed, e := s.CanAccess(ctx, t, a)
		if e != nil {
			return result, e
		}
		if !allowed {
			continue
		}
		var d domain.Device
		var owner string
		if e = s.db.QueryRowContext(ctx, `SELECT id,name,platform,status,private,connection_paused,created_at,owner_user_id FROM devices WHERE id=?`, t.DeviceID).Scan(&d.ID, &d.Name, &d.Platform, &d.Status, &d.Private, &d.ConnectionPaused, &d.CreatedAt, &owner); e != nil {
			return result, e
		}
		t.Shared = a.AccountID != owner && a.DeviceID != t.DeviceID
		d.Shared = t.Shared
		_, port, _ := net.SplitHostPort(t.Target)
		t.ServiceKind = "TCP"
		switch {
		case t.Protocol == "http":
			t.ServiceKind = "WEB"
		case port == "3389":
			t.ServiceKind = "RDP"
		case port == "22":
			t.ServiceKind = "SSH"
		case port == "80" || port == "8080" || port == "3000" || port == "5173":
			t.ServiceKind = "WEB"
		}
		if t.Shared {
			t.Target = ""
			t.LastError = ""
		}
		result.Items = append(result.Items, t)
		if !seen[d.ID] {
			seen[d.ID] = true
			result.Devices = append(result.Devices, d)
		}
	}
	// 授权设备尚无隧道时也返回设备资料，不让列表权限依赖是否已创建服务。
	devices, err := s.AccessDevices(ctx)
	if err != nil {
		return result, err
	}
	for _, item := range devices {
		if seen[item.ID] || item.Status != "registered" || item.ConnectionPaused {
			continue
		}
		var active bool
		if err = s.db.QueryRowContext(ctx, `SELECT active FROM users WHERE id=?`, item.OwnerID).Scan(&active); err != nil {
			return result, err
		}
		if !active {
			continue
		}
		allowed, e := s.deviceAllowed(ctx, item.ID, item.OwnerID, item.Private, a)
		if e != nil {
			return result, e
		}
		if !allowed {
			continue
		}
		d := item.Device
		d.Shared = a.AccountID != item.OwnerID && a.DeviceID != item.ID
		result.Devices = append(result.Devices, d)
	}
	return result, nil
}
