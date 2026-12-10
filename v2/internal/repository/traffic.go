package repository

import (
	"context"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// ByteCount 以访问者视角表示流向，所有合计都保持整数字节精度。
type ByteCount struct {
	Upload   int64 `json:"upload"`
	Download int64 `json:"download"`
}

// TrafficItem 保留隧道标识，便于区分同名服务；删除资源也不会抹去实际发生的流量。
type TrafficItem struct {
	ByteCount
	ID       string `json:"id"`
	Name     string `json:"name"`
	DeviceID string `json:"device_id"`
	Device   string `json:"device"`
}

// TrafficReport 包含本账号北京时间今日、累计流量以及按隧道排列的明细。
type TrafficReport struct {
	Day   string        `json:"day"`
	Today ByteCount     `json:"today"`
	Total ByteCount     `json:"total"`
	Items []TrafficItem `json:"items"`
}
type trafficKey struct{ owner, device, tunnel, day string }

var chinaTime = time.FixedZone("UTC+8", 8*3600)

// RecordTraffic 不在转发路径写数据库；按实际收发发生的日期归集长连接流量。
func (s *Store) RecordTraffic(t domain.Tunnel, up, down int) {
	if t.TrafficOwner == "" {
		return
	}
	k := trafficKey{t.TrafficOwner, t.DeviceID, t.ID, time.Now().In(chinaTime).Format(time.DateOnly)}
	s.trafficMu.Lock()
	defer s.trafficMu.Unlock()
	if s.pendingTraffic == nil {
		s.pendingTraffic = make(map[trafficKey]ByteCount)
	}
	b := s.pendingTraffic[k]
	b.Upload += int64(up)
	b.Download += int64(down)
	s.pendingTraffic[k] = b
}

// FlushTraffic 串行提交增量；失败则合并回待写队列，下次刷新继续处理。
func (s *Store) FlushTraffic(ctx context.Context) (err error) {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.trafficMu.Lock()
	batch := s.pendingTraffic
	s.pendingTraffic = nil
	s.trafficMu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	defer func() {
		if err == nil {
			return
		}
		s.trafficMu.Lock()
		defer s.trafficMu.Unlock()
		if s.pendingTraffic == nil {
			s.pendingTraffic = batch
			return
		}
		for k, v := range batch {
			b := s.pendingTraffic[k]
			b.Upload += v.Upload
			b.Download += v.Download
			s.pendingTraffic[k] = b
		}
	}()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, v := range batch {
		_, err = tx.ExecContext(ctx, `INSERT INTO traffic_daily(owner_id,day,device_id,tunnel_id,upload,download) VALUES(?,?,?,?,?,?)
		ON CONFLICT(owner_id,day,tunnel_id) DO UPDATE SET upload=upload+excluded.upload,download=download+excluded.download`, k.owner, k.day, k.device, k.tunnel, v.Upload, v.Download)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Traffic 使用一次分组查询读取一致的按隧道数据，再汇总账号总量。
func (s *Store) Traffic(ctx context.Context, owner string) (TrafficReport, error) {
	r := TrafficReport{Day: time.Now().In(chinaTime).Format(time.DateOnly), Items: []TrafficItem{}}
	if err := s.FlushTraffic(ctx); err != nil {
		return r, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT x.tunnel_id,COALESCE(t.name,'已删除的隧道'),x.device_id,COALESCE(d.name,'已删除的设备'),
	SUM(x.upload),SUM(x.download),SUM(CASE WHEN day=? THEN x.upload ELSE 0 END),SUM(CASE WHEN day=? THEN x.download ELSE 0 END)
	FROM traffic_daily x LEFT JOIN tunnels t ON t.id=x.tunnel_id AND t.owner_user_id=x.owner_id LEFT JOIN devices d ON d.id=x.device_id AND d.owner_user_id=x.owner_id
	WHERE x.owner_id=? GROUP BY x.tunnel_id,x.device_id ORDER BY SUM(x.upload)+SUM(x.download) DESC,x.tunnel_id`, r.Day, r.Day, owner)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var item TrafficItem
		var today ByteCount
		if err = rows.Scan(&item.ID, &item.Name, &item.DeviceID, &item.Device, &item.Upload, &item.Download, &today.Upload, &today.Download); err != nil {
			return r, err
		}
		r.Total.Upload += item.Upload
		r.Total.Download += item.Download
		r.Today.Upload += today.Upload
		r.Today.Download += today.Download
		r.Items = append(r.Items, item)
	}
	return r, rows.Err()
}
