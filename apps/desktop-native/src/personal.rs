//! 正式桌面工作台，使用同一个窗口展示本机设备和已登录账户的真实隧道。
use crate::{
    personal_data::{Entry, Snapshot},
    personal_worker::{self, Command, PanelAction, Reply, Request},
};
use serde_json::json;
use slint::{Color, ComponentHandle, ModelRc, SharedString, Timer, TimerMode, VecModel};
use std::{
    cell::{Cell, RefCell},
    ffi::OsString,
    path::PathBuf,
    rc::Rc,
    sync::mpsc::{self, Sender},
    time::{Duration, Instant},
};

// 由构建脚本加载唯一正式窗口，设置与维护使用该窗口导出的同一份状态。
slint::include_modules!();
/// 视图和选择状态仅存在窗口中。后台轮询不可替换正在编辑的记录和期望版本。
struct Controller {
    ui: slint::Weak<Workspace>,
    data: RefCell<Snapshot>,
    tx: Sender<Request>,
    pending: Cell<usize>,
    edit: RefCell<Option<Entry>>,
    options: RefCell<Vec<String>>,
    // 确认框绑定最初选定的资源，后台刷新不能改变被操作对象。
    pending_access: RefCell<Option<Command>>,
    maintenance: crate::maintenance::Panel,
}
/// 将一次刷新得到的行交给 Slint 模型，界面不保留后台对象引用。
fn rows<T: Clone + 'static>(values: Vec<T>) -> ModelRc<T> {
    Rc::new(VecModel::from(values)).into()
}
/// 协议、版本回执与设备连接共同决定状态标签，显示颜色只辅助文字。
fn appearance(e: &Entry, online: bool) -> (&'static str, usize, Color) {
    let label = if e.draft.is_some() {
        "待发布"
    } else {
        e.tunnel.state_label(online)
    };
    let (filter, r, g, b) = match label {
        "运行中" => (1, 33, 116, 92),
        "已暂停" => (2, 106, 104, 115),
        _ => (3, 150, 90, 46),
    };
    (label, filter, Color::from_rgb_u8(r, g, b))
}
impl Controller {
    /// 保存和发布共用当前表单的规范化逻辑，公开策略与目标地址不会使用旧副本。
    fn draft_values(
        w: &Workspace,
        original: &crate::personal_data::Draft,
    ) -> Result<crate::personal_data::Draft, &'static str> {
        let mut draft = original.clone();
        draft.name = w.get_form_name().trim().to_owned();
        draft.target = w.get_form_target().trim().to_owned();
        if draft.name.is_empty() {
            return Err("请填写名称");
        }
        draft.enabled = w.get_form_enabled();
        draft.private = w.get_form_visibility() == 0;
        let port = w.get_form_port().trim().to_owned();
        if draft.protocol == "http" {
            draft.subdomain = port
        } else if port.is_empty() {
            draft.public_port = 0
        } else {
            draft.public_port = port.parse::<u16>().map_err(|_| "请填写有效的公开端口")?
        }
        Ok(draft)
    }
    /// 按已验证的身份选择资源写入入口，设备凭据始终由后台 Agent 持有。
    fn tunnel_mutation(
        e: &crate::personal_data::Entry,
        signed: bool,
        method: &'static str,
        body: serde_json::Value,
    ) -> Command {
        if signed {
            Command::Api(method, format!("/tunnels/{}", e.tunnel.id), body)
        } else {
            Command::Bridge(
                json!({"operation":"device_request","server_id":e.source,"method":method,"path":format!("/agent/tunnels/{}",e.tunnel.id),"body":body}),
            )
        }
    }
    /// 后台写操作在窗口中串行提交，避免重复接入或创建。
    fn send(&self, w: &Workspace, cmd: Command) {
        if w.get_busy() {
            return;
        }
        let full_refresh = matches!(cmd, Command::Refresh | Command::RefreshList);
        let interactive = !full_refresh && !matches!(cmd, Command::Verify);
        // 刚关闭表单时会话校验可能尚未返回，手动刷新可以排在它之后；重复点击仍只读取一次。
        let manual = matches!(cmd, Command::RefreshList) && !w.get_refreshing();
        if !interactive && !manual && self.pending.get() != 0 {
            return;
        }
        if self.tx.send(Request::Workspace(cmd)).is_ok() {
            self.pending.set(self.pending.get() + 1);
            if full_refresh {
                w.set_refreshing(true);
            }
            if interactive {
                w.set_busy(true)
            }
        } else {
            w.set_feedback("桌面后台已退出，请重新打开".into())
        }
    }
    /// 同一份设备清单驱动卡片、列表、状态计数和右侧详情，搜索不会改变资源归属。
    fn render(&self, w: &Workspace) {
        let s = self.data.borrow();
        let signed = !s.user.id.is_empty();
        w.set_can_logins(signed && (s.capabilities.login_devices || s.capabilities.private_access));
        w.set_can_traffic(signed && s.capabilities.traffic);
        if signed && w.get_mode() == "traffic" {
            w.set_report(s.traffic.summary().into());
        }
        w.set_available_version(s.available_version.as_str().into());
        w.set_needs_enrollment(!signed && s.devices.iter().any(|d| d.status == "unbound"));
        let mut scope = w.get_scope().to_string();
        if scope != "all" && scope != "favorites" && !s.devices.iter().any(|d| d.id == scope) {
            scope = "all".into();
            w.set_scope(scope.as_str().into());
        }
        let active = s.devices.iter().find(|d| d.id == scope);
        w.set_heading(
            active
                .map(|d| d.name.as_str())
                .unwrap_or(if scope == "favorites" {
                    "我的收藏"
                } else if signed {
                    "我的连接"
                } else {
                    "这台电脑"
                })
                .into(),
        );
        w.set_can_private(
            signed && s.capabilities.private_access && !active.is_some_and(|d| d.shared),
        );
        w.set_device_private(active.is_some_and(|d| d.private));
        w.set_can_rename(s.capabilities.device_rename && !active.is_some_and(|d| d.shared));
        w.set_can_delete(
            s.capabilities.tunnel_delete || s.tunnels.iter().any(|e| e.tunnel.device_managed),
        );
        w.set_signed_in(signed);
        w.set_account_name(s.user.username.as_str().into());
        w.set_account_note(
            if s.stale {
                "连接状态未确认".to_owned()
            } else {
                format!(
                    "{} / {} 台设备在线",
                    s.devices.iter().filter(|d| d.online).count(),
                    s.devices.len()
                )
            }
            .into(),
        );
        w.set_devices(rows(
            s.devices
                .iter()
                .map(|d| DeviceItem {
                    id: d.id.as_str().into(),
                    name: d.name.as_str().into(),
                    online: d.online && !s.stale,
                    total: s.tunnels.iter().filter(|t| t.owner == d.id).count() as i32,
                    detail: format!(
                        "{} · {}",
                        if d.status == "unbound" {
                            "未接入"
                        } else if s.stale {
                            "状态未确认"
                        } else if d.connection_paused {
                            "已暂停"
                        } else if d.online {
                            "在线"
                        } else {
                            "离线"
                        },
                        d.platform
                    )
                    .into(),
                })
                .collect(),
        ));
        let terms = w.get_query().to_lowercase();
        let mut counts = [0; 4];
        let mut list = Vec::new();
        for e in &s.tunnels {
            let fav = s.favorites.contains(&e.key);
            if !(scope == "all" || scope == "favorites" && fav || scope == e.owner) {
                continue;
            }
            let Some(device) = s.devices.iter().find(|d| d.id == e.owner) else {
                continue;
            };
            // 未确认时暂不可快速打开，避免使用上一轮的运行中状态误导用户。
            let (label, filter, tone) = if s.stale && e.draft.is_none() {
                ("状态未确认", 3, Color::from_rgb_u8(150, 90, 46))
            } else {
                appearance(e, device.online)
            };
            counts[0] += 1;
            counts[filter] += 1;
            if w.get_filter_index() != 0 && w.get_filter_index() != filter as i32 {
                continue;
            }
            let search = format!(
                "{} {} {} {} {}",
                device.name,
                e.tunnel.name,
                e.kind(),
                e.tunnel.target,
                e.tunnel.address()
            )
            .to_lowercase();
            let compact = search.replace(' ', "");
            if !terms
                .split_whitespace()
                .all(|term| search.contains(term) || compact.contains(term))
            {
                continue;
            }
            list.push(TunnelItem {
                id: e.key.as_str().into(),
                name: e.tunnel.name.as_str().into(),
                device: device.name.as_str().into(),
                kind: e.kind().into(),
                status: label.into(),
                tone,
                target: e.tunnel.target.as_str().into(),
                // 单列保留真实连接端口，长域名省略时仍能直接核对端口。
                connection_port: e
                    .tunnel
                    .connection_port()
                    .map(|port| port.to_string())
                    .unwrap_or_default()
                    .into(),
                endpoint: if e.tunnel.private {
                    "仅本人访问".into()
                } else if e.draft.is_some() {
                    "发布后分配".into()
                } else {
                    e.tunnel.address().into()
                },
                draft: e.draft.is_some(),
                locked: e.draft.as_ref().is_some_and(|d| d.locked),
                enabled: e.tunnel.enabled,
                shared: e.tunnel.shared,
                favorite: fav,
            });
        }
        let previous = w.get_selected().id;
        w.set_selected(
            list.iter()
                .find(|t| t.id == previous)
                .or(list.first())
                .cloned()
                .unwrap_or_default(),
        );
        w.set_tunnels(rows(list));
        w.set_filters(rows(
            ["全部", "运行中", "已暂停", "需关注"]
                .into_iter()
                .zip(counts)
                .map(|(n, c)| format!("{n} {c}").into())
                .collect(),
        ));
        w.set_total(s.tunnels.len() as i32);
        w.set_favorites(
            s.tunnels
                .iter()
                .filter(|t| s.favorites.contains(&t.key))
                .count() as i32,
        );
    }
    /// 清除上次窗口中的私密输入；服务端只由用户明确选择的管理地址确定。
    fn account(&self, w: &Workspace) {
        w.set_error("".into());
        w.set_login_password("".into());
        w.set_mode(
            if w.get_signed_in() {
                "account"
            } else {
                "login"
            }
            .into(),
        );
    }
    /// 准备表单时冻结设备索引和编辑版本，随后发生的刷新不会改变提交对象。
    fn form(&self, w: &Workspace, mode: &str) {
        let s = self.data.borrow();
        // 未登录时仍可展开真实连接信息；编辑账户隧道继续沿用登录校验。
        let viewing = mode == "inspect";
        let editing = mode == "edit" || viewing;
        let current = s
            .tunnels
            .iter()
            .find(|t| t.key == w.get_selected().id.as_str())
            .cloned();
        // 本机可编辑未发布的草稿，账户资源的变更仍要求有效登录。
        if mode == "edit" && current.as_ref().is_some_and(|e| e.tunnel.shared) {
            drop(s);
            self.form(w, "inspect");
            return;
        }
        if !w.get_signed_in()
            && !viewing
            && mode != "new"
            && !(mode == "edit" && current.as_ref().is_some_and(|e| e.manageable(false)))
        {
            drop(s);
            self.account(w);
            return;
        }
        let owner = if editing {
            current
                .as_ref()
                .map(|t| t.owner.clone())
                .unwrap_or_default()
        } else {
            w.get_scope().to_string()
        };
        let mut names = vec![SharedString::from("请选择设备")];
        let mut ids = vec![String::new()];
        // 已撤销设备保留在历史列表中，不作为新建隧道的可选目标。
        for d in s
            .devices
            .iter()
            .filter(|d| mode != "new" || (d.status != "revoked" && !d.shared))
        {
            names.push(d.name.as_str().into());
            ids.push(d.id.clone());
        }
        let index = ids
            .iter()
            .position(|d| d == &owner)
            .unwrap_or(if ids.len() == 2 { 1 } else { 0 });
        w.set_options(rows(names));
        w.set_form_device(index as i32);
        w.set_forced_devices(rows(
            ids.iter()
                .map(|id| s.devices.iter().any(|d| d.id == *id && d.private))
                .collect(),
        ));
        self.options.replace(ids);
        w.set_form_visibility(
            if current
                .as_ref()
                .is_some_and(|e| editing && !e.tunnel.private)
            {
                1
            } else {
                0
            },
        );
        w.set_form_kind(0);
        w.set_form_port("".into());
        w.set_form_target("127.0.0.1:3000".into());
        w.set_form_name("".into());
        w.set_form_enabled(true);
        let range = format!("可用范围 {}–{}", s.policy.port_min, s.policy.port_max);
        w.set_port_hint(
            if !w.get_signed_in() {
                "留空由服务端在发布时分配".to_owned()
            } else if s.capabilities.auto_tcp_port {
                format!("留空自动分配，{range}")
            } else {
                range
            }
            .into(),
        );
        if editing {
            if let Some(e) = &current {
                w.set_form_name(e.tunnel.name.as_str().into());
                w.set_form_target(e.tunnel.target.as_str().into());
                w.set_form_enabled(e.tunnel.enabled);
                w.set_form_kind(if e.tunnel.protocol == "http" { 1 } else { 0 });
                w.set_report(
                    format!(
                        "配置版本 {}  ·  已生效 {}{}",
                        e.tunnel.version,
                        e.tunnel.applied_version,
                        if e.tunnel.last_error.is_empty() {
                            String::new()
                        } else {
                            format!("\n{}", e.tunnel.last_error)
                        }
                    )
                    .into(),
                );
                if let Some(draft) = &e.draft {
                    w.set_form_kind(if draft.protocol == "http" { 1 } else { 0 });
                    w.set_form_port(
                        if draft.protocol == "http" {
                            draft.subdomain.clone()
                        } else if draft.public_port == 0 {
                            String::new()
                        } else {
                            draft.public_port.to_string()
                        }
                        .into(),
                    );
                }
            }
        }
        if mode == "device" {
            w.set_form_name(s.hostname.as_str().into())
        }
        if mode == "rename" {
            if let Some(d) = s.devices.get(index.saturating_sub(1)) {
                w.set_form_name(d.name.as_str().into())
            }
        }
        self.edit.replace(current);
        w.set_error("".into());
        w.set_mode(mode.into());
    }
    /// 保存使用服务端认可的协议和入口，版本冲突在当前弹层内呈现。
    fn save(&self, w: &Workspace) {
        if w.get_busy() {
            return;
        }
        let name = w.get_form_name().trim().to_owned();
        if name.is_empty() {
            w.set_error("请填写名称".into());
            return;
        }
        let target = w.get_form_target().trim().to_owned();
        let cmd = match w.get_mode().as_str() {
            "device" => Command::Bridge(json!({"operation":"bind_personal","argument":name})),
            "rename" => Command::Api(
                "PATCH",
                format!("/devices/{}", w.get_scope()),
                json!({"name":name}),
            ),
            "edit" => {
                let e = self.edit.borrow();
                let Some(e) = e.as_ref() else { return };
                if let Some(d) = &e.draft {
                    let draft = match Self::draft_values(w, d) {
                        Ok(d) => d,
                        Err(error) => {
                            w.set_error(error.into());
                            return;
                        }
                    };
                    self.send(
                        w,
                        Command::Bridge(
                            json!({"operation":"save_draft","method":"PATCH","body":draft}),
                        ),
                    );
                    return;
                }
                Self::tunnel_mutation(
                    e,
                    w.get_signed_in(),
                    "PATCH",
                    json!({"name":name,"target":target,"enabled":w.get_form_enabled(),"version":e.tunnel.version}),
                )
            }
            "new" => {
                let ids = self.options.borrow();
                let Some(owner) = ids
                    .get(w.get_form_device() as usize)
                    .filter(|s| !s.is_empty())
                else {
                    w.set_error("请先选择所属设备".into());
                    return;
                };
                let http = w.get_form_kind() == 1;
                let private = (w.get_can_private() || !w.get_signed_in())
                    && (w.get_form_visibility() == 0
                        || self
                            .data
                            .borrow()
                            .devices
                            .iter()
                            .any(|d| d.id == *owner && d.private));
                let entry = if private {
                    String::new()
                } else {
                    w.get_form_port().trim().to_owned()
                };
                // 旧服务端需要显式端口，支持自动分配的新服务端接收零。
                let port = if http
                    || private
                    || (entry.is_empty()
                        && (!w.get_signed_in() || self.data.borrow().capabilities.auto_tcp_port))
                {
                    0
                } else {
                    let Ok(p) = entry.parse::<u16>() else {
                        w.set_error("请填写有效的公开端口".into());
                        return;
                    };
                    p
                };
                let mut body = json!({"device_id":owner,"name":name,"protocol":if http{"http"}else{"tcp"},"target":target,"public_port":port,"subdomain":if http{entry}else{String::new()},"enabled":true});
                if !w.get_signed_in() || w.get_can_private() {
                    body["private"] = private.into();
                }
                if !w.get_signed_in() || owner == "local/unbound" {
                    let (source, device) = owner
                        .strip_prefix("local/")
                        .and_then(|s| s.split_once('/'))
                        .unwrap_or(("", ""));
                    body["source"] = source.into();
                    body["device_id"] = device.into();
                    Command::Bridge(json!({"operation":"save_draft","method":"POST","body":body}))
                } else {
                    Command::Api("POST", "/tunnels".into(), body)
                }
            }
            _ => return,
        };
        self.send(w, cmd);
    }
    /// 按当前身份路由账户写操作与本机只读动作。所有系统连接均经过后台重新验证。
    fn act(&self, w: &Workspace, action: &str) {
        if w.get_busy() {
            return;
        }
        match action {
            "refresh-list" if w.get_mode() == "detail" => {
                self.send(w, Command::RefreshList);
                return;
            }
            // 标题栏操作独立于设备选择，未登录时也能访问仓库和检查更新。
            "repository" if w.get_mode() == "detail" => {
                self.send(w, Command::Bridge(json!({"operation":"open_repository"})));
                return;
            }
            "update" | "check-update" if w.get_mode() == "detail" || w.get_mode() == "update" => {
                w.set_mode("update".into());
                if action == "update" && !w.get_available_version().is_empty() {
                    w.set_report(format!("发现新版本 v{}。", w.get_available_version()).into());
                } else {
                    w.set_report("正在检查可用更新…".into());
                    self.send(w, Command::CheckUpdate);
                }
                return;
            }
            "install-update"
                if w.get_mode() == "update" && !w.get_available_version().is_empty() =>
            {
                w.set_report("正在下载并校验更新包…".into());
                self.send(
                    w,
                    Command::InstallUpdate(w.get_available_version().to_string()),
                );
                return;
            }
            // 空白设备使用既有原生文件选择和校验流程，无需账户会话。
            "import-config" => {
                self.send(w, Command::Import);
                return;
            }
            "back" if w.get_mode() == "maintenance" => {
                if !w.global::<Maintenance>().get_busy() {
                    w.set_error("".into());
                    w.global::<Maintenance>().set_key("".into());
                    if w.global::<Maintenance>().get_from_tunnel() {
                        w.set_mode("detail".into());
                        self.send(w, Command::Refresh);
                    } else {
                        w.set_mode("settings".into());
                        self.send(w, Command::Startup(None));
                    }
                }
                return;
            }
            "back" => {
                // 从维护返回时再次读取本机绑定及隧道，接入和移除结果立即反映到工作台。
                let refresh = w.get_mode() == "settings";
                w.set_mode("detail".into());
                w.set_error("".into());
                w.set_login_password("".into());
                if refresh {
                    self.send(w, Command::Refresh);
                }
                return;
            }
            "account" => {
                self.account(w);
                return;
            }
            "settings" if w.get_mode() == "detail" => {
                // 使用同一窗口的弹层，设备范围、搜索、选中的隧道和视图都留在原位。
                w.set_error("".into());
                w.set_startup_ready(false);
                w.set_mode("settings".into());
                self.send(w, Command::Startup(None));
                return;
            }
            "save-startup" if w.get_mode() == "settings" && w.get_startup_ready() => {
                // 三个界面选项映射到既有系统启动策略，仅在用户点击保存后写入。
                let mode = match w.get_startup_index() {
                    0 => "off",
                    1 => "background",
                    2 => "window",
                    _ => return,
                };
                self.send(w, Command::Startup(Some(mode)));
                return;
            }
            "maintenance" if w.get_mode() == "settings" => {
                self.maintenance.open(w);
                return;
            }
            "sign-in" => {
                let server = w.get_login_server().trim().to_owned();
                let name = w.get_login_name().trim().to_owned();
                let pass = w.get_login_password().to_string();
                if server.is_empty() || name.is_empty() || pass.is_empty() {
                    w.set_error("请填写管理地址、用户名和密码".into());
                    return;
                }
                let mut p = self.data.borrow().profile.clone();
                p.server = server;
                w.set_login_password("".into());
                w.set_error("".into());
                w.set_mode("sync".into());
                self.send(w, Command::Login(p, name, pass, w.get_remember_login()));
                return;
            }
            // 统计面板与隧道列表复用账号的同步周期。
            "traffic" if w.get_can_traffic() => {
                w.set_mode("traffic".into());
                self.render(w);
                return;
            }
            "logins" if w.get_can_logins() => {
                // 打开列表时冻结名称和标识，防止撤销过程中排序变化。
                let data = self.data.borrow();
                let mut items = data.logins.clone();
                items.sort_by_key(|s| !s.current);
                w.set_options(rows(
                    items
                        .iter()
                        .map(|s| {
                            format!(
                                "{} · {}{}",
                                if s.name.is_empty() {
                                    "网页会话"
                                } else {
                                    &s.name
                                },
                                &s.id[..s.id.len().min(8)],
                                if s.current { "（当前）" } else { "" }
                            )
                            .into()
                        })
                        .collect(),
                ));
                self.options
                    .replace(items.into_iter().map(|s| s.id).collect());
                w.set_form_device(0);
                w.set_error("".into());
                w.set_mode("logins".into());
                return;
            }
            "revoke-login" if w.get_mode() == "logins" => {
                let id = self
                    .options
                    .borrow()
                    .get(w.get_form_device() as usize)
                    .cloned();
                if let Some(id) = id.filter(|id| {
                    self.data
                        .borrow()
                        .logins
                        .iter()
                        .any(|s| &s.id == id && !s.current)
                }) {
                    self.pending_access.replace(Some(Command::Api(
                        "DELETE",
                        format!("/logins/{id}"),
                        serde_json::Value::Null,
                    )));
                    w.set_report("退出后，该设备需要重新输入账号密码，已打开的私密连接也会关闭。现场 Agent 继续运行。".into());
                    w.set_mode("confirm-access".into());
                }
                return;
            }
            "confirm-access" if w.get_mode() == "confirm-access" => {
                if let Some(cmd) = self.pending_access.borrow_mut().take() {
                    self.send(w, cmd)
                }
                return;
            }
            "device-privacy" if w.get_can_private() => {
                let data = self.data.borrow();
                if let Some(d) = data.devices.iter().find(|d| d.id == w.get_scope().as_str()) {
                    let value = !d.private;
                    self.pending_access.replace(Some(Command::Api(
                        "PUT",
                        format!("/devices/{}/privacy", d.id),
                        json!({"private":value}),
                    )));
                    w.set_report(
                        format!(
                            "{}：{}",
                            d.name,
                            if value {
                                "整台设为仅本人访问，将关闭所有原公开入口和连接。"
                            } else {
                                "允许逐条设置，原有私密隧道仍需逐条确认才会公开。"
                            }
                        )
                        .into(),
                    );
                    w.set_mode("confirm-access".into());
                }
                return;
            }
            "sign-out" => {
                self.send(w, Command::Logout);
                return;
            }
            "details" => {
                // 详情以冻结的记录打开抽屉，背景不可切换对象，保存仍使用打开时的乐观锁版本。
                let s = self.data.borrow();
                let Some(entry) = s
                    .tunnels
                    .iter()
                    .find(|e| e.key == w.get_selected().id.as_str())
                else {
                    return;
                };
                let editable = entry.manageable(w.get_signed_in())
                    && !entry.draft.as_ref().is_some_and(|draft| draft.locked);
                drop(s);
                self.form(w, if editable { "edit" } else { "inspect" });
                return;
            }
            "device" | "new" | "rename" | "edit" => {
                self.form(w, action);
                return;
            }
            _ => {}
        }
        let s = self.data.borrow();
        let Some(e) = s
            .tunnels
            .iter()
            .find(|t| t.key == w.get_selected().id.as_str())
        else {
            return;
        };
        let t = &e.tunnel;
        // 共享条目仅可使用和收藏，直接触发编辑动作也不能取得管理权限。
        if t.shared
            && matches!(
                action,
                "edit" | "toggle" | "delete" | "confirm-delete" | "privacy" | "favorite"
            )
        {
            w.set_feedback("此连接由白名单授权使用，配置由所属设备管理".into());
            return;
        }
        if action == "open" && t.access_controlled {
            let cmd = if e.kind() == "TCP" {
                Command::AccessAddress(t.id.clone(), e.source.clone())
            } else {
                Command::Bridge(
                    json!({"operation":"open_authorized_tunnel","argument":t.id,"server_id":e.source,"kind":e.kind().to_ascii_lowercase()}),
                )
            };
            self.send(w, cmd);
            return;
        }
        if action == "privacy" && w.get_can_private() && e.draft.is_none() {
            if t.private && s.devices.iter().any(|d| d.id == e.owner && d.private) {
                w.set_feedback("此设备已整台私密，请先在设备上允许逐条设置".into());
                return;
            }
            self.pending_access.replace(Some(Command::Api(
                "PUT",
                format!("/tunnels/{}/privacy", t.id),
                json!({"private":!t.private,"version":t.version}),
            )));
            w.set_report(
                format!(
                    "{}：{}",
                    t.name,
                    if t.private {
                        "将开启白名单访问；公网端口直连需匹配来源 IP。"
                    } else {
                        "原公开地址及已有连接将关闭，只有本账号登录后可访问。"
                    }
                )
                .into(),
            );
            w.set_mode("confirm-access".into());
            return;
        }
        if action == "open" && t.private && !w.get_signed_in() {
            drop(s);
            self.account(w);
            return;
        }
        if action == "open" && t.private && e.kind() == "TCP" {
            self.send(w, Command::PrivateAddress(t.id.clone()));
            return;
        }

        // 草稿操作永远只更新本机，成功发布后统一走服务端的版本校验。
        if let Some(draft) = &e.draft {
            match action {
                "publish" => {
                    let mut request =
                        json!({"operation":"publish_draft","argument":draft.request_id});
                    if !draft.locked {
                        match Self::draft_values(w, draft) {
                            Ok(d) => request["body"] = json!(d),
                            Err(error) => {
                                w.set_error(error.into());
                                return;
                            }
                        }
                    }
                    self.send(w, Command::Bridge(request));
                    return;
                }
                "toggle" => {
                    let mut d = draft.clone();
                    d.enabled = !d.enabled;
                    self.send(
                        w,
                        Command::Bridge(
                            json!({"operation":"save_draft","method":"PATCH","body":d}),
                        ),
                    );
                    return;
                }
                "delete" => {
                    self.edit.replace(Some(e.clone()));
                    w.set_report("删除这条尚未发布的本机草稿？".into());
                    w.set_mode("delete".into());
                    return;
                }
                "confirm-delete" => {
                    if let Some(d) = self.edit.borrow().as_ref().and_then(|e| e.draft.clone()) {
                        self.send(
                            w,
                            Command::Bridge(
                                json!({"operation":"save_draft","method":"DELETE","body":d}),
                            ),
                        );
                    }
                    return;
                }
                "diagnose" => {
                    w.set_report(t.last_error.as_str().into());
                    w.set_mode("diagnose".into());
                    return;
                }
                _ => {}
            }
        }
        let cmd = match action {
            "toggle" | "delete" if !e.manageable(w.get_signed_in()) => {
                drop(s);
                self.account(w);
                return;
            }
            "toggle" => Self::tunnel_mutation(
                e,
                w.get_signed_in(),
                "PATCH",
                json!({"name":t.name,"target":t.target,"enabled":!t.enabled,"version":t.version}),
            ),
            "delete" => {
                self.edit.replace(Some(e.clone()));
                w.set_report(format!("删除后将释放 {}。", t.address()).into());
                w.set_mode("delete".into());
                return;
            }
            "confirm-delete" if w.get_mode() == "delete" => {
                let pin = self.edit.borrow();
                let Some(pin) = pin.as_ref() else { return };
                Self::tunnel_mutation(
                    pin,
                    w.get_signed_in(),
                    "DELETE",
                    json!({"version":pin.tunnel.version}),
                )
            }
            "favorite" if w.get_signed_in() && s.capabilities.account_favorites => Command::Api(
                "PATCH",
                format!("/tunnels/{}/favorite", t.id),
                json!({"enabled":!s.favorites.contains(&e.key)}),
            ),
            "favorite" => Command::Bridge(
                json!({"operation":"favorites","argument":e.key,"enabled":!s.favorites.contains(&e.key)}),
            ),
            "diagnose" => {
                if !w.get_signed_in() {
                    self.maintenance.open_tunnel(w, &e.source, &t.id);
                    return;
                }
                w.set_report(format!("设备侧目标  {}\n\n访问入口  {}\n\n配置版本  {}   已生效  {}\n\n最近错误  {}",t.target,if t.private{"仅本人访问"}else{t.address()},t.version,t.applied_version,if t.last_error.is_empty(){"无"}else{&t.last_error}).into());
                w.set_mode("receipt".into());
                return;
            }
            "open" if e.kind() == "TCP" => {
                let ok = arboard::Clipboard::new()
                    .and_then(|mut c| c.set_text(t.address()))
                    .is_ok();
                w.set_feedback(
                    if ok {
                        "已复制访问入口"
                    } else {
                        "请在隧道详情中查看访问入口"
                    }
                    .into(),
                );
                return;
            }
            "open" => Command::Bridge(
                json!({"operation":if w.get_signed_in(){"open_account_tunnel"}else{"open_tunnel"},"argument":t.id,"server_id":e.source,"kind":e.kind().to_ascii_lowercase()}),
            ),
            _ => return,
        };
        self.send(w, cmd);
    }
    /// 合并异步结果时优先清除旧身份与选中项，网络错误明确标记上次同步状态。
    fn receive(&self, w: &Workspace, r: Reply) {
        self.pending.set(self.pending.get().saturating_sub(1));
        // 队列清空才恢复刷新按钮，避免先返回的校验回执提前解除防重。
        if self.pending.get() == 0 {
            w.set_refreshing(false);
        }
        if let Some(action) = r.panel {
            w.set_busy(false);
            if action == PanelAction::Startup {
                // 只用系统回读结果刷新启动方式；保存失败时保留当前选择供用户重试。
                if r.completed {
                    let startup = r.snapshot.startup;
                    let index = if !startup.enabled {
                        0
                    } else if startup.mode == "window" {
                        2
                    } else {
                        1
                    };
                    w.set_startup_index(index);
                    w.set_saved_startup_index(index);
                    w.set_startup_ready(startup.supported);
                    w.set_startup_needs_update(startup.needs_update);
                    w.set_error(if startup.supported {
                        "".into()
                    } else {
                        "当前平台不支持登录时启动。".into()
                    });
                } else {
                    w.set_error(r.error.into());
                }
                return;
            }
            if r.completed && action == PanelAction::Install {
                let _ = slint::quit_event_loop();
                return;
            }
            if r.completed {
                self.data.borrow_mut().available_version = r.snapshot.available_version.clone();
                w.set_available_version(r.snapshot.available_version.into());
                w.set_report(if w.get_available_version().is_empty() {
                    "当前版本已是最新。".into()
                } else {
                    format!("发现新版本 v{}。", w.get_available_version()).into()
                });
            } else {
                w.set_report(r.error.into());
            }
            return;
        }
        let changed = self.data.borrow().user.id != r.snapshot.user.id;
        if changed {
            w.set_scope("all".into());
            w.set_selected(Default::default());
            w.set_query("".into());
            w.set_filter_index(0);
            w.set_mode("detail".into());
            self.edit.replace(None);
        }
        if w.get_login_server().is_empty() {
            w.set_login_server(r.snapshot.profile.server.as_str().into())
        }
        // 账户已拉取但本机草稿尚未发布时单独标示，避免让人误以为已经获得公网入口。
        let awaiting =
            !r.snapshot.user.id.is_empty() && r.snapshot.tunnels.iter().any(|e| e.draft.is_some());
        // 刷新失败使用列表顶部的常驻提示；后台轮询持续失败时不会被下一轮空反馈遮盖。
        if r.refresh {
            w.set_connection_warning(r.error.as_str().into());
        } else {
            w.set_connection_warning(r.snapshot.warning.as_str().into());
        }
        self.data.replace(r.snapshot);
        // 发布失败可能已经保存了编辑内容；更新冻结记录的版本，保留表单值供继续重试。
        if !r.error.is_empty() && w.get_mode() == "edit" {
            let key = self
                .edit
                .borrow()
                .as_ref()
                .filter(|e| e.draft.is_some())
                .map(|e| e.key.clone());
            let latest = key.and_then(|key| {
                self.data
                    .borrow()
                    .tunnels
                    .iter()
                    .find(|e| e.key == key)
                    .cloned()
            });
            if let Some(entry) = latest {
                if entry.draft.as_ref().is_some_and(|d| d.locked) {
                    w.set_mode("inspect".into());
                }
                self.edit.replace(Some(entry));
            }
        }
        w.set_sync_state(
            if r.synced && awaiting {
                "待发布"
            } else if r.synced {
                "已同步"
            } else {
                "同步失败"
            }
            .into(),
        );
        if !r.refresh {
            w.set_busy(false);
            if r.completed {
                w.set_mode("detail".into());
                w.set_error("".into());
            } else if w.get_mode() == "sync" {
                w.set_mode("login".into())
            }
            if !r.error.is_empty() {
                w.set_error(r.error.as_str().into())
            }
        }
        if !r.error.is_empty() {
            w.set_feedback(r.error.as_str().into())
        } else if r.manual_refresh {
            w.set_feedback("已尝试恢复本机连接，设备与授权隧道列表已刷新".into())
        } else if !r.refresh {
            w.set_feedback("已更新".into())
        } else {
            w.set_feedback("".into())
        }
        self.render(w);
        // 即使正在查看统计或编辑配置，远端撤销也立即清空身份并回到登录页。
        if r.needs_login {
            self.pending_access.replace(None);
            w.set_login_password("".into());
            w.set_busy(false);
            w.set_mode("login".into());
            w.set_error("此设备的登录已结束，请重新登录".into());
        }
        // 原生工具未覆盖的协议将本机地址交给用户自己的 TCP 工具。
        if let Some(addr) = r.local_address {
            let copied = arboard::Clipboard::new()
                .and_then(|mut c| c.set_text(addr.clone()))
                .is_ok();
            w.set_report(
                format!(
                    "{}\\n{}",
                    addr,
                    if copied {
                        "已复制。本次客户端运行期间可在同一台电脑使用。"
                    } else {
                        "本次客户端运行期间可在同一台电脑使用。"
                    }
                )
                .into(),
            );
            w.set_mode("local-address".into());
        }
    }
}

