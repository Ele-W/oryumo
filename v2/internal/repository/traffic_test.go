package repository

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestTrafficHistory 在重开数据库后区分昨日与今日，检查已删除资源的历史和失败重试。
func TestTrafficHistory(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "usage.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := s.CreateUser(ctx, "tester", "Isolated-test-password1")
	if err != nil {
		t.Fatal(err)
	}
	tun := domain.Tunnel{ID: "removed-tunnel", DeviceID: "removed-device", TrafficOwner: owner.ID}
	s.RecordTraffic(tun, 9, 12)
	// 中断写事务后再次提交，字节既不能丢失也不能重复计数。
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err = s.FlushTraffic(stopped); err == nil {
		t.Fatal("已取消的写入应该失败")
	}
	yesterday := time.Now().In(chinaTime).AddDate(0, 0, -1).Format(time.DateOnly)
	if _, err = s.db.Exec("INSERT INTO traffic_daily VALUES(?,?,?,?,?,?)", owner.ID, yesterday, tun.DeviceID, tun.ID, 81, 108); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	report, err := s.Traffic(ctx, owner.ID)
	if err != nil || report.Today != (ByteCount{9, 12}) || report.Total != (ByteCount{90, 120}) || len(report.Items) != 1 || report.Items[0].Name != "已删除的隧道" {
		t.Fatal("历史流量不正确", report, err)
	}
}
