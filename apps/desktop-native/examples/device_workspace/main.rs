//! 独立的桌面交互样例。复用正式程序的 Slint 组件，不启动 Agent、联网或读写正式账户。
#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

mod model;
// 演示窗口复用正式版的 Windows 标题栏及其全部系统行为。
#[cfg(windows)]
#[path = "../../src/workspace_caption.rs"]
mod workspace_caption;

use model::{Account, DEFAULT_TARGETS, Draft, KINDS};
use slint::{Color, ComponentHandle, ModelRc, SharedString, VecModel};
use std::{cell::RefCell, rc::Rc};

// 仅在该独立原型中为输入框、下拉框和滚动条选择统一的桌面控件风格。
slint::slint! {
    #[style = "cupertino"]
    #[edition = "1.19"]
    export { Workspace, DeviceItem, TunnelItem } from "workspace.slint";
}

/// 窗口回调只持有弱窗口引用，关闭原型后可完整释放账户与样例数据。
struct Controller {
    account: RefCell<Account>,
    window: slint::Weak<Workspace>,
    // 定时器归窗口所有，取消登录或关闭窗口会取消未完成的演示同步。
    sync_timer: slint::Timer,
}

/// 将视图快照交给 Slint，模型按稳定标识选择记录，不依赖排序或行号。
fn rows<T: Clone + 'static>(items: Vec<T>) -> ModelRc<T> {
    Rc::new(VecModel::from(items)).into()
}

/// 状态的文字与颜色同时呈现，方便在列表和详情之间对照。
fn tone(state: &str) -> Color {
    let (r, g, b) = match state {
        "运行中" => (30, 121, 92),
        "目标异常" => (166, 93, 27),
        "设备离线" => (136, 87, 115),
        _ => (99, 100, 121),
    };
    Color::from_rgb_u8(r, g, b)
}

impl Controller {
    /// 在同一轮刷新中同步设备数、状态统计、当前列表和详情，避免操作其他设备的同名隧道。
    fn refresh(&self) {
        let Some(ui) = self.window.upgrade() else {
            return;
        };
        let mut a = self.account.borrow_mut();
        a.reconcile_selection();
        let devices = a
            .devices
            .iter()
            .map(|d| DeviceItem {
                id: d.id,
                name: d.name.as_str().into(),
                detail: format!(
                    "{} · {}",
                    if d.local {
                        "本机"
                    } else if d.online {
                        "在线"
                    } else {
                        "离线"
                    },
                    d.platform
                )
                .into(),
                online: d.online,
                total: a.tunnels.iter().filter(|t| t.device == d.id).count() as i32,
            })
            .collect();
        let mut counts = [0; 4];
        let mut visible = Vec::new();
        let mut selected = TunnelItem::default();
        for t in a.tunnels.iter().filter(|t| a.in_scope(t)) {
            counts[0] += 1;
            counts[a.category(t)] += 1;
            if !a.visible(t) {
                continue;
            }
            let state = a.state(t);
            let row = TunnelItem {
                id: t.id,
                name: t.name.as_str().into(),
                device: a.device(t.device).unwrap().name.as_str().into(),
                kind: KINDS[t.kind].into(),
                status: state.into(),
                tone: tone(state),
                target: t.target.as_str().into(),
                endpoint: t.endpoint().into(),
                favorite: t.favorite,
            };
            if t.id == a.selected {
                selected = row.clone();
            }
            visible.push(row);
        }
        let heading = match a.scope {
            0 if !a.connected() => "这台电脑",
            0 => "我的连接",
            -1 => "我的收藏",
            id => a.device(id).map_or("我的设备", |d| d.name.as_str()),
        };
        ui.set_heading(heading.into());
        ui.set_signed_in(a.connected());
        ui.set_account_note(
            format!(
                "{} / {} 台设备在线",
                a.devices.iter().filter(|d| d.online).count(),
                a.devices.len()
            )
            .into(),
        );
        ui.set_result_count(format!("{} 条", visible.len()).into());
        ui.set_filter_index(a.filter as i32);
        ui.set_query(a.query.as_str().into());
        ui.set_total(a.tunnels.len() as i32);
        ui.set_scope(a.scope);
        ui.set_favorites(a.tunnels.iter().filter(|t| t.favorite).count() as i32);
        ui.set_filters(rows(
            ["全部", "运行中", "已暂停", "需关注"]
                .into_iter()
                .zip(counts)
                .map(|(n, c)| format!("{n} {c}").into())
                .collect(),
        ));
        let options = std::iter::once(SharedString::from("请选择设备"))
            .chain(
                a.devices
                    .iter()
                    .map(|d| SharedString::from(d.name.as_str())),
            )
            .collect();
        ui.set_options(rows(options));
        ui.set_devices(rows(devices));
        ui.set_tunnels(rows(visible));
        ui.set_selected(selected);
    }

