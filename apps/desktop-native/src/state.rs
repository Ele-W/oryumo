use crate::bridge::{Bridge, Failure};
use serde::{Deserialize, Serialize};
use serde_json::json;

/// 公开配置不包含设备密钥，后者只在接入动作中短暂传递给原生后台。
#[derive(Clone, Default, Deserialize, PartialEq, Serialize)]
pub struct Profile {
    pub server: String,
    pub bridge: String,
    pub ca: String,
    pub insecure_loopback: bool,
}
/// 启动信息仅包含当前系统用户的公开设置和程序版本。
#[derive(Deserialize)]
pub struct Boot {
    pub profile: Profile,
    pub hostname: String,
    pub version: String,
    pub update: UpdateStatus,
    #[serde(default)]
    pub legacy_binding: bool,
    #[serde(default)]
    pub profile_saved: bool,
}

impl Boot {
    /// 首次新增可继续使用旧版显式保存的参数；全新安装从空白地址和默认 TLS 校验开始。
    fn initial_profile(&self) -> Profile {
        if self.profile_saved {
            self.profile.clone()
        } else {
            Profile::default()
        }
    }
}
#[derive(Deserialize)]
pub struct UpdateStatus {
    pub message: String,
    pub failed: bool,
}
#[derive(Deserialize)]
struct Release {
    version: String,
}

/// 每个服务器的状态与日志来自各自的独立 Agent，不包含长期设备令牌。
#[derive(Clone, Default, Deserialize)]
pub struct Local {
    pub bound: bool,
    pub different_account: bool,
    #[serde(default)]
    pub device_id: String,
    pub running: bool,
    pub connected: bool,
    #[serde(default)]
    pub error: String,
    #[serde(default)]
    pub logs: Vec<LogEntry>,
}
#[derive(Clone, Deserialize)]
pub struct LogEntry {
    pub time: i64,
    #[serde(default)]
    pub display_time: String,
    pub message: String,
}
#[derive(Clone, Deserialize)]
pub struct Server {
    pub id: String,
    pub name: String,
    pub profile: Profile,
    pub status: Local,
    #[serde(default)]
    pub error: String,
}

/// 隧道配置和实际应用回执分别展示，保存成功不会直接显示为运行中。
#[derive(Clone, Deserialize)]
pub struct Tunnel {
    pub id: String,
    pub device_id: String,
    pub name: String,
    pub protocol: String,
    pub target: String,
    pub public_endpoint: String,
    #[serde(default)]
    pub access_url: String,
    pub enabled: bool,
    pub version: i64,
    pub applied_version: i64,
    pub state: String,
    #[serde(default)]
    pub last_error: String,
}
impl Tunnel {
    /// 地址由服务端提供，不根据本机目标拼造公网入口。
    pub fn address(&self) -> &str {
        if self.access_url.is_empty() {
            &self.public_endpoint
        } else {
            &self.access_url
        }
    }
    /// 只有真实连接存在且最新版本生效，才允许打开连接工具。
    pub fn ready(&self, connected: bool) -> bool {
        connected && self.enabled && self.state == "running" && self.version == self.applied_version
    }
    /// 标签优先显示撤销、失败和离线，再核对最新应用版本。
    pub fn state_label(&self, connected: bool) -> &'static str {
        if !self.enabled || self.state == "paused" {
            "已暂停"
        } else if self.state == "device_revoked" {
            "设备已撤销"
        } else if self.state == "apply_failed" {
            "应用失败"
        } else if !connected {
            "等待设备"
        } else if self.ready(connected) {
            "运行中"
        } else {
            "待生效"
        }
    }
}
#[derive(Deserialize)]
struct DeviceWorkspace {
    device_id: String,
    items: Vec<Tunnel>,
    checked_at: i64,
    connected: bool,
}

