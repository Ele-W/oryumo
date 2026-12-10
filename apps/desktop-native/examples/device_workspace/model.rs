//! 桌面原型的账户数据模型。所有写操作仅在本进程内记录，关闭后恢复样例。

/// 加入个人账户的设备；当前电脑和设备在线状态分别记录。
#[derive(Clone)]
pub struct Device {
    pub id: i32,
    pub name: String,
    pub platform: String,
    pub online: bool,
    pub local: bool,
}

/// 一条隧道仅归属一台设备；暂停、目标故障和收藏分别记录。
#[derive(Clone)]
pub struct Tunnel {
    pub id: i32,
    pub device: i32,
    pub name: String,
    pub kind: usize,
    pub target: String,
    pub port: u16,
    pub enabled: bool,
    pub fault: bool,
    pub favorite: bool,
}

/// 用途索引与界面的用途下拉框顺序一致。
pub const KINDS: [&str; 4] = ["WEB", "RDP", "SSH", "TCP"];
/// 为每种用途预填常见目标；用户可以改成设备可达的其他地址。
pub const DEFAULT_TARGETS: [&str; 4] = [
    "127.0.0.1:8080",
    "127.0.0.1:3389",
    "127.0.0.1:22",
    "127.0.0.1:9000",
];

/// 编辑时携带原记录标识，使相同的隧道名称和内网地址可在不同设备间安全复用。
pub struct Draft {
    pub original: Option<i32>,
    pub device: i32,
    pub name: String,
    pub kind: usize,
    pub target: String,
    pub port: String,
}

/// 退出后将账户设备移出工作台，仅在下次演示登录时重新合并。
struct RemoteRecords {
    devices: Vec<Device>,
    tunnels: Vec<Tunnel>,
}

/// 工作台只对当前可见的设备建立索引。远端样例与本机记录在同一进程内模拟同步。
pub struct Account {
    pub devices: Vec<Device>,
    pub tunnels: Vec<Tunnel>,
    pub scope: i32,
    pub filter: usize,
    pub query: String,
    pub selected: i32,
    next_tunnel: i32,
    remote: Option<RemoteRecords>,
}

impl Account {
    /// 这里刻意为不同设备配置同名远程桌面，让评审者能够查验操作归属。
    pub fn demo() -> Self {
        let devices = [
            ("办公笔记本", "Windows 11", true),
            ("办公室主机", "Windows 11", true),
            ("家庭 NAS", "Linux", true),
            ("测试服务器", "Ubuntu 24.04", true),
            ("备用工控机", "Windows 10", false),
        ]
        .into_iter()
        .enumerate()
        .map(|(i, (name, platform, online))| Device {
            id: i as i32 + 1,
            name: name.into(),
            platform: platform.into(),
            online,
            local: i == 0,
        })
        .collect();
        let tunnels = [
            (2, "远程桌面", 1, "127.0.0.1:3389"),
            (2, "设备看板", 0, "192.168.1.20:8080"),
            (3, "文件管理", 0, "127.0.0.1:5000"),
            (1, "本地开发站", 0, "127.0.0.1:5173"),
            (4, "联调接口", 0, "127.0.0.1:8000"),
            (1, "远程桌面", 1, "127.0.0.1:3389"),
            (4, "维护终端", 2, "127.0.0.1:22"),
            (3, "SSH 终端", 2, "127.0.0.1:22"),
            (5, "远程桌面", 1, "127.0.0.1:3389"),
            (2, "串口网关", 3, "192.168.1.18:9000"),
            (3, "媒体服务", 0, "127.0.0.1:8096"),
            (4, "测试数据库", 3, "127.0.0.1:5432"),
        ]
        .into_iter()
        .enumerate()
        .map(|(i, (device, name, kind, target))| Tunnel {
            id: i as i32 + 1,
            device,
            name: name.into(),
            kind,
            target: target.into(),
            port: 31000 + i as u16,
            enabled: !matches!(i, 9 | 11),
            fault: i == 4,
            favorite: matches!(i, 0 | 2),
        })
        .collect();
        Self {
            devices,
            tunnels,
            scope: 0,
            filter: 0,
            query: String::new(),
            selected: 1,
            next_tunnel: 13,
            remote: None,
        }
    }

    /// 启动时只载入本机记录，并把演示账户已有的设备留到登录完成时显示。
    pub fn guest_demo() -> Self {
        let mut workspace = Self::demo();
        workspace.sign_out();
        workspace
    }

    /// 远端记录进入当前工作台后，账户才处于同步完成状态。
    pub fn connected(&self) -> bool {
        self.remote.is_none()
    }

    /// 本机标识不依赖可重命名的设备名称。
    pub fn local_id(&self) -> i32 {
        self.devices
            .iter()
            .find(|d| d.local)
            .expect("演示工作台应包含本机")
            .id
    }

