//go:build windows

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ele-W/oryumo/v2/internal/domain"
)

// TestPublishFailureReturnsSavedDraft 验证发布失败仍保留输入，并返回可继续编辑重试的新版本。
func TestPublishFailureReturnsSavedDraft(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "OryumoConnect-publish-retry")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	a := New(dir, nil)
	body, _ := json.Marshal(localDraft{TunnelInput: domain.TunnelInput{Name: "初始草稿", Protocol: "tcp", Target: "127.0.0.1:3389", Enabled: true}})
	if err := a.saveDraft(bridgeRequest{Method: "POST", Body: body}); err != nil {
		t.Fatal(err)
	}
	db, err := a.draftStore(false)
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := readDrafts(db)
	db.Close()
	if err != nil || len(drafts) != 1 {
		t.Fatal("未保存草稿", err)
	}
	draft := drafts[0]
	draft.Name = "已编辑的配置"
	payload, _ := json.Marshal(draft)
	result := a.publishDraftResult(draft.RequestID, payload)
	if result.Published || result.Draft == nil || result.Draft.Version != 2 || result.Draft.Name != draft.Name || !strings.Contains(result.Message, "设备身份") {
		t.Fatal("发布失败没有保留当前编辑及版本", result.Message)
	}
	// 用失败回执中的新版本继续修改，不得因为上次保存成功而永久陷入版本冲突。
	next := *result.Draft
	next.Name = "再次编辑后重试"
	payload, _ = json.Marshal(next)
	retried := a.publishDraftResult(next.RequestID, payload)
	if retried.Draft == nil || retried.Draft.Version != 3 || retried.Draft.Name != next.Name || strings.Contains(retried.Message, "草稿已变更") {
		t.Fatal("失败后的重试仍持有旧版本", retried.Message)
	}
}