    /// 切换范围或筛选后关闭旧详情表单，停止沿用另一个设备的编辑草稿。
    fn browse(&self, change: impl FnOnce(&mut Account)) {
        change(&mut self.account.borrow_mut());
        if let Some(ui) = self.window.upgrade() {
            ui.set_mode("detail".into());
            ui.set_error("".into());
        }
        self.refresh();
    }

    /// 从单台设备发起新建时固定归属，在全账户范围则需要显式选设备。
    fn form(&self, ui: &Workspace, mode: &str) {
        let a = self.account.borrow();
        ui.set_error("".into());
        ui.set_mode(mode.into());
        ui.set_form_kind(0);
        ui.set_form_name("".into());
        ui.set_form_target(DEFAULT_TARGETS[0].into());
        ui.set_form_port("".into());
        let mut device = if !a.connected() {
            a.local_id()
        } else {
            a.scope
        };
        if mode == "edit" {
            if let Some(t) = a.current() {
                device = t.device;
                ui.set_form_name(t.name.as_str().into());
                ui.set_form_kind(t.kind as i32);
                ui.set_form_target(t.target.as_str().into());
                ui.set_form_port(t.port.to_string().into());
            }
        } else if mode == "rename" {
            if let Some(d) = a.device(device) {
                ui.set_form_name(d.name.as_str().into());
            }
        }
        ui.set_form_device(
            a.devices
                .iter()
                .position(|d| d.id == device)
                .map_or(0, |i| i as i32 + 1),
        );
    }

    /// 提交表单前读取目标标识，校验失败保留输入；成功后重新定位到对应设备和记录。
    fn save(&self) {
        let Some(ui) = self.window.upgrade() else {
            return;
        };
        let mode = ui.get_mode();
        let mut a = self.account.borrow_mut();
        if mode == "device" || mode == "rename" {
            let original = (mode == "rename").then_some(a.scope);
            let name = ui.get_form_name();
            match a.save_device(original, &name) {
                Ok(id) => {
                    a.navigate(id);
                    ui.set_feedback(
                        format!(
                            "{} · {}",
                            name,
                            if original.is_some() {
                                "设备名称已更新"
                            } else {
                                "已模拟接入，可新建第一条隧道"
                            }
                        )
                        .into(),
                    );
                }
                Err(error) => {
                    ui.set_error(error.into());
                    return;
                }
            }
        } else if mode == "new" || mode == "edit" {
            let device = if mode == "edit" {
                a.current().map_or(0, |t| t.device)
            } else if !a.connected() {
                a.local_id()
            } else if a.scope > 0 {
                a.scope
            } else {
                ui.get_form_device()
                    .checked_sub(1)
                    .and_then(|i| a.devices.get(i as usize))
                    .map_or(0, |d| d.id)
            };
            let draft = Draft {
                original: (mode == "edit").then_some(a.selected),
                device,
                name: ui.get_form_name().to_string(),
                kind: ui.get_form_kind() as usize,
                target: ui.get_form_target().to_string(),
                port: ui.get_form_port().to_string(),
            };
            match a.save(draft) {
                Ok((id, port)) => {
                    a.navigate(device);
                    a.selected = id;
                    ui.set_feedback(
                        format!(
                            "{} · 已保存隧道，公开端口 {}",
                            a.device(device).unwrap().name,
                            port
                        )
                        .into(),
                    );
                }
                Err(error) => {
                    ui.set_error(error.into());
                    return;
                }
            }
        }
        drop(a);
        ui.set_mode("detail".into());
        self.refresh();
    }