/// 外观和自启是全局偏好，不因切换服务器而改变。
#[derive(Clone, Deserialize, Serialize)]
pub struct Appearance {
    pub mode: String,
    pub accent: String,
}
impl Default for Appearance {
    fn default() -> Self {
        Self {
            mode: "system".into(),
            accent: String::new(),
        }
    }
}
#[derive(Clone, Deserialize)]
pub struct Startup {
    pub enabled: bool,
    pub mode: String,
    pub supported: bool,
    #[serde(default)]
    pub needs_update: bool,
}
impl Default for Startup {
    fn default() -> Self {
        Self {
            enabled: false,
            mode: "background".into(),
            supported: false,
            needs_update: false,
        }
    }
}

/// 诊断模型只接收可显示和复制的脱敏结果，耗时代表检查用时。
#[derive(Clone, Deserialize)]
pub struct Diagnostic {
    pub id: String,
    pub title: String,
    pub status: String,
    pub message: String,
    pub duration_ms: i64,
}
#[derive(Clone, Deserialize)]
pub struct Report {
    #[serde(default)]
    pub checked_at_text: String,
    pub items: Vec<Diagnostic>,
}

/// 窗口选择只影响当前显示项，后台连接由各服务器独立维护。
#[derive(Clone, Default)]
pub struct Workspace {
    pub profile: Profile,
    pub hostname: String,
    pub version: String,
    pub servers: Vec<Server>,
    pub servers_loaded: bool,
    pub selected: String,
    pub local: Local,
    pub tunnels: Vec<Tunnel>,
    pub checked_at: i64,
    pub workspace_error: String,
    pub appearance: Appearance,
    pub startup: Startup,
    pub system_dark: bool,
    pub report: Option<Report>,
    pub available_version: String,
    pub legacy_binding: bool,
}

/// 联网和落盘动作在工作线程串行执行，界面线程不接触设备凭据文件。
pub enum Action {
    Boot,
    Refresh,
    Select(String),
    Save(Profile),
    // 导入仅传递原生选择动作，文件内容和登记码不进入窗口状态。
    Import,
    Connect {
        profile: Profile,
        key: String,
    },
    Server(String),
    Remove,
    ResetLegacy,
    StopAll,
    Diagnose {
        tunnel_id: String,
        profile: Profile,
    },
    Open {
        tunnel_id: String,
        kind: String,
        user: String,
    },
    Appearance(Appearance),
    Startup {
        enabled: bool,
        mode: String,
    },
    CheckUpdate,
    // 只打开项目主页，窗口不接受任意外部地址。
    OpenRepository,
    InstallUpdate,
}
#[derive(Default)]
pub struct Changes {
    pub notice: String,
    // 部分成功的导入保留已保存参数，同时把接入失败显示为错误反馈。
    pub failed: bool,
    pub clear_key: bool,
    pub quit: bool,
    pub booted: bool,
    pub open_server: bool,
    pub profile_saved: bool,
    pub appearance_saved: bool,
    pub startup_saved: bool,
}

