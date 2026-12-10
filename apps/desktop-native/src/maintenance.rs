//! 工作台内连接维护。界面只持有公开配置、脱敏日志和诊断结果，身份和网络操作留在 Agent。
use crate::{
    bridge::Failure,
    personal::{Maintenance, Workspace},
    personal_worker::Request,
    state::{self, Action, Changes, Profile},
};
use slint::{ComponentHandle, ModelRc, SharedString, VecModel};
use std::{
    cell::{Cell, RefCell},
    sync::mpsc::Sender,
    time::{Duration, Instant},
};

/// 后台执行完成后发送独立快照，避免界面读取尚未完成的配置切换。
pub struct Outcome {
    pub state: state::Workspace,
    pub result: Result<Changes, Failure>,
}

/// 窗口线程独占选区和表单；轮询日志时保留用户跨页编辑的草稿。
pub struct Panel {
    tx: Sender<Request>,
    state: RefCell<state::Workspace>,
    replace_form: Cell<bool>,
    last_read: Cell<Instant>,
    // 从隧道详情进入时，用资源标识定位诊断对象，不能按同名隧道匹配。
    requested_tunnel: RefCell<Option<String>>,
}

/// 下拉项始终与快照中的连接顺序相同，展示名称不能充当跨设备标识。
fn labels(values: impl Iterator<Item = String>) -> ModelRc<SharedString> {
    ModelRc::new(VecModel::from(
        values.map(SharedString::from).collect::<Vec<_>>(),
    ))
}

impl Panel {
    /// 请求复用工作台串行队列，弹层不再启动第二个客户端。
    pub fn new(tx: Sender<Request>) -> Self {
        Self {
            tx,
            state: Default::default(),
            replace_form: Cell::new(false),
            last_read: Cell::new(Instant::now()),
            requested_tunnel: Default::default(),
        }
    }

    /// 进入时重新读取本机公开配置，不沿用上次打开的密钥或诊断。
    pub fn open(&self, w: &Workspace) {
        self.requested_tunnel.replace(None);
        self.prepare(w);
        self.send(w, Action::Boot, true);
    }

    /// 本机隧道可直接定位到其来源和诊断范围，未绑定的草稿仍单独显示发布状态。
    pub fn open_tunnel(&self, w: &Workspace, source: &str, tunnel: &str) {
        self.prepare(w);
        w.global::<Maintenance>().set_tab(1);
        w.global::<Maintenance>().set_from_tunnel(true);
        self.requested_tunnel.replace(Some(tunnel.to_owned()));
        self.send(
            w,
            Action::Select(if source.is_empty() { "@local" } else { source }.into()),
            true,
        );
    }

    /// 清空上一次操作的私密输入和提示，再在当前窗口打开面板。
    fn prepare(&self, w: &Workspace) {
        let ui = w.global::<Maintenance>();
        ui.set_tab(0);
        ui.set_from_tunnel(false);
        ui.set_key("".into());
        ui.set_confirm("".into());
        ui.set_report("".into());
        ui.set_notice("".into());
        ui.set_ready(false);
        w.set_mode("maintenance".into());
    }

    /// 每次只提交一个命令，防止重复保存和切换过程中将操作发给另一条连接。
    fn send(&self, w: &Workspace, action: Action, replace_form: bool) {
        let ui = w.global::<Maintenance>();
        if ui.get_busy() {
            return;
        }
        if self.tx.send(Request::Maintenance(action)).is_err() {
            ui.set_notice("维护后台已退出，请重新打开客户端。".into());
            return;
        }
        self.replace_form.set(replace_form);
        ui.set_busy(true);
    }

    /// 读取正在编辑的公开参数；设备密钥只在明确点击接入时读取。
    fn profile(ui: &Maintenance<'_>) -> Profile {
        Profile {
            server: ui.get_server().trim().into(),
            bridge: ui.get_bridge().trim().into(),
            ca: ui.get_ca().trim().into(),
            insecure_loopback: ui.get_loopback(),
        }
    }

    /// 配置、诊断和日志共用明确选中的本机连接。未保存的新增草稿不能操作已绑定的根目录设备。
    pub fn dispatch(&self, w: &Workspace, name: &str) {
        let ui = w.global::<Maintenance>();
        if w.get_mode() != "maintenance" || ui.get_busy() {
            return;
        }
        let state = self.state.borrow();
        let action = match name {
            "reload" => Action::Boot,
            "select" => {
                let id = state
                    .servers
                    .get(ui.get_connection_index() as usize)
                    .map(|s| s.id.clone())
                    .unwrap_or_default();
                ui.set_key("".into());
                Action::Select(id)
            }
            "save" => Action::Save(Self::profile(&ui)),
            "enroll" => Action::Connect {
                profile: Self::profile(&ui),
                key: ui.get_key().trim().to_owned(),
            },
            "import" => Action::Import,
            "toggle" if state.local.bound && !state.local.different_account => Action::Server(
                if state.local.running {
                    "pause"
                } else {
                    "start"
                }
                .into(),
            ),
            "remove" if !state.selected.is_empty() && ui.get_confirm() == "remove" => {
                Action::Remove
            }
            "stop-all" if ui.get_confirm() == "stop-all" => Action::StopAll,
            "logs" => Action::RefreshLogs,
            "diagnose" => {
                if state.selected.is_empty()
                    && state.servers.iter().any(|server| server.id == "@local")
                {
                    ui.set_notice("请先保存新增连接，再诊断该连接。".into());
                    return;
                }
                ui.set_report("".into());
                Action::Diagnose {
                    tunnel_id: ui
                        .get_target_index()
                        .checked_sub(1)
                        .and_then(|i| state.tunnels.get(i as usize))
                        .map(|t| t.id.clone())
                        .unwrap_or_default(),
                    profile: Self::profile(&ui),
                }
            }
            "copy" => {
                let text = ui.get_report();
                if !text.is_empty() {
                    ui.set_notice(
                        if arboard::Clipboard::new()
                            .and_then(|mut c| c.set_text(text.as_str()))
                            .is_ok()
                        {
                            "已复制诊断报告".into()
                        } else {
                            "无法写入系统剪贴板".into()
                        },
                    );
                }
                return;
            }
            _ => return,
        };
        ui.set_confirm("".into());
        self.send(w, action, matches!(name, "reload" | "select" | "remove"));
    }