    /// 登录授权与同步合用一次操作。取消会停止计时，旧回调不会重新打开账户。
    fn start_sync(self: &Rc<Self>, ui: &Workspace) {
        if self.account.borrow().connected() || ui.get_mode() != "login" {
            return;
        }
        ui.set_mode("sync".into());
        let pending = Rc::downgrade(self);
        self.sync_timer.start(
            slint::TimerMode::SingleShot,
            std::time::Duration::from_millis(1200),
            move || {
                let Some(controller) = pending.upgrade() else {
                    return;
                };
                let Some(ui) = controller.window.upgrade() else {
                    return;
                };
                if ui.get_mode() != "sync" {
                    return;
                }
                controller.account.borrow_mut().finish_sign_in();
                ui.set_mode("detail".into());
                ui.set_feedback("本机与账户的设备、隧道已合并".into());
                controller.refresh();
            },
        );
    }

    /// 账户操作独立于所选记录，空列表时也可以登录、退出或接入设备。
    fn act(self: &Rc<Self>, action: &str) {
        let Some(ui) = self.window.upgrade() else {
            return;
        };
        match action {
            // 独立原型展示更新入口，但实际安装由正式客户端及其校验后的发行包完成。
            "update" if ui.get_mode() == "detail" => {
                ui.set_report("当前运行的是交互原型。正式客户端在此检查并安装软件更新。".into());
                ui.set_mode("update".into());
                return;
            }
            "repository" if ui.get_mode() == "detail" => {
                if !open_project_page() {
                    ui.set_feedback("无法打开默认浏览器".into());
                }
                return;
            }
            // 齿轮在本机模式和账户模式均可打开原型的视图设置。
            "settings" if ui.get_mode() == "detail" => {
                ui.set_mode("settings".into());
                return;
            }
            "account" => {
                ui.set_mode(
                    if self.account.borrow().connected() {
                        "account"
                    } else {
                        "login"
                    }
                    .into(),
                );
                return;
            }
            "sign-in" => {
                self.start_sync(&ui);
                return;
            }
            "sign-out" if ui.get_mode() == "account" => {
                self.account.borrow_mut().sign_out();
                ui.set_mode("detail".into());
                ui.set_feedback("已退出账户，本机隧道可继续使用".into());
                self.refresh();
                return;
            }
            "device" if !self.account.borrow().connected() => {
                ui.set_mode("login".into());
                return;
            }
            "new" | "edit" | "device" | "rename" => {
                self.form(&ui, action);
                return;
            }
            "back" => {
                self.sync_timer.stop();
                ui.set_mode("detail".into());
                ui.set_error("".into());
                return;
            }
            _ => {}
        }
        let mut a = self.account.borrow_mut();
        let Some(t) = a.current().cloned() else {
            return;
        };
        let owner = a.device(t.device).unwrap().name.clone();
        let state = a.state(&t);
        match action {
            "toggle" => {
                a.tunnels.iter_mut().find(|x| x.id == t.id).unwrap().enabled = !t.enabled;
                ui.set_feedback(
                    format!(
                        "{} / {} · {}",
                        owner,
                        t.name,
                        if t.enabled {
                            "已暂停此隧道"
                        } else {
                            "已恢复启用"
                        }
                    )
                    .into(),
                );
            }
            "favorite" => {
                a.tunnels
                    .iter_mut()
                    .find(|x| x.id == t.id)
                    .unwrap()
                    .favorite = !t.favorite;
                ui.set_feedback(
                    format!(
                        "{} / {} · {}",
                        owner,
                        t.name,
                        if t.favorite {
                            "已取消收藏"
                        } else {
                            "已加入收藏"
                        }
                    )
                    .into(),
                );
            }
            "open" => {
                ui.set_mode("open".into());
                ui.set_report(format!("访问入口\n{}\n\n所属设备\n{}\n\n设备侧目标\n{}\n\n本次为连接预览，不会启动真实远程会话。",t.endpoint(),owner,t.target).into());
            }
            "diagnose" => {
                let device = a.device(t.device).unwrap();
                let target = match state {
                    "运行中" => "演示端口检查通过",
                    "已暂停" => "检查已跳过，隧道已暂停",
                    "设备离线" => "未检测，等待设备上线",
                    _ => "演示端口无响应，请检查目标服务",
                };
                ui.set_mode("diagnose".into());
                ui.set_report(format!("所属设备  ·  {}\n\n设备连接  ·  {}\n\n隧道状态  ·  {}\n\n目标地址  ·  {}\n\n目标检查  ·  {}",owner,if device.online{"在线"}else{"离线"},state,t.target,target).into());
            }
            "delete" => {
                ui.set_mode("delete".into());
                ui.set_report(
                    format!(
                        "将移除“{}”下的这条演示隧道，并释放端口 {}。其他隧道继续保留。",
                        owner, t.port
                    )
                    .into(),
                );
            }
            "confirm-delete" if ui.get_mode() == "delete" => {
                a.tunnels.retain(|x| x.id != t.id);
                ui.set_mode("detail".into());
                ui.set_feedback(
                    format!("{} / {} · 已删除并释放端口 {}", owner, t.name, t.port).into(),
                );
            }
            _ => return,
        }
        drop(a);
        self.refresh();
    }
}

