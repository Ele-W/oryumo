//! 个人工作台的数据源。网络和设备凭据由 Go 桥接持有，界面只接收真实资源快照。
use crate::{
    bridge::{Bridge, Failure},
    state::{Boot, Profile, Tunnel},
};
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use std::collections::HashSet;

#[derive(Clone, Default, Deserialize)]
pub struct Device {
    /// 分享访问不等于设备所有权，新建和设备设置必须排除共享条目。
    #[serde(default)]
    pub shared: bool,
    /// 整台私密时新隧道自动继承限制。
    #[serde(default)]
    pub private: bool,
    pub id: String,
    pub name: String,
    pub platform: String,
    pub online: bool,
    #[serde(default)]
    pub connection_paused: bool,
    #[serde(default)]
    pub status: String,
}
/// 草稿只包含当前电脑待发布的配置及服务端回执状态。
#[derive(Clone, Deserialize, Serialize)]
pub struct Draft {
    /// 旧草稿缺少此字段时保持原访问策略。
    #[serde(default)]
    pub private: bool,
    pub request_id: String,
    pub device_id: String,
    pub source: String,
    pub name: String,
    pub protocol: String,
    pub target: String,
    pub subdomain: String,
    pub public_port: u16,
    pub enabled: bool,
    pub version: i64,
    pub locked: bool,
    pub problem: String,
}
#[derive(Clone)]
pub struct Entry {
    pub draft: Option<Draft>,
    pub key: String,
    pub owner: String,
    pub source: String,
    pub tunnel: Tunnel,
}
impl Entry {
    /// 白名单只授予使用权，未登录时也只能修改后台确认属于本设备的资源。
    pub fn manageable(&self, signed: bool) -> bool {
        !self.tunnel.shared && (signed || self.draft.is_some() || self.tunnel.device_managed)
    }
    /// TCP 服务按目标端口给出常用工具，未知类型只提供复制入口。
    pub fn kind(&self) -> &'static str {
        match self.tunnel.service_kind.as_str() {
            "RDP" => return "RDP",
            "SSH" => return "SSH",
            "WEB" => return "WEB",
            _ => {}
        }
        if self.tunnel.protocol == "http" {
            return "WEB";
        }
        match self.tunnel.target.rsplit_once(':').map(|(_, p)| p) {
            Some("3389") => "RDP",
            Some("22") => "SSH",
            // 本地网站预设使用 3000，与开发服务器的常用端口一起提供浏览器入口。
            Some("80" | "3000" | "8080" | "5173") => "WEB",
            _ => "TCP",
        }
    }
}
#[derive(Default, Clone, Deserialize)]
pub struct User {
    pub id: String,
    pub username: String,
}
#[derive(Default, Clone, Deserialize)]
pub struct Policy {
    pub port_min: u16,
    pub port_max: u16,
}
/// 未提供能力标记的旧服务端继续支持原有读写，新增操作按各自标记显示。
#[derive(Default, Clone, Deserialize)]
pub struct Capabilities {
    /// 协商通过后才读取共享目录，兼容尚未升级的服务器。
    #[serde(default)]
    pub access_control: bool,
    /// 只有支持访问授权的服务端才显示私密操作。
    #[serde(default)]
    pub private_access: bool,
    /// 服务端分别协商登录设备管理与业务流量计量。
    #[serde(default)]
    pub login_devices: bool,
    #[serde(default)]
    pub traffic: bool,
    #[serde(default)]
    pub device_rename: bool,
    #[serde(default)]
    pub tunnel_delete: bool,
    // 旧服务端继续沿用设备上的收藏与固定端口。
    #[serde(default)]
    pub account_favorites: bool,
    #[serde(default)]
    pub auto_tcp_port: bool,
    #[serde(default)]
    pub local_drafts: bool,
}
#[derive(Default, Deserialize)]
struct Session {
    pub user: User,
    pub policy: Policy,
    #[serde(default)]
    pub capabilities: Capabilities,
}
#[derive(Deserialize)]
struct Items<T> {
    items: Vec<T>,
}
#[derive(Deserialize)]
struct Source {
    server_id: String,
    name: String,
    workspace: LocalWorkspace,
    error: Option<String>,
    #[serde(default)]
    catalog: Catalog,
}
/// 共享目录已由服务端筛选并脱敏，窗口仍明确标记为不可管理。
#[derive(Default, Deserialize)]
struct Catalog {
    #[serde(default, deserialize_with = "empty_catalogue")]
    devices: Vec<Device>,
    #[serde(default, deserialize_with = "empty_catalogue")]
    items: Vec<Tunnel>,
}
/// 兼容后台在离线或旧服务器场景返回的空值，共享目录缺失不会阻塞本机草稿。
fn empty_catalogue<'de, D, T>(deserializer: D) -> Result<Vec<T>, D::Error>
where
    D: serde::Deserializer<'de>,
    T: Deserialize<'de>,
{
    Ok(Option::<Vec<T>>::deserialize(deserializer)?.unwrap_or_default())
}