impl Workspace {
    /// 所有资源读取和操作均交给原生接口再次验证，不信任窗口提供的设备身份。
    pub fn execute(&mut self, bridge: &mut Bridge, action: Action) -> Result<Changes, Failure> {
        let mut changes = Changes::default();
        match action {
            Action::Boot => {
                let boot: Boot = bridge.call(json!({"operation":"boot"}))?;
                self.profile = boot.initial_profile();
                self.hostname = boot.hostname;
                self.version = boot.version;
                self.legacy_binding = boot.legacy_binding;
                self.appearance = bridge.call(json!({"operation":"appearance"}))?;
                self.startup = bridge.call(json!({"operation":"startup"}))?;
                self.system_dark = bridge.call(json!({"operation":"system_dark"}))?;
                let restart_error = bridge.call::<()>(json!({"operation":"start_saved"})).err();
                self.refresh(bridge)?;
                // 首屏就绪不等待远端隧道请求，避免弱网拖住更新器的窗口启动确认。
                if let Some(server) = self.servers.first() {
                    self.selected = server.id.clone();
                    self.profile = server.profile.clone();
                    self.local = server.status.clone();
                }
                changes.notice = boot.update.message;
                if let Some(error) = restart_error
                    && changes.notice.is_empty()
                {
                    changes.notice = error.message().into();
                    changes.failed = true;
                }
                if boot.update.failed && changes.notice.is_empty() {
                    changes.notice = "上次更新未完成，请检查更新记录".into();
                }
                changes.booted = true;
            }
            Action::Refresh => {
                self.refresh(bridge)?;
                // 更新查询在 Agent 的独立任务中完成；轮询只同步最近查证的版本。
                let release: Option<Release> = bridge.call(json!({"operation":"poll_update"}))?;
                self.available_version = release.map(|release| release.version).unwrap_or_default();
            }
            Action::Select(id) => {
                self.selected = id;
                self.checked_at = 0;
                self.report = None;
                self.workspace_error.clear();
                self.tunnels.clear();
                if self.selected.is_empty() {
                    // 第一次接入沿用旧版默认参数，追加服务器从空白地址开始，避免误用上一台的地址或证书。
                    self.profile = if self.servers.is_empty() {
                        bridge
                            .call::<Boot>(json!({"operation":"boot"}))?
                            .initial_profile()
                    } else {
                        Profile::default()
                    };
                }
                self.refresh(bridge)?;
                changes.open_server = self.servers.iter().any(|server| server.id == self.selected);
            }
            Action::Save(profile) => {
                // 新条目由后台分配独立标识；编辑已有条目时只按当前标识保存。
                let operation = if self.selected.is_empty() {
                    "create_server"
                } else {
                    "save_profile"
                };
                let saved: Server = bridge.call(
                    json!({"operation":operation,"server_id":self.selected,"profile":profile}),
                )?;
                self.selected = saved.id;
                self.profile = saved.profile;
                self.refresh(bridge)?;
                changes.profile_saved = true;
                changes.notice = "服务器设置已保存".into();
            }
            Action::Connect { profile, key } => {
                // 从偏好设置带着修改后的草稿直接接入时，先把地址保存到选中的记录。
                if !self.selected.is_empty() && self.profile != profile {
                    let _: Server = bridge.call(json!({"operation":"save_profile","server_id":self.selected,"profile":profile}))?;
                }
                let server: Server = bridge.call(json!({"operation":"connect_server","server_id":self.selected,"profile":profile,"key":key.trim()}))?;
                self.selected = server.id.clone();
                let error = server.error.clone();
                self.refresh(bridge)?;
                if !error.is_empty() {
                    return Err(Failure::Message(error));
                }
                changes.clear_key = self.local.bound;
                changes.notice = "设备身份已保存，后台正在连接".into();
            }
            Action::Import => {
                let server: Option<Server> = bridge.call(json!({"operation":"import_config"}))?;
                // 取消系统选择器视为无操作，保留用户原来的选择和草稿。
                if let Some(server) = server {
                    self.selected = server.id.clone();
                    self.profile = server.profile;
                    self.report = None;
                    self.refresh(bridge)?;
                    changes.profile_saved = true;
                    changes.clear_key = true;
                    changes.failed = !server.error.is_empty();
                    changes.notice = if server.error.is_empty() {
                        "配置已导入，设备身份已保存，后台正在连接".into()
                    } else {
                        format!(
                            "配置已导入，接入未完成：{}。排除故障后可重新导入此文件",
                            server.error
                        )
                    };
                }
            }
            Action::Server(operation) => {
                let server: Server = bridge.call(json!({"operation":"server_action","server_id":self.selected,"argument":operation}))?;
                self.refresh(bridge)?;
                if !server.error.is_empty() {
                    return Err(Failure::Message(server.error));
                }
            }
            Action::Remove => {
                bridge.call::<()>(
                    json!({"operation":"remove_server","server_id":self.selected,"confirm":true}),
                )?;
                self.selected.clear();
                self.report = None;
                self.refresh(bridge)?;
                // 删去当前项后回到列表中的第一台；列表为空时恢复初次接入的默认值。
                if let Some(next) = self.servers.first() {
                    self.selected = next.id.clone();
                    self.refresh(bridge)?;
                } else {
                    self.profile = bridge
                        .call::<Boot>(json!({"operation":"boot"}))?
                        .initial_profile();
                }
                changes.clear_key = true;
                changes.notice = "已移除当前服务器的本机身份，其他连接保持运行".into();
            }
            Action::StopAll => {
                bridge.call::<()>(json!({"operation":"stop_all","confirm":true}))?;
                changes.quit = true;
            }
            Action::ResetLegacy => {
                bridge.call::<()>(json!({"operation":"reset","confirm":true}))?;
                self.legacy_binding = false;
                changes.notice = "旧版根目录绑定已重置，各服务器配置保持不变".into();
            }
            Action::Diagnose { tunnel_id, profile } => {
                self.report = Some(bridge.call(json!({"operation":"diagnose","server_id":self.selected,"argument":tunnel_id,"profile":profile}))?);
                changes.notice = "诊断已完成，检查结果可复制".into();
            }
            Action::Open {
                tunnel_id,
                kind,
                user,
            } => {
                bridge.call::<()>(json!({"operation":"open_tunnel","server_id":self.selected,"argument":tunnel_id,"kind":kind,"ssh_user":user}))?;
                changes.notice = "已请求打开连接工具，请在目标应用中完成访问".into();
            }
            Action::Appearance(value) => {
                self.appearance =
                    bridge.call(json!({"operation":"save_appearance","appearance":value}))?;
                changes.appearance_saved = true;
                changes.notice = "外观设置已保存".into();
            }
            Action::Startup { enabled, mode } => {
                self.startup = bridge
                    .call(json!({"operation":"save_startup","enabled":enabled,"mode":mode}))?;
                changes.startup_saved = true;
                changes.notice = "自启设置已保存，下次登录系统时生效".into();
            }
            Action::OpenRepository => {
                bridge.call::<()>(json!({"operation":"open_repository"}))?;
            }
            Action::CheckUpdate => {
                let release: Option<Release> = bridge.call(json!({"operation":"check_update"}))?;
                self.available_version = release.map(|value| value.version).unwrap_or_default();
                changes.notice = if self.available_version.is_empty() {
                    "当前版本已是最新"
                } else {
                    "发现新版本，安装时后台连接会短暂中断"
                }
                .into();
            }
            Action::InstallUpdate => {
                bridge.call::<()>(
                    json!({"operation":"install_update","argument":self.available_version}),
                )?;
                changes.quit = true;
            }
        }
        Ok(changes)
    }

