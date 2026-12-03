use crate::bridge::{Bridge, Failure};
use serde::{Deserialize, Serialize};
use serde_json::json;

#[derive(Clone, Deserialize, Serialize)]
pub struct Profile {
    pub server: String,
    pub bridge: String,
    pub ca: String,
    pub insecure_loopback: bool,
}

#[derive(Deserialize)]
pub struct Boot {
    pub profile: Profile,
    pub hostname: String,
    pub version: String,
    pub update: UpdateStatus,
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

#[derive(Clone, Deserialize)]
pub struct Session {
    pub user: Account,
    pub policy: Policy,
}

#[derive(Clone, Deserialize)]
pub struct Account {
    pub username: String,
}

#[derive(Clone, Deserialize)]
pub struct Policy {
    pub domain_suffix: String,
    pub port_min: u16,
    pub port_max: u16,
}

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
}

#[derive(Clone, Deserialize)]
pub struct Tunnel {
    pub id: String,
    pub device_id: String,
    pub name: String,
    pub protocol: String,
    pub target: String,
    pub access_url: String,
    pub enabled: bool,
    pub version: i64,
    pub state: String,
    pub last_error: String,
}

#[derive(Deserialize)]
struct Tunnels {
    items: Vec<Tunnel>,
}

#[derive(Clone, Default)]
pub struct Workspace {
    pub session: Option<Session>,
    pub local: Local,
    pub tunnels: Vec<Tunnel>,
}

pub enum Action {
    Boot,
    Login {
        profile: Profile,
        username: String,
        password: String,
    },
    Refresh,
    CheckUpdate,
    InstallUpdate(String),
    Bind(String),
    Local(LocalAction),
    Create {
        name: String,
        target: String,
        endpoint: String,
        http: bool,
    },
    Toggle(String),
    Logout,
    Reset,
}

pub enum LocalAction {
    Start,
    Pause,
    Detach,
    Shutdown,
}

impl LocalAction {
    fn operation(&self) -> &'static str {
        match self {
            Self::Start => "start",
            Self::Pause => "pause",
            Self::Detach => "detach",
            Self::Shutdown => "shutdown",
        }
    }
}

#[derive(Default)]
pub struct Changes {
    pub boot: Option<Boot>,
    pub notice: &'static str,
    pub tunnel_created: bool,
    pub quit: bool,
    pub available_version: Option<String>,
}

impl Workspace {
    pub fn execute(&mut self, bridge: &mut Bridge, action: Action) -> Result<Changes, Failure> {
        let mut changes = Changes::default();
        match action {
            Action::Boot => {
                changes.boot = Some(bridge.call(json!({"operation":"boot"}))?);
            }
            Action::Login {
                profile,
                username,
                password,
            } => {
                *self = Self::default();
                let session = bridge.http(
                    json!({"operation":"login","profile":profile,"username":username.trim(),"password":password}),
                    true,
                )?;
                self.session = Some(session);
                self.refresh(bridge)?;
            }
            Action::Refresh => self.refresh(bridge)?,
            Action::CheckUpdate => {
                let release: Option<Release> = bridge.call(json!({"operation":"check_update"}))?;
                changes.available_version =
                    Some(release.map(|release| release.version).unwrap_or_default());
                changes.notice = if changes.available_version.as_deref() == Some("") {
                    "当前平台暂无更新"
                } else {
                    "请保存正在编辑的配置。安装时后台连接会短暂中断。"
                };
            }
            Action::InstallUpdate(version) => {
                bridge.call::<()>(json!({"operation":"install_update","argument":version}))?;
                changes.quit = true;
            }
            Action::Bind(name) => {
                self.local = bridge.call(json!({"operation":"bind","argument":name.trim()}))?;
                changes.notice = "当前电脑已登记，正在建立连接";
            }
            Action::Local(action) => {
                self.local =
                    bridge.call(json!({"operation":"local","argument":action.operation()}))?;
                if matches!(action, LocalAction::Shutdown) {
                    changes.quit = true;
                } else {
                    self.refresh(bridge)?;
                }
            }
            Action::Create {
                name,
                target,
                endpoint,
                http,
            } => {
                let policy = &self.session.as_ref().ok_or(Failure::SignedOut)?.policy;
                if !self.local.bound || self.local.different_account {
                    return Err(Failure::Message("请先接入当前电脑".into()));
                }
                let endpoint = endpoint.trim();
                let (protocol, port, subdomain) = if http {
                    ("http", 0, endpoint)
                } else {
                    let port = endpoint
                        .parse::<u16>()
                        .ok()
                        .filter(|port| (policy.port_min..=policy.port_max).contains(port))
                        .ok_or_else(|| {
                            Failure::Message(format!(
                                "公开端口须在 {}–{} 之间",
                                policy.port_min, policy.port_max
                            ))
                        })?;
                    ("tcp", port, "")
                };
                let tunnel: Tunnel = bridge.api(
                    "POST",
                    "/tunnels",
                    Some(json!({
                        "device_id":self.local.device_id,"name":name.trim(),"target":target.trim(),
                        "protocol":protocol,"public_port":port,"subdomain":subdomain,"enabled":true
                    })),
                )?;
                self.tunnels.push(tunnel);
                changes.tunnel_created = true;
                changes.notice = "配置已保存";
            }
            Action::Toggle(id) => {
                let tunnel = self
                    .tunnels
                    .iter_mut()
                    .find(|tunnel| tunnel.id == id)
                    .ok_or_else(|| Failure::Message("隧道已变化，请刷新".into()))?;
                let updated = bridge.api(
                    "PATCH",
                    &format!("/tunnels/{id}"),
                    Some(json!({
                        "name":tunnel.name,"target":tunnel.target,
                        "enabled":!tunnel.enabled,"version":tunnel.version
                    })),
                )?;
                *tunnel = updated;
                changes.notice = "已更新隧道启停设置";
            }
            Action::Logout => {
                bridge.call::<()>(json!({"operation":"logout"}))?;
                *self = Self::default();
            }
            Action::Reset => {
                bridge.call::<()>(json!({"operation":"reset","confirm":true}))?;
                self.refresh(bridge)?;
                changes.notice = "已清除本机设备绑定";
            }
        }
        Ok(changes)
    }

    fn refresh(&mut self, bridge: &mut Bridge) -> Result<(), Failure> {
        if self.session.is_none() {
            return Ok(());
        }
        // Check the API session first so an expired login cannot leave old UI data visible.
        let tunnels: Tunnels = bridge.api("GET", "/tunnels", None)?;
        let local: Local = match bridge.call(json!({"operation":"local","argument":"status"})) {
            Ok(value) => value,
            Err(err) => {
                self.local = Local::default();
                self.tunnels.clear();
                return Err(err);
            }
        };
        self.tunnels = if local.bound && !local.different_account {
            tunnels
                .items
                .into_iter()
                .filter(|tunnel| tunnel.device_id == local.device_id)
                .collect()
        } else {
            Vec::new()
        };
        self.local = local;
        Ok(())
    }
}