#[cfg(test)]
mod catalogue_tests {
    use super::Source;
    use serde_json::json;

    /// 真实离线回执含空共享数组和设备错误，必须仍能恢复本设备和草稿上下文。
    #[test]
    fn offline_source_keeps_device_context() {
        let source: Source = serde_json::from_value(json!({
            "server_id":"site-a", "name":"现场设备",
            "workspace":{"device_id":"bound-device","items":null,"connected":false},
            "catalog":{"devices":null,"items":null},"error":"服务器暂时离线"
        }))
        .expect("离线来源仍应可读取");
        assert_eq!(source.workspace.device_id, "bound-device");
        assert!(source.catalog.devices.is_empty() && source.catalog.items.is_empty());
        assert_eq!(source.error.as_deref(), Some("服务器暂时离线"));
    }
}
#[derive(Deserialize)]
struct LocalWorkspace {
    #[serde(default)]
    management: bool,
    device_id: String,
    items: Option<Vec<Tunnel>>,
    connected: bool,
}
/// 安全展示标识用于指定会话，本机用独立字段标注。
#[derive(Default, Clone, Deserialize)]
pub struct LoginSession {
    pub id: String,
    pub name: String,
    pub current: bool,
}
/// 只统计转发成功的业务字节，方向以访问者为准。
#[derive(Clone, Default, Deserialize)]
pub struct ByteCount {
    pub upload: u64,
    pub download: u64,
}
#[derive(Clone, Deserialize)]
pub struct TrafficItem {
    pub name: String,
    pub device: String,
    #[serde(flatten)]
    pub bytes: ByteCount,
}
/// 用同一份账户快照展示北京时间的今日合计和分隧道累计。
#[derive(Clone, Default, Deserialize)]
pub struct TrafficReport {
    pub day: String,
    pub today: ByteCount,
    pub total: ByteCount,
    pub items: Vec<TrafficItem>,
}
impl TrafficReport {
    pub fn summary(&self) -> String {
        // 使用二进制单位，在较小流量下保留精确的字节数。
        fn size(n: u64) -> String {
            let units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"];
            let mut value = n as f64;
            let mut index = 0;
            while value >= 1024.0 && index + 1 < units.len() {
                value /= 1024.0;
                index += 1;
            }
            if index == 0 {
                format!("{n} B")
            } else {
                format!("{value:.1} {}", units[index])
            }
        }
        let amounts =
            |b: &ByteCount| format!("上传 {}    下载 {}", size(b.upload), size(b.download));
        let mut lines = vec![
            format!("今日 · {}（北京时间）", self.day),
            amounts(&self.today),
            String::new(),
            "累计".into(),
            amounts(&self.total),
            String::new(),
            "隧道明细 · 累计".into(),
        ];
        if self.items.is_empty() {
            lines.push("尚无转发流量".into());
        }
        for item in &self.items {
            lines.push(format!(
                "{} / {}\n{}",
                item.device,
                item.name,
                amounts(&item.bytes)
            ));
        }
        lines.join("\n")
    }
}
#[derive(Default, Clone)]
pub struct Snapshot {
    /// 云端刷新失败时保留上次资源，但设备在线状态必须标为尚未确认。
    pub stale: bool,
    /// 账号会话与现场 Agent 独立，撤销会话不影响现场设备。
    pub logins: Vec<LoginSession>,
    /// 随当前账户一并替换，退出时清空流量明细。
    pub traffic: TrafficReport,
    // 系统启动配置在打开偏好设置时读取，日常的隧道轮询沿用最近一次结果。
    pub startup: crate::state::Startup,
    // 标题栏仅展示桥接进程已检查到的版本，账户同步不会触发安装。
    pub available_version: String,
    pub devices: Vec<Device>,
    pub tunnels: Vec<Entry>,
    pub favorites: HashSet<String>,
    // 仅在当前登录会话首次成功同步时导入已有本地收藏。
    pub favorites_imported: bool,
    pub user: User,
    pub policy: Policy,
    pub capabilities: Capabilities,
    pub profile: Profile,
    pub hostname: String,
    pub warning: String,
}
#[derive(Deserialize)]
pub(crate) struct Response {
    status: u16,
    body: String,
}