    /// 只查询选中设备的隧道，旧列表读取失败时显式标注，避免把故障当作空列表。
    fn refresh(&mut self, bridge: &mut Bridge) -> Result<(), Failure> {
        self.servers = bridge.call(json!({"operation":"servers"}))?;
        self.servers_loaded = true;
        self.local = Local::default();
        if let Some(server) = self.servers.iter().find(|value| value.id == self.selected) {
            self.profile = server.profile.clone();
            self.local = server.status.clone();
            if !server.error.is_empty() {
                self.local.error = server.error.clone();
            }
            // A stored identity does not mean a live Agent answered the query.
            if self.local.bound && !self.local.different_account && !self.local.device_id.is_empty()
            {
                match bridge.call::<DeviceWorkspace>(
                    json!({"operation":"workspace","server_id":self.selected}),
                ) {
                    Ok(value) => {
                        if value.device_id != self.local.device_id
                            || value
                                .items
                                .iter()
                                .any(|item| item.device_id != value.device_id)
                        {
                            return Err(Failure::Message("工作台设备身份不匹配".into()));
                        }
                        self.tunnels = value.items;
                        self.checked_at = value.checked_at;
                        self.local.connected = self.local.connected && value.connected;
                        self.workspace_error.clear();
                    }
                    Err(error) => {
                        self.workspace_error = error.message().into();
                    }
                }
            } else {
                self.tunnels.clear();
                self.checked_at = 0;
                self.workspace_error.clear();
            }
        } else {
            self.tunnels.clear();
            self.checked_at = 0;
            self.workspace_error.clear();
        }
        if self.appearance.mode == "system" {
            self.system_dark = bridge.call(json!({"operation":"system_dark"}))?;
        }
        Ok(())
    }
}
