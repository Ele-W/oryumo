package desktop

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ele-W/oryumo/v2/internal/auth"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
	_ "modernc.org/sqlite"
)

// localDraft 保存用户输入与版本，来源只用于本机匹配。公网地址必须以服务端回执为准。
type localDraft struct {
	domain.TunnelInput
	Source  string `json:"source"`
	Version int    `json:"version"`
	Locked  bool   `json:"locked"`
	Problem string `json:"problem"`
	origin  string
}

// draftPublication 同时返回发布结果与仍保留的最新草稿版本，失败重试不会持有过期编辑版本。
type draftPublication struct {
	Published bool        `json:"published"`
	Message   string      `json:"message,omitempty"`
	Draft     *localDraft `json:"draft,omitempty"`
}

// publishDraftResult 在失败时回读已保存的草稿，窗口保留用户输入并更新乐观锁版本。
func (a *App) publishDraftResult(id string, edits json.RawMessage) draftPublication {
	err := a.publishDraft(id, edits)
	if err == nil {
		return draftPublication{Published: true}
	}
	result := draftPublication{Message: err.Error()}
	db, readErr := a.draftStore(false)
	if readErr != nil || db == nil {
		return result
	}
	defer db.Close()
	drafts, readErr := readDrafts(db)
	if readErr != nil {
		return result
	}
	for _, d := range drafts {
		if d.RequestID == id {
			d.Problem = result.Message
			result.Draft = &d
			break
		}
	}
	return result
}