/// 请求失败保留 HTTP 状态，只有服务端明确拒绝会话时才清除账户身份。
pub struct Problem {
    pub expired: bool,
    pub disconnected: bool,
    pub message: String,
}
impl From<Failure> for Problem {
    fn from(e: Failure) -> Self {
        Self {
            expired: false,
            disconnected: matches!(e, Failure::Connection),
            message: e.message().into(),
        }
    }
}
impl From<serde_json::Error> for Problem {
    fn from(_: serde_json::Error) -> Self {
        Self {
            expired: false,
            disconnected: false,
            message: "服务端返回的数据格式不正确".into(),
        }
    }
}
/// 解析统一响应，保留服务端业务错误；无正文的成功写操作直接返回。
pub(crate) fn decode(r: Response) -> Result<Value, Problem> {
    if !(200..300).contains(&r.status) {
        let body = serde_json::from_str::<Value>(&r.body).unwrap_or_default();
        return Err(Problem {
            expired: r.status == 401,
            disconnected: false,
            message: body
                .pointer("/error/message")
                .and_then(Value::as_str)
                .map(String::from)
                .unwrap_or_else(|| format!("服务器返回 HTTP {}", r.status)),
        });
    }
    if r.status == 204 {
        return Ok(Value::Null);
    }
    Ok(serde_json::from_str(&r.body)?)
}
/// 所有账户读写复用经过白名单、Cookie 和 CSRF 校验的桥接接口。
pub fn request(
    bridge: &mut Bridge,
    method: &str,
    path: &str,
    body: Value,
) -> Result<Value, Problem> {
    let mut req = json!({"operation":"request","method":method,"path":path});
    if !body.is_null() {
        req["body"] = body
    }
    decode(bridge.call(req)?)
}
/// 验证身份后读取该服务端的端口策略及工作台能力。
pub fn login(
    bridge: &mut Bridge,
    profile: &Profile,
    name: &str,
    password: &str,
    remember: bool,
) -> Result<(User, Policy, Capabilities), Problem> {
    let session: Session = serde_json::from_value(decode(bridge.call(
        json!({"operation":"personal_login","profile":profile,"username":name,"password":password,"enabled":remember}),
    )?)?)?;
    Ok((session.user, session.policy, session.capabilities))
}