    /// 保留最近修改的远端记录，并即时清除账户范围、搜索与选中项。
    pub fn sign_out(&mut self) {
        if self.remote.is_some() {
            return;
        }
        let local_id = self.local_id();
        let (local_devices, remote_devices) = std::mem::take(&mut self.devices)
            .into_iter()
            .partition(|d| d.local);
        let (local_tunnels, remote_tunnels) = std::mem::take(&mut self.tunnels)
            .into_iter()
            .partition(|t| t.device == local_id);
        self.devices = local_devices;
        self.tunnels = local_tunnels;
        self.remote = Some(RemoteRecords {
            devices: remote_devices,
            tunnels: remote_tunnels,
        });
        self.navigate(0);
    }

    /// 两份记录按设备归属互斥。本机编辑、删除及选中状态保留，重复完成不会重复导入。
    pub fn finish_sign_in(&mut self) {
        if let Some(remote) = self.remote.take() {
            self.devices.extend(remote.devices);
            self.tunnels.extend(remote.tunnels);
            self.tunnels.sort_by_key(|t| t.id);
            self.navigate(0);
        }
    }

    /// 从账户内按稳定标识查找设备，重命名不会影响已有关联。
    pub fn device(&self, id: i32) -> Option<&Device> {
        self.devices.iter().find(|d| d.id == id)
    }
    /// 选中行可能随筛选消失，详情读取允许为空。
    pub fn current(&self) -> Option<&Tunnel> {
        self.tunnels.iter().find(|t| t.id == self.selected)
    }

    /// 优先显示用户主动暂停的隧道；离线和目标异常各给出不同的诊断。
    pub fn state(&self, t: &Tunnel) -> &'static str {
        if !t.enabled {
            "已暂停"
        } else if !self.device(t.device).is_some_and(|d| d.online) {
            "设备离线"
        } else if t.fault {
            "目标异常"
        } else {
            "运行中"
        }
    }

    /// 状态统计基于当前设备或收藏范围，独立于列表的搜索输入。
    pub fn in_scope(&self, t: &Tunnel) -> bool {
        match self.scope {
            0 => true,
            -1 => t.favorite,
            id => t.device == id,
        }
    }
    /// 离线和目标异常共同计入“需关注”，详情中仍分别解释原因。
    pub fn category(&self, t: &Tunnel) -> usize {
        match self.state(t) {
            "运行中" => 1,
            "已暂停" => 2,
            _ => 3,
        }
    }

    /// 名称中允许空格，搜索组合词同时匹配设备、显示名、目标和演示入口。
    pub fn visible(&self, t: &Tunnel) -> bool {
        if !self.in_scope(t) || (self.filter != 0 && self.filter != self.category(t)) {
            return false;
        }
        let owner = self
            .device(t.device)
            .map(|d| d.name.as_str())
            .unwrap_or_default();
        let haystack = format!(
            "{} {} {} {} {}",
            owner,
            t.name,
            KINDS[t.kind],
            t.target,
            t.endpoint()
        )
        .to_lowercase();
        let compact = haystack.replace(' ', "");
        self.query
            .to_lowercase()
            .split_whitespace()
            .all(|word| haystack.contains(word) || compact.contains(word))
    }

    /// 条件变化时保持选中可见的原记录；消失时才选下一条，空列表清空详情。
    pub fn reconcile_selection(&mut self) {
        if !self.current().is_some_and(|t| self.visible(t)) {
            self.selected = self
                .tunnels
                .iter()
                .find(|t| self.visible(t))
                .map_or(0, |t| t.id);
        }
    }
    /// 切换浏览范围时清除上一范围的过滤条件，并选择有效记录。
    pub fn navigate(&mut self, scope: i32) {
        self.scope = scope;
        self.filter = 0;
        self.query.clear();
        self.reconcile_selection();
    }

    /// 编辑保留隧道及设备标识，新建从账户已预留端口之外选择第一个空闲值。
    pub fn save(&mut self, d: Draft) -> Result<(i32, u16), String> {
        let name = d.name.trim();
        if self.device(d.device).is_none() {
            return Err("请先选择所属设备。".into());
        }
        if name.is_empty() || name.chars().count() > 50 {
            return Err("隧道名称需为 1 至 50 个字符。".into());
        }
        if d.kind >= KINDS.len() {
            return Err("请选择有效的用途。".into());
        }
        let target = d.target.trim();
        let valid = target.rsplit_once(':').is_some_and(|(host, port)| {
            !host.is_empty()
                && !host.contains(char::is_whitespace)
                && !host.contains('/')
                && port.parse::<u16>().is_ok_and(|p| p > 0)
        });
        if !valid {
            return Err("请填写主机和端口，例如 127.0.0.1:8080。".into());
        }
        let available = |p: u16| {
            // 所有样例共用演示入口，避免离线创建时覆盖账户已经预留的端口。
            let reserved = self.remote.iter().flat_map(|r| r.tunnels.iter());
            !self
                .tunnels
                .iter()
                .chain(reserved)
                .any(|t| Some(t.id) != d.original && t.port == p)
        };
        let port = if d.port.trim().is_empty() {
            (31000..=31999)
                .find(|&p| available(p))
                .ok_or("演示端口池已满。")?
        } else {
            let p = d
                .port
                .trim()
                .parse::<u16>()
                .ok()
                .filter(|p| (31000..=31999).contains(p))
                .ok_or("指定端口需在 31000–31999 之间。")?;
            if !available(p) {
                return Err("端口已被其他隧道预留，请更换或留空自动分配。".into());
            }
            p
        };
        if let Some(id) = d.original {
            let t = self
                .tunnels
                .iter_mut()
                .find(|t| t.id == id && t.device == d.device)
                .ok_or("原隧道已不存在。")?;
            if t.target != target {
                t.fault = false;
            }
            t.name = name.into();
            t.kind = d.kind;
            t.target = target.into();
            t.port = port;
            return Ok((id, port));
        }
        let id = self.next_tunnel;
        self.next_tunnel += 1;
        self.tunnels.push(Tunnel {
            id,
            device: d.device,
            name: name.into(),
            kind: d.kind,
            target: target.into(),
            port,
            enabled: true,
            fault: false,
            favorite: false,
        });
        Ok((id, port))
    }

    /// 设备名称可重命名，已有隧道仍通过设备标识归属。
    pub fn save_device(&mut self, existing: Option<i32>, name: &str) -> Result<i32, String> {
        let name = name.trim();
        if name.is_empty() || name.chars().count() > 40 {
            return Err("设备名称需为 1 至 40 个字符。".into());
        }
        if let Some(id) = existing {
            let d = self
                .devices
                .iter_mut()
                .find(|d| d.id == id)
                .ok_or("设备已不存在。")?;
            d.name = name.into();
            return Ok(id);
        }
        let id = self.devices.iter().map(|d| d.id).max().unwrap_or(0) + 1;
        self.devices.push(Device {
            id,
            name: name.into(),
            platform: "演示设备".into(),
            online: true,
            local: false,
        });
        Ok(id)
    }
}