// draftStore 为各窗口共用同一个本机数据库。仅读取且从未建草稿时跳过建库。
func (a *App) draftStore(create bool) (*sql.DB, error) {
	path := filepath.Join(a.dir, "personal-drafts.db")
	if !create {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA busy_timeout=5000; CREATE TABLE IF NOT EXISTS drafts (id TEXT PRIMARY KEY, source TEXT NOT NULL, origin TEXT NOT NULL, device TEXT NOT NULL, body TEXT NOT NULL, version INTEGER NOT NULL, sending INTEGER NOT NULL DEFAULT 0);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// draftBinding 从真实绑定决定目标来源。只有从未接入的本机允许暂不指定目标。
func (a *App) draftBinding(source string) (string, string, error) {
	dir := a.dir
	if source != "" {
		var err error
		dir, err = a.serverDirectory(source)
		if err != nil {
			return "", "", err
		}
	}
	if err := localagent.BindingStatus(dir); err != nil {
		if source == "" && os.IsNotExist(err) {
			return "", "", nil
		}
		return "", "", err
	}
	return localagent.BindingIdentity(dir)
}

// saveDraft 在本地以版本条件写入；已发送而回执未知的草稿会保持只读，直至重试获得确定结果。
func (a *App) saveDraft(req bridgeRequest) error {
	var d localDraft
	if json.Unmarshal(req.Body, &d) != nil {
		return errors.New("本机草稿格式有误")
	}
	d.Name = strings.TrimSpace(d.Name)
	d.Target = strings.TrimSpace(d.Target)
	host, p, err := net.SplitHostPort(d.Target)
	port, numErr := strconv.Atoi(p)
	if req.Method != "DELETE" && (d.Name == "" || utf8.RuneCountInString(d.Name) > 80 || err != nil || host == "" || numErr != nil || port < 1 || port > 65535 || (d.Protocol != "tcp" && d.Protocol != "http") || d.PublicPort < 0 || d.PublicPort > 65535 || (!d.Private && d.Protocol == "http" && d.Subdomain == "")) {
		return errors.New("请检查草稿名称、协议、目标地址与入口")
	}
	db, err := a.draftStore(true)
	if err != nil {
		return err
	}
	defer db.Close()
	if req.Method == "POST" {
		origin, device, err := a.draftBinding(d.Source)
		if err != nil {
			return err
		}
		if d.DeviceID != device {
			return errors.New("本机设备绑定已改变，请刷新后重试")
		}
		d.RequestID, err = auth.Secret()
		if err != nil {
			return err
		}
		body, err := json.Marshal(d.TunnelInput)
		if err != nil {
			return err
		}
		_, err = db.Exec("INSERT INTO drafts(id,source,origin,device,body,version) VALUES(?,?,?,?,?,1)", d.RequestID, d.Source, origin, device, string(body))
		return err
	}
	// 草稿来源和服务端设备一经确定不允许由后续表单改写。
	var stored string
	if err = db.QueryRow("SELECT body FROM drafts WHERE id=? AND version=? AND sending=0", d.RequestID, d.Version).Scan(&stored); err != nil {
		return errors.New("草稿已变更或正在发布，请刷新后重试")
	}
	var prior domain.TunnelInput
	if json.Unmarshal([]byte(stored), &prior) != nil {
		return errors.New("无法读取原草稿")
	}
	var res sql.Result
	switch req.Method {
	case "DELETE":
		res, err = db.Exec("DELETE FROM drafts WHERE id=? AND version=? AND sending=0", d.RequestID, d.Version)
	case "PATCH":
		prior.Name = d.Name
		prior.Private = d.Private
		prior.Target = d.Target
		prior.Enabled = d.Enabled
		// 发布失败时也可重新选择公开端口或子域名。
		prior.PublicPort = d.PublicPort
		prior.Subdomain = d.Subdomain
		payload, _ := json.Marshal(prior)
		res, err = db.Exec("UPDATE drafts SET body=?,version=version+1 WHERE id=? AND version=? AND sending=0", string(payload), d.RequestID, d.Version)
	default:
		return errors.New("不支持的草稿操作")
	}
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return errors.New("草稿已变更，请刷新后重试")
	}
	return err
}

// attachLocalDrafts 将尚无归属的本机草稿系到用户刚刚明确导入的设备，原有草稿归属不变。
func (a *App) attachLocalDrafts(source string) error {
	db, err := a.draftStore(false)
	if err != nil || db == nil {
		return err
	}
	defer db.Close()
	origin, device, err := a.draftBinding(source)
	if err != nil {
		return err
	}
	if origin == "" || device == "" {
		return errors.New("无法核实导入配置的设备来源")
	}
	_, err = db.Exec("UPDATE drafts SET source=?,origin=?,device=?,version=version+1 WHERE origin='' AND device='' AND sending=0", source, origin, device)
	return err
}

// readDrafts 先释放查询游标，再按具体记录领取发布任务，避免连接池内互相等待。
func readDrafts(db *sql.DB) ([]localDraft, error) {
	rows, err := db.Query("SELECT id,source,origin,device,body,version,sending FROM drafts ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []localDraft
	for rows.Next() {
		var d localDraft
		var id, device, body string
		if err = rows.Scan(&id, &d.Source, &d.origin, &device, &body, &d.Version, &d.Locked); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(body), &d.TunnelInput); err != nil {
			return nil, err
		}
		d.RequestID = id
		d.DeviceID = device
		result = append(result, d)
	}
	return result, rows.Err()
}

// workspaceDrafts 按当前账号或本设备凭据同步草稿；未接入和旧服务端保留明确的待发布原因。
func (a *App) workspaceDrafts(publish bool, privateCapable ...bool) ([]localDraft, error) {
	return a.syncDrafts(publish, len(privateCapable) > 0 && privateCapable[0], "")
}

// publishDraft 复用幂等发布流程，但明确返回所选草稿仍未发布的具体原因。
func (a *App) publishDraft(id string, edits ...json.RawMessage) error {
	if len(id) != 64 {
		return errors.New("本机草稿标识无效")
	}
	// 编辑后发布必须先保存当前表单，避免把旧目标或旧的公开策略意外发布出去。
	if len(edits) > 0 && len(edits[0]) > 0 && string(edits[0]) != "null" {
		var draft localDraft
		if json.Unmarshal(edits[0], &draft) != nil || draft.RequestID != id {
			return errors.New("发布的草稿与当前编辑对象不一致")
		}
		if err := a.saveDraft(bridgeRequest{Method: "PATCH", Body: edits[0]}); err != nil {
			return err
		}
	}
	// 手动重试也必须协商私密能力，不能把私密草稿发送给会忽略权限字段的旧服务端。
	a.mu.Lock()
	signed := a.client != nil
	a.mu.Unlock()
	privateCapable := false
	if signed {
		reply, err := a.Request("GET", "/session", "")
		if err != nil {
			return err
		}
		var session struct {
			Capabilities struct {
				Private bool `json:"private_access"`
			} `json:"capabilities"`
		}
		if reply.Status != 200 || json.Unmarshal([]byte(reply.Body), &session) != nil {
			return errors.New("无法核实当前账号及服务端发布能力，请重新连接后重试")
		}
		privateCapable = session.Capabilities.Private
	}
	drafts, err := a.syncDrafts(true, privateCapable, id)
	if err != nil {
		return err
	}
	for _, d := range drafts {
		if d.RequestID == id {
			if d.Problem != "" {
				return errors.New(d.Problem)
			}
			return errors.New("此草稿尚未发布，请核对本机设备接入和服务器来源")
		}
	}
	return nil
}

// syncDrafts 自动同步全部草稿，或由用户明确重试一条；设备和账号范围检查始终相同。
func (a *App) syncDrafts(publish bool, privateCapable bool, selected string) ([]localDraft, error) {
	result := []localDraft{}
	db, err := a.draftStore(false)
	if err != nil || db == nil {
		return result, err
	}
	defer db.Close()
	drafts, err := readDrafts(db)
	if err != nil || len(drafts) == 0 {
		return result, err
	}
	a.mu.Lock()
	origin := ""
	if a.client != nil {
		origin = a.client.Profile.Server
	}
	a.mu.Unlock()
	owned := map[string]bool{}
	if origin != "" {
		res, err := a.Request("GET", "/devices", "")
		if err != nil {
			return nil, err
		}
		var list struct {
			Items []domain.Device `json:"items"`
		}
		if res.Status != 200 || json.Unmarshal([]byte(res.Body), &list) != nil {
			return nil, errors.New("无法核对草稿的设备归属")
		}
		for _, d := range list.Items {
			if d.Status != "revoked" {
				owned[d.ID] = true
			}
		}
	}
	for _, d := range drafts {
		if selected != "" && d.RequestID != selected {
			result = append(result, d)
			continue
		}
		bound, device, err := a.draftBinding(d.Source)
		if err != nil {
			if selected != "" {
				return nil, fmt.Errorf("无法读取本机设备接入：%w", err)
			}
			continue
		}
		// 已绑定的草稿不能迁移到另一服务器或另一个设备，即使显示名称相同。
		if d.origin != "" && (bound != d.origin || device != d.DeviceID) {
			if selected != "" {
				return nil, errors.New("此草稿绑定的服务器或设备已改变，请恢复原接入配置后发布")
			}
			continue
		}
		if origin != "" && bound != "" && (origin != bound || !owned[device]) {
			if selected != "" {
				return nil, errors.New("当前账号与此草稿的设备归属不一致，可退出账号后使用本设备身份发布")
			}
			continue
		}
		d.DeviceID = device
		// 无账号时使用本设备身份发布；先协商服务端能力，旧服务端仍保留本机草稿。
		guest := origin == ""
		publicationOrigin := origin
		if guest && device != "" {
			w, e := a.GetTunnelWorkspace(d.Source)
			if e != nil || !w.Management {
				d.Problem = "后台或服务端尚不支持免账号发布，请完整更新客户端并重启后台，同时确认服务端已升级"
				if e != nil {
					d.Problem = "发布前设备检查失败：" + e.Error()
				}
				result = append(result, d)
				continue
			}
			publicationOrigin = bound
		} else if d.Private && !privateCapable {
			d.Problem = "需要支持私密访问的服务端"
			result = append(result, d)
			continue
		}
		if (!guest && !publish) || device == "" {
			d.Problem = "尚未取得本机设备身份，请先导入服务端为此设备导出的接入配置；无需登录账号"
			result = append(result, d)
			continue
		}
		// 在发请求前持久化目标和发送状态，崩溃重启仍会重用同一请求标识。
		claim, err := db.Exec("UPDATE drafts SET sending=1,origin=?,device=? WHERE id=? AND version=? AND (origin='' OR (origin=? AND device=?))", publicationOrigin, device, d.RequestID, d.Version, publicationOrigin, device)
		if err != nil {
			return nil, err
		}
		n, err := claim.RowsAffected()
		if err != nil {
			return nil, err
		}
		if n == 0 {
			continue
		}
		d.Locked = true
		payload, _ := json.Marshal(d.TunnelInput)
		var reply desktopnet.Response
		var sendErr error
		if guest {
			reply, sendErr = a.deviceRequest(d.Source, "POST", "/agent/tunnels", string(payload))
		} else {
			reply, sendErr = a.Request("POST", "/tunnels", string(payload))
		}
		var created domain.Tunnel
		if sendErr == nil && ((reply.Status == 201 && json.Unmarshal([]byte(reply.Body), &created) == nil && created.DeviceID == device && len(created.ID) == 64) || reply.Status == 410) {
			if _, err = db.Exec("DELETE FROM drafts WHERE id=? AND version=?", d.RequestID, d.Version); err != nil {
				return nil, err
			}
			continue
		}
		d.Problem = "发布回执尚未确认，稍后自动重试"
		if sendErr == nil && reply.Status >= 400 && reply.Status < 500 {
			var apiError struct {
				Error struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(reply.Body), &apiError) == nil && apiError.Error.Message != "" {
				d.Problem = apiError.Error.Message
			} else {
				d.Problem = fmt.Sprintf("服务器返回 HTTP %d", reply.Status)
			}
			if _, err = db.Exec("UPDATE drafts SET sending=0 WHERE id=? AND version=?", d.RequestID, d.Version); err != nil {
				return nil, err
			}
			d.Locked = false
		}
		result = append(result, d)
	}
	return result, nil
}