/// 将包元数据中的固定项目地址交给默认浏览器，原型不需要账户或后台进程。
fn open_project_page() -> bool {
    const URL: &str = env!("CARGO_PKG_REPOSITORY");
    #[cfg(windows)]
    {
        let url: Vec<u16> = URL.encode_utf16().chain(Some(0)).collect();
        // 安全性：文件参数是固定的、以零结尾的 UTF-16 地址，系统在调用期间读取它。
        unsafe {
            (windows_sys::Win32::UI::Shell::ShellExecuteW(
                std::ptr::null_mut(),
                std::ptr::null(),
                url.as_ptr(),
                std::ptr::null(),
                std::ptr::null(),
                windows_sys::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL,
            ) as isize)
                > 32
        }
    }
    #[cfg(not(windows))]
    {
        let opener = if cfg!(target_os = "macos") {
            "open"
        } else {
            "xdg-open"
        };
        std::process::Command::new(opener).arg(URL).spawn().is_ok()
    }
}

/// 将原生控件绑定到账户状态。切换用途时只替换模板默认目标，保留自定义输入。
fn main() -> Result<(), slint::PlatformError> {
    let ui = Workspace::new()?;
    ui.set_app_version(env!("CARGO_PKG_VERSION").into());
    ui.on_close_window(|| {
        let _ = slint::quit_event_loop();
    });
    let c = Rc::new(Controller {
        account: RefCell::new(Account::guest_demo()),
        window: ui.as_weak(),
        sync_timer: slint::Timer::default(),
    });
    let h = c.clone();
    ui.on_set_scope(move |id| h.browse(|a| a.navigate(id)));
    let h = c.clone();
    ui.on_set_filter(move |i| h.browse(|a| a.filter = i as usize));
    let h = c.clone();
    ui.on_search(move |q| h.browse(|a| a.query = q.to_string()));
    let h = c.clone();
    ui.on_pick(move |id| h.browse(|a| a.selected = id));
    let h = c.clone();
    ui.on_action(move |s| h.act(&s));
    let h = c.clone();
    ui.on_save(move || h.save());
    let handle = ui.as_weak();
    ui.on_kind_change(move |i| {
        if let Some(w) = handle.upgrade() {
            if DEFAULT_TARGETS.contains(&w.get_form_target().as_str()) {
                if let Some(target) = DEFAULT_TARGETS.get(i as usize) {
                    w.set_form_target((*target).into());
                }
            }
        }
    });
    ui.set_feedback("本地演示".into());
    c.refresh();
    #[cfg(windows)]
    {
        let frame = ui.as_weak();
        workspace_caption::attach(ui.window(), move |height| {
            if let Some(ui) = frame.upgrade() {
                ui.set_caption_height(height);
            }
        });
    }
    ui.run()
}