/// 一次刷新先收集完整结果再替换界面，避免设备与隧道来自不同的刷新轮次。
pub fn snapshot(
    bridge: &mut Bridge,
    base: &mut Snapshot,
    reconnect: bool,
) -> Result<Snapshot, Problem> {
    if base.hostname.is_empty() {
        let boot: Boot = bridge.call(json!({"operation":"boot"}))?;
        if base.user.id.is_empty() && boot.profile_saved {
            base.profile = boot.profile;
        }
        base.hostname = boot.hostname;
    }
    // 先恢复独立设备后台，即使账号会话的在线校验失败，反向连接仍然应当尝试恢复。
    let sources: Option<Vec<Source>> =
        bridge.call(json!({"operation":"local_sources","enabled":reconnect}))?;
    let sources = sources.unwrap_or_default();
    // 只有服务端重新确认票据后才加载个人数据，离线时保留凭据以便重试。
    if base.user.id.is_empty() {
        #[derive(Deserialize)]
        struct Restored {
            profile: Profile,
            response: Response,
        }
        if let Some(saved) =
            bridge.call::<Option<Restored>>(json!({"operation":"personal_restore"}))?
        {
            base.profile = saved.profile;
            let session: Session = serde_json::from_value(decode(saved.response)?)?;
            base.user = session.user;
            base.policy = session.policy;
            base.capabilities = session.capabilities;
        }
    }
    let mut s = Snapshot {
        startup: base.startup.clone(),
        user: base.user.clone(),
        policy: base.policy.clone(),
        capabilities: base.capabilities.clone(),
        profile: base.profile.clone(),
        hostname: base.hostname.clone(),
        ..Default::default()
    };
    // 登录只控制账号资源读取；本机连接失败按来源保留，不能被成功读取的云端列表掩盖。
    for source in &sources {
        if let Some(error) = &source.error {
            if !s.warning.is_empty() {
                s.warning.push('\n');
            }
            s.warning.push_str(&format!("{}：{}", source.name, error));
        }
    }
    // 先提交可发布的草稿，再读取远端隧道；同一帧即可显示服务端分配的真实入口。
    let drafts: Vec<Draft> =
        bridge.call(json!({"operation":"drafts","enabled":s.capabilities.local_drafts,"confirm":s.capabilities.private_access}))?;
    if s.user.id.is_empty() {
        for src in sources {
            let owner = format!("local/{}/{}", src.server_id, src.workspace.device_id);
            s.devices.push(Device {
                id: owner.clone(),
                name: src.name,
                platform: std::env::consts::OS.into(),
                online: src.workspace.connected,
                ..Default::default()
            });
            for mut t in src.workspace.items.unwrap_or_default() {
                t.device_managed = src.workspace.management;
                s.tunnels.push(Entry {
                    draft: None,
                    key: format!("{}/{}", src.server_id, t.id),
                    owner: owner.clone(),
                    source: src.server_id.clone(),
                    tunnel: t,
                });
            }
            // 同一来源的共享条目去重合并，设备主键保留来源防止不同服务器串台。
            for d in src.catalog.devices {
                let shared_owner = format!("local/{}/{}", src.server_id, d.id);
                if !s.devices.iter().any(|item| item.id == shared_owner) {
                    s.devices.push(Device {
                        id: shared_owner,
                        ..d
                    });
                }
            }
            for t in src.catalog.items {
                let key = format!("{}/{}", src.server_id, t.id);
                if !s.tunnels.iter().any(|entry| entry.key == key) {
                    s.tunnels.push(Entry {
                        draft: None,
                        key,
                        owner: format!("local/{}/{}", src.server_id, t.device_id),
                        source: src.server_id.clone(),
                        tunnel: t,
                    });
                }
            }
        }
        if s.devices.is_empty() {
            s.devices.push(Device {
                id: "local/unbound".into(),
                name: s.hostname.clone(),
                platform: std::env::consts::OS.into(),
                status: "unbound".into(),
                ..Default::default()
            });
        }
    } else {
        let devices: Items<Device> =
            serde_json::from_value(request(bridge, "GET", "/devices", Value::Null)?)?;
        let tunnels: Items<Tunnel> =
            serde_json::from_value(request(bridge, "GET", "/tunnels", Value::Null)?)?;
        s.devices = devices.items;
        if s.capabilities.traffic {
            s.traffic = serde_json::from_value(request(bridge, "GET", "/traffic", Value::Null)?)?;
        }
        if s.capabilities.login_devices || s.capabilities.private_access {
            let logins: Items<LoginSession> =
                serde_json::from_value(request(bridge, "GET", "/logins", Value::Null)?)?;
            s.logins = logins.items;
        }
        for t in tunnels.items {
            if s.devices.iter().any(|d| d.id == t.device_id) {
                s.tunnels.push(Entry {
                    draft: None,
                    key: t.id.clone(),
                    owner: t.device_id.clone(),
                    source: String::new(),
                    tunnel: t,
                })
            }
        }
        // 账号共享资源与本人管理列表分开读取，共享条目只提供使用入口。
        if s.capabilities.access_control {
            let catalog: Catalog =
                serde_json::from_value(request(bridge, "GET", "/shared/catalog", Value::Null)?)?;
            for d in catalog.devices {
                if !s.devices.iter().any(|item| item.id == d.id) {
                    s.devices.push(d);
                }
            }
            for t in catalog.items {
                if !s.tunnels.iter().any(|entry| entry.key == t.id) {
                    s.tunnels.push(Entry {
                        draft: None,
                        key: t.id.clone(),
                        owner: t.device_id.clone(),
                        source: String::new(),
                        tunnel: t,
                    });
                }
            }
        }
    }
    for draft in drafts {
        let owner = if draft.device_id.is_empty() {
            "local/unbound".to_owned()
        } else if s.user.id.is_empty() {
            format!("local/{}/{}", draft.source, draft.device_id)
        } else {
            draft.device_id.clone()
        };
        if !s.devices.iter().any(|d| d.id == owner) {
            if !draft.device_id.is_empty() {
                continue;
            }
            s.devices.push(Device {
                id: owner.clone(),
                name: s.hostname.clone(),
                platform: std::env::consts::OS.into(),
                status: "unbound".into(),
                ..Default::default()
            });
        }
        let problem = if !draft.problem.is_empty() {
            draft.problem.clone()
        } else if draft.locked {
            "等待发布回执，稍后自动重试".into()
        } else if s.user.id.is_empty() {
            "设备接入后自动发布，无需登录账号".into()
        } else if !s.capabilities.local_drafts {
            "服务端升级后自动发布".into()
        } else {
            "接入这台电脑后自动发布".into()
        };
        if !draft.problem.is_empty() {
            s.warning
                .push_str(&format!("{}：{}  ", draft.name, draft.problem));
        }
        let tunnel = Tunnel {
            access_controlled: false,
            shared: false,
            service_kind: String::new(),
            device_managed: false,
            id: draft.request_id.clone(),
            private: draft.private,
            device_id: draft.device_id.clone(),
            name: draft.name.clone(),
            protocol: draft.protocol.clone(),
            target: draft.target.clone(),
            public_endpoint: String::new(),
            access_url: String::new(),
            enabled: draft.enabled,
            version: draft.version,
            applied_version: 0,
            state: "local_draft".into(),
            last_error: problem,
        };
        s.tunnels.push(Entry {
            key: format!("draft/{}", draft.request_id),
            owner,
            source: draft.source.clone(),
            tunnel,
            draft: Some(draft),
        });
    }
    let release: Option<crate::state::Release> = bridge.call(json!({"operation":"poll_update"}))?;
    s.available_version = release.map(|r| r.version).unwrap_or_default();
    if s.capabilities.account_favorites && !s.user.id.is_empty() {
        if !base.favorites_imported {
            let seeds: HashSet<String> = bridge.call(json!({"operation":"favorite_seeds"}))?;
            // 服务端只收到本次账户清单内的标识，旧标记无法恢复其他设备已取消的收藏。
            for e in s.tunnels.iter().filter(|e| seeds.contains(&e.key)) {
                request(
                    bridge,
                    "PATCH",
                    &format!("/tunnels/{}/favorite", e.key),
                    json!({"enabled":true,"if_unset":true}),
                )?;
            }
        }
        s.favorites_imported = true;
        let list: Items<String> =
            serde_json::from_value(request(bridge, "GET", "/favorites", Value::Null)?)?;
        s.favorites = list.items.into_iter().collect();
    } else {
        s.favorites = bridge.call(json!({"operation":"favorites"}))?;
    }
    Ok(s)
}