impl Tunnel {
    /// 使用保留的无效域名，访问预览只呈现将要连接的目标。
    pub fn endpoint(&self) -> String {
        format!(
            "{}relay.invalid:{}",
            if self.kind == 0 { "http://" } else { "" },
            self.port
        )
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 验证未登录范围、合并和反复登录，覆盖同名隧道及本机删除后被错误恢复的情况。
    #[test]
    fn guest_changes_survive_sign_in_and_sign_out() {
        let mut a = Account::guest_demo();
        assert_eq!((a.devices.len(), a.tunnels.len()), (1, 2));
        a.tunnels.retain(|t| t.id != 4);
        let (id, port) = a
            .save(Draft {
                original: None,
                device: a.local_id(),
                name: "远程桌面".into(),
                kind: 1,
                target: "localhost:3389".into(),
                port: String::new(),
            })
            .unwrap();
        assert_eq!(port, 31003);
        a.finish_sign_in();
        a.finish_sign_in();
        assert_eq!((a.devices.len(), a.tunnels.len()), (5, 12));
        assert!(a.tunnels.iter().all(|t| t.id != 4));
        a.tunnels.iter_mut().find(|t| t.id == 1).unwrap().enabled = false;
        a.navigate(2);
        a.sign_out();
        assert!(a.device(2).is_none());
        assert!(a.tunnels.iter().any(|t| t.id == id));
        a.finish_sign_in();
        assert!(!a.tunnels.iter().find(|t| t.id == 1).unwrap().enabled);
    }

    /// 同名记录按设备和隧道标识隔离，搜索允许组合输入。
    #[test]
    fn same_name_is_scoped() {
        let mut a = Account::demo();
        a.query = "办公笔记本远程桌面".into();
        assert_eq!(a.tunnels.iter().filter(|t| a.visible(t)).count(), 1);
        a.navigate(2);
        a.query = "远程桌面".into();
        a.reconcile_selection();
        assert_eq!(a.current().unwrap().device, 2);
    }

    /// 自动分配考虑其他设备的预留；编辑冲突时不修改任何记录。
    #[test]
    fn reservation_follows_the_tunnel() {
        let mut a = Account::demo();
        let draft = |original, port: &str| Draft {
            original,
            device: 2,
            name: "演示服务".into(),
            kind: 0,
            target: "localhost:8080".into(),
            port: port.into(),
        };
        let (id, port) = a.save(draft(None, "")).unwrap();
        assert_eq!(port, 31012);
        assert!(a.save(draft(Some(id), "31002")).is_err());
        assert_eq!(a.tunnels.iter().find(|t| t.id == id).unwrap().port, port);
    }
}