    /// 展示真实回执。刷新失败保留原表单，切换成功才用新连接的参数替换草稿。
    pub fn receive(&self, w: &Workspace, outcome: Outcome) {
        let ui = w.global::<Maintenance>();
        self.last_read.set(Instant::now());
        ui.set_busy(false);
        let previous = self.state.replace(outcome.state);
        let state = self.state.borrow();
        let changed = previous.selected != state.selected;
        let result = outcome.result.as_ref().ok();
        if result.is_some_and(|c| c.quit) {
            let _ = slint::quit_event_loop();
            return;
        }
        if result.is_some() {
            ui.set_ready(true);
        }
        ui.set_connections(labels(
            state
                .servers
                .iter()
                .map(|s| s.name.clone())
                .chain(std::iter::once("新增连接".to_owned())),
        ));
        ui.set_connection_index(
            state
                .servers
                .iter()
                .position(|s| s.id == state.selected)
                .unwrap_or(state.servers.len()) as i32,
        );
        if changed
            || (self.replace_form.get() && result.is_some())
            || result.is_some_and(|c| c.profile_saved || c.clear_key)
        {
            ui.set_server(state.profile.server.as_str().into());
            ui.set_bridge(state.profile.bridge.as_str().into());
            ui.set_ca(state.profile.ca.as_str().into());
            ui.set_loopback(state.profile.insecure_loopback);
            ui.set_key("".into());
            ui.set_targets(labels(
                std::iter::once("全部连接检查".into())
                    .chain(state.tunnels.iter().map(|t| t.name.clone())),
            ));
            ui.set_target_index(0);
        }
        ui.set_existing(!state.selected.is_empty());
        ui.set_bound(state.local.bound || state.selected == "@local");
        ui.set_running(state.local.running);
        ui.set_mismatch(state.local.different_account);
        let status = if state.local.different_account {
            "已有其他身份绑定"
        } else if state.local.connected {
            "在线"
        } else if state.local.running {
            "连接中"
        } else if state.local.bound {
            "已暂停"
        } else {
            "未接入"
        };
        ui.set_status(status.into());
        ui.set_log_error(state.local.error.as_str().into());
        ui.set_logs(labels(state.local.logs.iter().rev().take(50).map(
            |entry| {
                let time = if entry.display_time.is_empty() {
                    entry.time.to_string()
                } else {
                    entry.display_time.clone()
                };
                format!("{time}    {}", entry.message)
            },
        )));
        let report = state
            .report
            .as_ref()
            .map(|report| {
                let mut lines = vec![report.checked_at_text.clone()];
                for item in &report.items {
                    let status = match item.status.as_str() {
                        "passed" => "通过",
                        "failed" => "失败",
                        "warning" => "注意",
                        _ => "未检查",
                    };
                    lines.push(format!(
                        "【{status}】{}  ·  {} ms\n{}",
                        item.title, item.duration_ms, item.message
                    ));
                }
                lines.join("\n\n")
            })
            .unwrap_or_default();
        ui.set_report(report.into());
        match outcome.result {
            Ok(changes) if !changes.notice.is_empty() || self.replace_form.get() => {
                ui.set_notice(changes.notice.into())
            }
            Err(err) => ui.set_notice(err.message().into()),
            _ => {}
        }
        if let Some(id) = self.requested_tunnel.take() {
            if let Some(index) = state.tunnels.iter().position(|t| t.id == id) {
                ui.set_target_index(index as i32 + 1);
            } else {
                ui.set_notice("当前未取得这条隧道的设备回执，可以重新选择诊断范围。".into());
            }
        }
    }

    /// 日志页按五秒轮询本机状态，离开面板或等待确认时停止刷新。
    pub fn poll_logs(&self, w: &Workspace) {
        let ui = w.global::<Maintenance>();
        if w.get_mode() == "maintenance"
            && ui.get_tab() == 2
            && ui.get_ready()
            && !ui.get_busy()
            && self.last_read.get().elapsed() >= Duration::from_secs(5)
        {
            self.send(w, Action::RefreshLogs, false);
        }
    }
}
