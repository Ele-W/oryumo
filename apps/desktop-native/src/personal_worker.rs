//! 串行执行工作台的读写，再将整个快照送回界面线程；编辑表单保留打开时的版本。
use crate::{
    bridge::Bridge,
    maintenance::Outcome,
    personal_data::{self as data, Problem, Snapshot},
    state::Profile,
};
/// 工作台和本机维护共用同一个串行桥接，切换面板时保留账户会话和 Agent 身份。
pub enum Request {
    Workspace(Command),
    Maintenance(crate::state::Action),
    /// 本机外观与资源快照相互独立，离线也可保存。
    Appearance(Option<crate::personal_appearance::Appearance>),
}
use serde_json::{Value, json};
use std::{
    ffi::OsString,
    path::PathBuf,
    sync::mpsc::{Receiver, Sender},
};

/// 后台命令只接受工作台已实现的读取、会话与资源操作。
pub enum Command {
    Refresh,
    /// 用户主动刷新与自动同步共用读取过程，只有主动点击显示完成提示。
    RefreshList,
    /// 表单打开期间仅验证会话，保留正在编辑的内容。
    Verify,
    Login(Profile, String, String, bool),
    Logout,
    Api(&'static str, String, Value),
    Bridge(Value),
    /// 请求仅在当前电脑有效的通用 TCP 入口，不带出会话凭证。
    PrivateAddress(String),
    /// 账号或设备白名单认证后的通用 TCP 入口。
    AccessAddress(String, String),
    // 配置已导入、密钥兑换失败也是有效业务回执，必须将具体结果传回窗口。
    Import,
    CheckUpdate,
    InstallUpdate(String),
    // 空值读取系统现状，有值时显式保存用户选择的启动方式。
    Startup(Option<&'static str>),
}
/// 弹层独立消费回执，保存自启或检查版本后仍停在原来的面板。
#[derive(Clone, Copy, PartialEq)]
pub enum PanelAction {
    Check,
    Install,
    Startup,
}
/// 区分业务动作是否完成与后续同步是否成功，防止用户重复提交。
pub struct Reply {
    pub panel: Option<PanelAction>,
    pub local_address: Option<String>,
    pub snapshot: Snapshot,
    pub error: String,
    pub completed: bool,
    pub synced: bool,
    pub refresh: bool,
    pub manual_refresh: bool,
    /// 已撤销或过期时提示重新登录。
    pub needs_login: bool,
}

/// 会话的生命周期与桥接进程一致，桥接断开后不能继续使用旧账户的快照。
pub fn run(
    agent: PathBuf,
    dir: Option<OsString>,
    rx: Receiver<Request>,
    tx: Sender<Reply>,
    maintenance_tx: Sender<Outcome>,
    appearance_tx: Sender<Result<crate::personal_appearance::Appearance, crate::bridge::Failure>>,
) {
    let mut bridge = None;
    let mut current = Snapshot::default();
    let mut connections = crate::state::Workspace::default();
    for request in rx {
        // 两种界面共用连接，但只有工作台资源操作才触发账户快照刷新。
        let connection = match bridge.as_mut() {
            Some(existing) => Ok(existing),
            None => Bridge::launch(&agent, dir.as_deref()).map(|new| bridge.insert(new)),
        };
        let cmd = match request {
            Request::Workspace(cmd) => cmd,
            Request::Appearance(settings) => {
                let result =
                    connection.and_then(|b| crate::personal_appearance::exchange(b, settings));
                if appearance_tx.send(result).is_err() {
                    break;
                }
                continue;
            }
            Request::Maintenance(action) => {
                if matches!(action, crate::state::Action::Boot) {
                    connections = Default::default();
                }
                let result = connection.and_then(|b| connections.execute(b, action));
                if maintenance_tx
                    .send(Outcome {
                        state: connections.clone(),
                        result,
                    })
                    .is_err()
                {
                    break;
                }
                continue;
            }
        };
        let manual_refresh = matches!(cmd, Command::RefreshList);
        let refreshing = manual_refresh || matches!(cmd, Command::Refresh | Command::Verify);
        let signing_in = matches!(cmd, Command::Login(..));
        let mut needs_login = false;
        let logout = matches!(cmd, Command::Logout);
        let panel = match &cmd {
            Command::CheckUpdate => Some(PanelAction::Check),
            Command::InstallUpdate(_) => Some(PanelAction::Install),
            Command::Startup(_) => Some(PanelAction::Startup),
            _ => None,
        };
        let mut completed = false;
        let mut local_address = None;
        let result = (|| -> Result<Snapshot, Problem> {
            let b = connection?;
            match cmd {
                Command::Startup(choice) => {
                    // 复用 Agent 的系统注册与状态回读逻辑，关闭设置本身不会改写自启。
                    let req = match choice {
                        None => json!({"operation":"startup"}),
                        Some(mode) => {
                            json!({"operation":"save_startup","enabled":mode != "off","mode":if mode == "window" {"window"} else {"background"}})
                        }
                    };
                    current.startup = b.call(req)?;
                    completed = true;
                    return Ok(current.clone());
                }
                Command::CheckUpdate => {
                    let release: Option<crate::state::Release> =
                        b.call(json!({"operation":"check_update"}))?;
                    current.available_version = release.map(|r| r.version).unwrap_or_default();
                    completed = true;
                    return Ok(current.clone());
                }
                Command::InstallUpdate(version) => {
                    // 只交接弹层中用户确认的发行版本，校验、备份和重启沿用现有后台。
                    b.call::<()>(json!({"operation":"install_update","argument":version}))?;
                    completed = true;
                    return Ok(current.clone());
                }
                Command::Refresh | Command::RefreshList => {}
                Command::Verify => {
                    data::request(b, "GET", "/session", Value::Null)?;
                    return Ok(current.clone());
                }
                Command::Login(profile, name, password, remember) => {
                    let (user, policy, capabilities) =
                        data::login(b, &profile, &name, &password, remember)?;
                    current = Snapshot {
                        user,
                        policy,
                        capabilities,
                        profile,
                        hostname: current.hostname.clone(),
                        ..Default::default()
                    };
                }
                Command::Logout => {
                    let _: Value = b.call(json!({"operation":"logout"}))?;
                    current = Snapshot {
                        profile: current.profile.clone(),
                        hostname: current.hostname.clone(),
                        ..Default::default()
                    };
                }
                Command::Api(method, path, body) => {
                    data::request(b, method, &path, body)?;
                }
                Command::PrivateAddress(id) => {
                    local_address =
                        Some(b.call(json!({"operation":"private_endpoint","argument":id}))?);
                }
                Command::AccessAddress(id, source) => {
                    local_address = Some(b.call(
                        json!({"operation":"access_endpoint","argument":id,"server_id":source}),
                    )?);
                }
                Command::Bridge(req) => {
                    // 设备管理返回 HTTP 业务回执，必须检查状态，不能把拒绝授权显示成保存成功。
                    if req["operation"] == "publish_draft" {
                        let id = req["argument"].as_str().unwrap_or_default().to_owned();
                        let outcome: Value = b.call(req)?;
                        if !outcome["draft"].is_null() {
                            let draft: data::Draft =
                                serde_json::from_value(outcome["draft"].clone())?;
                            if let Some(entry) = current
                                .tunnels
                                .iter_mut()
                                .find(|e| e.draft.as_ref().is_some_and(|d| d.request_id == id))
                            {
                                entry.tunnel.version = draft.version;
                                entry.tunnel.name = draft.name.clone();
                                entry.tunnel.target = draft.target.clone();
                                entry.tunnel.enabled = draft.enabled;
                                entry.tunnel.private = draft.private;
                                entry.tunnel.last_error = draft.problem.clone();
                                entry.draft = Some(draft);
                            }
                        }
                        if outcome["published"] != true {
                            return Err(crate::bridge::Failure::Message(
                                outcome["message"]
                                    .as_str()
                                    .unwrap_or("草稿已保留，发布尚未完成")
                                    .to_owned(),
                            )
                            .into());
                        }
                    } else if req["operation"] == "device_request" {
                        data::decode(b.call(req)?)?;
                    } else {
                        let _: Value = b.call(req)?;
                    }
                }
                Command::Import => {
                    let imported: Option<crate::state::Server> =
                        b.call(json!({"operation":"import_config"}))?;
                    if let Some(record) = imported
                        && !record.error.is_empty()
                    {
                        return Err(crate::bridge::Failure::Message(format!(
                            "配置已导入，设备接入失败：{}",
                            record.error
                        ))
                        .into());
                    }
                }
            }
            completed = true;
            data::snapshot(b, &mut current, manual_refresh)
        })();
        let mut synced = false;
        let error;
        match result {
            Ok(next) => {
                current = next;
                synced = current.warning.is_empty();
                error = current.warning.clone();
            }
            Err(issue) => {
                needs_login = issue.expired && !signing_in;
                error = issue.message;
                // 连接失败不能把旧快照的“在线”继续当作当前结果，也不据此撤销有效登录。
                if refreshing {
                    current.stale = true;
                }
                if issue.expired || issue.disconnected || (logout && !completed) {
                    bridge = None;
                    current = Snapshot {
                        profile: current.profile.clone(),
                        hostname: current.hostname.clone(),
                        ..Default::default()
                    };
                    if logout {
                        completed = true;
                    }
                }
            }
        }
        if tx
            .send(Reply {
                panel,
                local_address,
                snapshot: current.clone(),
                error,
                completed,
                synced,
                refresh: refreshing,
                manual_refresh,
                needs_login,
            })
            .is_err()
        {
            break;
        }
    }
}