/// 正常启动进入个人工作台；定时器只调度请求和呈现结果，不在界面线程联网。
pub fn run(
    agent: PathBuf,
    dir: Option<OsString>,
    mut marker: Option<PathBuf>,
    initial_panel: Option<&str>,
) -> Result<(), Box<dyn std::error::Error>> {
    let w = Workspace::new()?;
    w.set_app_version(env!("CARGO_PKG_VERSION").into());
    w.on_close_window(|| {
        let _ = slint::quit_event_loop();
    });
    let (tx, rx) = mpsc::channel();
    let (results, replies) = mpsc::channel();
    let (maintenance_tx, maintenance_rx) = mpsc::channel();
    let (appearance_tx, appearance_rx) = mpsc::channel();
    let worker = std::thread::spawn(move || {
        personal_worker::run(agent, dir, rx, results, maintenance_tx, appearance_tx)
    });
    let c = Rc::new(Controller {
        ui: w.as_weak(),
        data: Default::default(),
        maintenance: crate::maintenance::Panel::new(tx.clone()),
        tx,
        pending: Cell::new(0),
        edit: Default::default(),
        options: Default::default(),
        pending_access: Default::default(),
    });
    let h = c.clone();
    w.on_action(move |a| {
        if let Some(w) = h.ui.upgrade() {
            h.act(&w, &a)
        }
    });
    let h = c.clone();
    let handle = w.as_weak();
    w.global::<Maintenance>().on_dispatch(move |action| {
        if let Some(w) = handle.upgrade() {
            h.maintenance.dispatch(&w, action.as_str());
        }
    });
    let h = c.clone();
    w.on_save(move || {
        if let Some(w) = h.ui.upgrade() {
            h.save(&w)
        }
    });
    let h = c.clone();
    w.on_set_scope(move |id| {
        if let Some(w) = h.ui.upgrade() {
            w.set_scope(id);
            w.set_filter_index(0);
            w.set_query("".into());
            h.render(&w)
        }
    });
    let h = c.clone();
    w.on_set_filter(move |i| {
        if let Some(w) = h.ui.upgrade() {
            w.set_filter_index(i);
            h.render(&w)
        }
    });
    let h = c.clone();
    w.on_search(move |q| {
        if let Some(w) = h.ui.upgrade() {
            w.set_query(q);
            h.render(&w)
        }
    });
    let h = c.clone();
    w.on_pick(move |id| {
        if let Some(w) = h.ui.upgrade() {
            let mut item = w.get_selected();
            item.id = id;
            w.set_selected(item);
            h.render(&w)
        }
    });
    // 外观先于联网同步读取；未登录和暂时离线的工作台也能使用本机偏好。
    let h = c.clone();
    w.on_save_appearance(move |mode, accent| {
        let Some(w) = h.ui.upgrade() else { return };
        let Some(settings) = crate::personal_appearance::settings(mode, accent.as_str()) else {
            w.set_appearance_error("请输入六位 HEX 颜色，例如 #6755D8".into());
            return;
        };
        if h.tx.send(Request::Appearance(Some(settings))).is_ok() {
            w.set_appearance_pending(true);
            w.set_appearance_error("".into());
        } else {
            w.set_appearance_error("桌面后台已退出，请重新打开".into());
        }
    });
    let _ = c.tx.send(Request::Appearance(None));
    w.set_scope("all".into());
    c.render(&w);
    c.send(&w, Command::Refresh);
    // 兼容历史快捷方式的设置参数，走与右上角齿轮相同的界面与数据读取路径。
    match initial_panel {
        Some("settings") => c.act(&w, "settings"),
        Some("maintenance") => c.maintenance.open(&w),
        _ => {}
    }
    let timer = Timer::default();
    let h = c.clone();
    let last = Cell::new(Instant::now());
    let ready = RefCell::new(marker.take());
    timer.start(TimerMode::Repeated, Duration::from_millis(120), move || {
        let Some(w) = h.ui.upgrade() else { return };
        while let Ok(result) = appearance_rx.try_recv() {
            w.set_appearance_pending(false);
            match result {
                Ok(value) => {
                    crate::personal_appearance::apply(&w, &value);
                    w.set_appearance_error("".into());
                }
                Err(issue) => w.set_appearance_error(issue.message().into()),
            }
        }
        while let Ok(outcome) = maintenance_rx.try_recv() {
            h.maintenance.receive(&w, outcome);
        }
        h.maintenance.poll_logs(&w);
        while let Ok(reply) = replies.try_recv() {
            if reply.completed && !reply.snapshot.hostname.is_empty() {
                if let Some(path) = ready.borrow_mut().take() {
                    use std::io::Write;
                    let _ = std::fs::OpenOptions::new()
                        .create_new(true)
                        .write(true)
                        .open(path)
                        .and_then(|mut f| f.write_all(env!("CARGO_PKG_VERSION").as_bytes()));
                }
            }
            h.receive(&w, reply);
            last.set(Instant::now());
        }
        if last.get().elapsed() >= Duration::from_secs(12)
            && (w.get_mode() == "detail" || w.get_signed_in())
            && h.pending.get() == 0
        {
            let full = matches!(w.get_mode().as_str(), "detail" | "traffic");
            h.send(
                &w,
                if full {
                    Command::Refresh
                } else {
                    Command::Verify
                },
            );
            last.set(Instant::now());
        }
    });
    // 系统窗口创建后再将顶边延伸到页面，按钮复用 Windows 版本的标题栏组件。
    #[cfg(windows)]
    {
        let frame = w.as_weak();
        crate::workspace_caption::attach(w.window(), move |height| {
            if let Some(ui) = frame.upgrade() {
                ui.set_caption_height(height);
            }
        });
    }
    let result = w.run();
    drop(timer);
    drop(c);
    drop(w);
    let _ = worker.join();
    result?;
    Ok(())
}
