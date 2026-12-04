use crate::bridge::{Bridge, Failure};
use crate::colors;
use crate::state::{Action, Appearance, Changes, Profile, Workspace};
use serde_json::json;
use slint::{ComponentHandle, Model, ModelRc, Timer, TimerMode, VecModel, Weak};
use std::ffi::OsString;
use std::path::PathBuf;
use std::sync::mpsc::{self, Receiver, Sender};
use std::time::Duration;

slint::include_modules!();

/// 交互任务与定时轮询共用工作线程，网络等待不会占用原生界面线程。
struct Job {
    action: Action,
    interactive: bool,
}

/// Windows 窗口沿用当前用户数据目录，自启仅后台模式不会创建图形窗口。
pub fn run() -> Result<(), Box<dyn std::error::Error>> {
    let mut state_dir: Option<OsString> = None;
    let mut ready_path = None;
    let mut startup = String::new();
    let mut args = std::env::args_os().skip(1);
    while let Some(flag) = args.next() {
        let value = args.next().ok_or("启动参数缺少值")?;
        if flag == "--state-dir" && state_dir.is_none() {
            state_dir = Some(value);
        } else if flag == "--update-ready" && ready_path.is_none() {
            ready_path = Some(PathBuf::from(value));
        } else if flag == "--startup-mode" && startup.is_empty() {
            startup = value.to_string_lossy().into_owned();
        } else {
            return Err("启动参数无效".into());
        }
    }
    let agent = std::env::current_exe()?.with_file_name(if cfg!(windows) {
        "oryumo-agent.exe"
    } else {
        "oryumo-agent"
    });
    if startup == "background" {
        let mut bridge = Bridge::launch(&agent, state_dir.as_deref())
            .map_err(|error| error.message().to_owned())?;
        bridge
            .call::<()>(json!({"operation":"start_saved"}))
            .map_err(|error| error.message().to_owned())?;
        return Ok(());
    }
    if !startup.is_empty() && startup != "window" {
        return Err("自启模式无效".into());
    }
    #[cfg(target_os = "macos")]
    crate::window_frame::configure()?;
    let ui = ConnectWindow::new()?;
    ui.set_mac_workspace(cfg!(target_os = "macos"));
    preview_theme(&ui, true);
    crate::window_frame::attach(&ui);
    let (sender, jobs) = mpsc::channel();
    let window = ui.as_weak();
    let worker = std::thread::spawn(move || work(jobs, window, agent, state_dir, ready_path));
    connect_actions(&ui, &sender);
    send(&ui, &sender, Action::Boot);
    let timer = Timer::default();
    let window = ui.as_weak();
    let updates = sender.clone();
    timer.start(TimerMode::Repeated, Duration::from_secs(4), move || {
        if let Some(ui) = window.upgrade()
            && !ui.get_busy()
            && !ui.get_polling()
            && ui.get_confirmation().is_empty()
        {
            ui.set_polling(
                updates
                    .send(Job {
                        action: Action::Refresh,
                        interactive: false,
                    })
                    .is_ok(),
            );
        }
    });
    let result = ui.run();
    drop(timer);
    drop(ui);
    drop(sender);
    let _ = worker.join();
    result?;
    Ok(())
}

/// 输入草稿只在用户提交时复制，设备密钥从不写入状态模型或调试输出。
fn profile(ui: &ConnectWindow) -> Profile {
    Profile {
        server: ui.get_server().trim().into(),
        bridge: ui.get_bridge().trim().into(),
        ca: ui.get_ca().trim().into(),
        insecure_loopback: ui.get_insecure_loopback(),
    }
}

/// 提交动作立即给出忙碌反馈，防止重复兑换、重复更新和重复打开系统工具。
fn send(ui: &ConnectWindow, sender: &Sender<Job>, action: Action) {
    if ui.get_busy() {
        return;
    }
    ui.set_busy(true);
    ui.set_failed(false);
    ui.set_diagnosing(matches!(&action, Action::Diagnose { .. }));
    ui.set_feedback(
        if matches!(&action, Action::Diagnose { .. }) {
            "正在逐项检查连接…"
        } else if matches!(&action, Action::InstallUpdate) {
            "正在下载并校验更新包…"
        } else {
            ""
        }
        .into(),
    );
    if sender
        .send(Job {
            action,
            interactive: true,
        })
        .is_err()
    {
        ui.set_busy(false);
        ui.set_failed(true);
        ui.set_feedback("桌面后台已退出，请重新打开客户端".into());
    }
}

/// 绑定有限操作，不允许界面提供程序路径、系统命令或任意网络探测目标。
fn connect_actions(ui: &ConnectWindow, sender: &Sender<Job>) {
    // 关闭融合标题栏只退出窗口，独立后台的生命周期沿用现有约定。
    ui.on_close_window(|| {
        let _ = slint::quit_event_loop();
    });
    // 标题栏的仓库图标只在用户点击时打开系统浏览器。
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_open_repository(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::OpenRepository);
        }
    });
    let window = ui.as_weak();
    ui.on_preview_appearance(move || {
        if let Some(ui) = window.upgrade() {
            preview_theme(&ui, true);
        }
    });
    let window = ui.as_weak();
    ui.on_pick_color(move |hue, saturation, value| {
        if let Some(ui) = window.upgrade() {
            ui.set_color_hue(hue);
            ui.set_color_saturation(saturation);
            ui.set_color_value(value);
            ui.set_color_tint(slint::Color::from_argb_encoded(
                0xff000000 | colors::hsv_to_rgb(hue, 1.0, 1.0),
            ));
            ui.set_accent_input(
                format!("#{:06x}", colors::hsv_to_rgb(hue, saturation, value)).into(),
            );
            ui.set_appearance_dirty(true);
            // 灰色或黑色仍保留用户正在操作的色相，避免拖动时色相条突然跳回起点。
            preview_theme(&ui, false);
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    // 系统文件选择与接入均在工作线程执行，避免网络等待阻塞界面。
    ui.on_import_config(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Import);
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_select_server(move |id| {
        if let Some(ui) = window.upgrade() {
            // 重选当前服务器保留草稿，正在提交时也不清除已输入的密钥。
            if ui.get_busy() {
                return;
            }
            if ui.get_selected_server() == id {
                if ui.get_mac_workspace() && !id.is_empty() {
                    ui.set_page(WorkspacePage::ServerDetails);
                }
                return;
            }
            ui.set_profile_dirty(false);
            ui.set_device_key("".into());
            ui.set_key_visible(false);
            send(&ui, &tx, Action::Select(id.to_string()));
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_save_profile(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Save(profile(&ui)));
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_connect(move || {
        if let Some(ui) = window.upgrade() {
            send(
                &ui,
                &tx,
                Action::Connect {
                    profile: profile(&ui),
                    key: ui.get_device_key().to_string(),
                },
            );
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_server_action(move |operation| {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Server(operation.to_string()));
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_refresh(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Refresh);
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_diagnose(move |id| {
        if let Some(ui) = window.upgrade() {
            ui.set_page(WorkspacePage::Diagnostics);
            send(
                &ui,
                &tx,
                Action::Diagnose {
                    tunnel_id: id.to_string(),
                    profile: profile(&ui),
                },
            );
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_open_tunnel(move |id, kind, user| {
        if let Some(ui) = window.upgrade() {
            send(
                &ui,
                &tx,
                Action::Open {
                    tunnel_id: id.to_string(),
                    kind: kind.to_string(),
                    user: user.to_string(),
                },
            );
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_save_appearance(move || {
        if let Some(ui) = window.upgrade() {
            let modes = ["system", "light", "dark"];
            send(
                &ui,
                &tx,
                Action::Appearance(Appearance {
                    mode: modes
                        .get(ui.get_appearance_mode() as usize)
                        .unwrap_or(&"system")
                        .to_string(),
                    accent: ui.get_accent_input().trim().into(),
                }),
            );
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_save_startup(move || {
        if let Some(ui) = window.upgrade() {
            send(
                &ui,
                &tx,
                Action::Startup {
                    enabled: ui.get_startup_enabled(),
                    mode: if ui.get_startup_mode() == 1 {
                        "window"
                    } else {
                        "background"
                    }
                    .into(),
                },
            );
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_update(move || {
        if let Some(ui) = window.upgrade() {
            if ui.get_available_version().is_empty() {
                send(&ui, &tx, Action::CheckUpdate);
            } else {
                ui.set_confirmation("update".into());
            }
        }
    });
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_confirm(move |operation| {
        if let Some(ui) = window.upgrade() {
            let action = match operation.as_str() {
                "remove" => Action::Remove,
                "shutdown" => Action::StopAll,
                "reset_legacy" => Action::ResetLegacy,
                "update" => Action::InstallUpdate,
                _ => return,
            };
            send(&ui, &tx, action);
        }
    });
    let window = ui.as_weak();
    ui.on_filter_tunnels(move || {
        if let Some(ui) = window.upgrade() {
            filter_tunnels(&ui);
        }
    });
    let window = ui.as_weak();
    ui.on_copy_address(move |value| {
        if let Some(ui) = window.upgrade() {
            copy(&ui, value.to_string(), "访问地址已复制");
        }
    });
    let window = ui.as_weak();
    ui.on_copy_report(move || {
        if let Some(ui) = window.upgrade() {
            let lines: Vec<_> = ui
                .get_diagnostics()
                .iter()
                .map(|row| {
                    format!(
                        "{}｜{}｜{}（{}）",
                        row.label, row.title, row.message, row.duration
                    )
                })
                .collect();
            copy(&ui, lines.join("\n"), "诊断报告已复制");
        }
    });
}

/// 系统剪贴板只接收当前界面可见的地址或脱敏报告，不读取原始后台日志文件。
fn copy(ui: &ConnectWindow, text: String, notice: &str) {
    // Linux 的剪贴板所有者需要持续响应其他应用，复用窗口本身的图形会话。
    #[cfg(target_os = "linux")]
    {
        ui.invoke_copy_native_text(text.into());
        ui.set_feedback(notice.into());
        ui.set_failed(false);
    }
    #[cfg(not(target_os = "linux"))]
    match arboard::Clipboard::new().and_then(|mut clipboard| clipboard.set_text(text)) {
        Ok(()) => {
            ui.set_feedback(notice.into());
            ui.set_failed(false);
        }
        Err(_) => {
            ui.set_feedback("无法访问系统剪贴板，请稍后重试".into());
            ui.set_failed(true);
        }
    }
}

/// 后台状态保存在工作线程，窗口退出只关闭桥接会话，独立 Agent 继续运行。
fn work(
    jobs: Receiver<Job>,
    window: Weak<ConnectWindow>,
    agent: PathBuf,
    state: Option<OsString>,
    mut ready: Option<PathBuf>,
) {
    let mut bridge = None;
    let mut workspace = Workspace::default();
    for job in jobs {
        let marker = if matches!(&job.action, Action::Boot) {
            ready.take()
        } else {
            None
        };
        let result = (|| {
            if bridge.is_none() {
                bridge = Some(Bridge::launch(&agent, state.as_deref())?);
            }
            workspace.execute(bridge.as_mut().unwrap(), job.action)
        })();
        if matches!(&result, Err(Failure::Connection)) {
            bridge = None;
        }
        let snapshot = workspace.clone();
        if window
            .upgrade_in_event_loop(move |ui| {
                present(&ui, snapshot, result, job.interactive, marker)
            })
            .is_err()
        {
            break;
        }
    }
}

/// 外观预览只更新窗口令牌，不写文件也不影响后台连接；保存仍由原有显式动作完成。
fn preview_theme(ui: &ConnectWindow, sync_palette: bool) {
    let mode = ui.get_appearance_mode();
    ui.set_dark(mode == 2 || (mode == 0 && ui.get_system_dark()));
    ui.invoke_apply_theme();
    let accent = ui.get_accent_input();
    let default = if ui.get_dark() { "#82aefa" } else { "#2863c6" };
    let value = if ui.get_mac_workspace() && accent.trim().is_empty() {
        default
    } else {
        accent.as_str()
    };
    let Some(color) = colors::parse_hex(value) else {
        return;
    };
    ui.set_accent(slint::Color::from_argb_encoded(0xff000000 | color));
    ui.set_accent_ink(slint::Color::from_argb_encoded(
        0xff000000 | colors::accent_ink(color, ui.get_dark()),
    ));
    ui.set_accent_text(slint::Color::from_argb_encoded(colors::foreground(color)));
    if sync_palette {
        let (hue, saturation, value) = colors::rgb_to_hsv(color);
        ui.set_color_hue(hue);
        ui.set_color_saturation(saturation);
        ui.set_color_value(value);
        ui.set_color_tint(slint::Color::from_argb_encoded(
            0xff000000 | colors::hsv_to_rgb(hue, 1.0, 1.0),
        ));
    }
}

/// 搜索与筛选完全使用当前服务器的已读取数据，不因为输入文字发出网络请求。
fn filter_tunnels(ui: &ConnectWindow) {
    let query = ui.get_tunnel_query().trim().to_lowercase();
    let filter = ui.get_tunnel_filter();
    let rows: Vec<_> = ui
        .get_all_tunnels()
        .iter()
        .filter(|row| {
            let protocol = row.protocol.as_str();
            let matches = match filter {
                1 => protocol == "TCP",
                2 => protocol == "HTTP",
                3 => !row.ready && row.enabled,
                _ => true,
            };
            matches
                && format!("{} {} {}", row.name, row.target, row.address)
                    .to_lowercase()
                    .contains(&query)
        })
        .collect();
    ui.set_tunnels(ModelRc::new(VecModel::from(rows)));
}

/// 转换经过原生层验证的工作台数据，草稿输入不会被定时轮询覆盖。
fn present(
    ui: &ConnectWindow,
    state: Workspace,
    result: Result<Changes, Failure>,
    interactive: bool,
    marker: Option<PathBuf>,
) {
    let changes = result.as_ref().ok();
    let just_added_server = ui.get_page() == WorkspacePage::AddServer
        && interactive
        && !state.selected.is_empty()
        && state.selected != ui.get_selected_server().as_str();
    if !ui.get_profile_dirty()
        || changes.is_some_and(|value| value.profile_saved || value.clear_key)
    {
        ui.set_server(state.profile.server.clone().into());
        ui.set_bridge(state.profile.bridge.clone().into());
        ui.set_ca(state.profile.ca.clone().into());
        ui.set_insecure_loopback(state.profile.insecure_loopback);
        ui.set_profile_dirty(false);
    }
    ui.set_version(env!("CARGO_PKG_VERSION").into());
    ui.set_hostname(state.hostname.into());
    ui.set_bound(state.local.bound);
    ui.set_legacy_binding(state.legacy_binding);
    ui.set_connected(state.local.connected);
    ui.set_running(state.local.running);
    ui.set_mismatch(state.local.different_account);
    ui.set_local_error(state.local.error.into());
    ui.set_device_id(state.local.device_id.into());
    let workspace_confirmed = state.workspace_error.is_empty();
    ui.set_workspace_error(state.workspace_error.into());
    ui.set_workspace_loaded(state.checked_at > 0);
    ui.set_available_version(state.available_version.into());
    // 侧栏只包含真实服务器，新增草稿用空标识，与后台现有选择约定一致。
    let servers: Vec<_> = state
        .servers
        .iter()
        .map(|server| {
            let status = &server.status;
            let needs_attention = !server.error.is_empty();
            let label = if needs_attention {
                "需检查"
            } else if status.connected {
                "在线"
            } else if status.running {
                "连接中"
            } else if status.bound {
                "已暂停"
            } else {
                "未接入"
            };
            // 默认名称是管理地址。将协议放到状态行，为同主机不同端口留出可辨认的空间。
            // 用户自定义的名称原样保留，连接动作始终使用服务器标识。
            let (name, subtitle) = match server.name.split_once("://") {
                Some((scheme, endpoint)) if server.name == server.profile.server => (
                    endpoint,
                    format!("{label} · {}", scheme.to_ascii_uppercase()),
                ),
                _ => (server.name.as_str(), label.to_owned()),
            };
            ServerRow {
                id: server.id.clone().into(),
                name: name.into(),
                address: server.profile.server.clone().into(),
                status: subtitle.into(),
                status_label: label.into(),
                online: status.connected,
                running: status.running,
                needs_attention,
            }
        })
        .collect();
    ui.set_selected_server_name(
        servers
            .iter()
            .find(|server| server.id.as_str() == state.selected)
            .map(|server| server.name.clone())
            .unwrap_or_default(),
    );
    if !ui.get_servers().iter().eq(servers.iter().cloned()) {
        ui.set_servers(ModelRc::new(VecModel::from(servers)));
    }
    ui.set_selected_server(state.selected.clone().into());
    ui.set_online_count(
        state
            .servers
            .iter()
            .filter(|value| value.status.connected)
            .count() as i32,
    );
    ui.set_server_count(state.servers.len() as i32);
    ui.set_servers_loaded(state.servers_loaded);
    ui.set_background_running(state.servers.iter().any(|server| server.status.running));
    let rows: Vec<_> = state
        .tunnels
        .iter()
        .map(|tunnel| TunnelRow {
            id: tunnel.id.clone().into(),
            name: tunnel.name.clone().into(),
            protocol: tunnel.protocol.to_uppercase().into(),
            target: tunnel.target.clone().into(),
            address: tunnel.address().into(),
            // 保留上次列表便于排查，但本轮读取失败时不把旧回执显示成当前已确认的运行状态。
            state: if workspace_confirmed {
                tunnel.state_label(state.local.connected)
            } else {
                "状态待核对"
            }
            .into(),
            detail: tunnel.last_error.clone().into(),
            enabled: tunnel.enabled,
            ready: tunnel.ready(state.local.connected && workspace_confirmed),
            version: format!(
                "配置版本 {} · 已生效 {}",
                tunnel.version, tunnel.applied_version
            )
            .into(),
            shortcut: if tunnel.protocol == "tcp" && tunnel.target.ends_with(":3389") {
                1
            } else if tunnel.protocol == "tcp" && tunnel.target.ends_with(":22") {
                2
            } else {
                0
            },
        })
        .collect();
    ui.set_tunnel_count(rows.len() as i32);
    ui.set_running_count(rows.iter().filter(|row| row.ready).count() as i32);
    if !ui.get_all_tunnels().iter().eq(rows.iter().cloned()) {
        ui.set_all_tunnels(ModelRc::new(VecModel::from(rows)));
        filter_tunnels(ui);
    }
    let logs: Vec<_> = state
        .local
        .logs
        .iter()
        .rev()
        .take(50)
        .map(|entry| LogRow {
            time: if entry.display_time.is_empty() {
                entry.time.to_string()
            } else {
                entry.display_time.clone()
            }
            .into(),
            message: entry.message.clone().into(),
        })
        .collect();
    ui.set_logs(ModelRc::new(VecModel::from(logs)));
    if !ui.get_appearance_dirty() || changes.is_some_and(|value| value.appearance_saved) {
        ui.set_appearance_mode(match state.appearance.mode.as_str() {
            "light" => 1,
            "dark" => 2,
            _ => 0,
        });
        ui.set_accent_input(state.appearance.accent.clone().into());
        ui.set_appearance_dirty(false);
    }
    ui.set_system_dark(state.system_dark);
    // 未保存的色盘和明暗草稿在轮询时继续预览，只有保存成功才由持久化值重新同步。
    preview_theme(ui, !ui.get_appearance_dirty());
    if !ui.get_startup_dirty() || changes.is_some_and(|value| value.startup_saved) {
        ui.set_startup_enabled(state.startup.enabled);
        ui.set_startup_mode(if state.startup.mode == "window" { 1 } else { 0 });
        ui.set_startup_dirty(false);
    }
    ui.set_startup_supported(state.startup.supported);
    ui.set_startup_needs_update(state.startup.needs_update);
    if let Some(report) = state.report {
        ui.set_diagnostic_time(report.checked_at_text.into());
        let failed = report
            .items
            .iter()
            .filter(|item| item.status == "failed")
            .count();
        let warnings = report
            .items
            .iter()
            .filter(|item| item.status == "warning")
            .count();
        ui.set_diagnostic_summary(
            if failed > 0 {
                format!("发现 {failed} 项问题")
            } else if warnings > 0 {
                "检查完成，有事项需要留意".into()
            } else {
                "检查完成".into()
            }
            .into(),
        );
        let rows: Vec<_> = report
            .items
            .iter()
            .map(|item| DiagnosticRow {
                id: item.id.clone().into(),
                title: item.title.clone().into(),
                status: item.status.clone().into(),
                label: match item.status.as_str() {
                    "passed" => "通过",
                    "failed" => "失败",
                    "warning" => "注意",
                    _ => "未检查",
                }
                .into(),
                message: item.message.clone().into(),
                duration: format!("{} ms", item.duration_ms).into(),
            })
            .collect();
        ui.set_diagnostics(ModelRc::new(VecModel::from(rows)));
    } else {
        ui.set_diagnostics(ModelRc::new(VecModel::from(Vec::<DiagnosticRow>::new())));
    }
    if ui.get_mac_workspace()
        && (just_added_server || changes.is_some_and(|value| value.open_server))
    {
        ui.set_page(WorkspacePage::ServerDetails);
    }
    match result {
        Ok(changes) => {
            if interactive {
                ui.set_feedback(changes.notice.into());
                ui.set_failed(changes.failed);
            }
            if changes.clear_key {
                ui.set_device_key("".into());
            }
            if changes.booted && ui.get_bound() && !ui.get_mac_workspace() {
                ui.set_page(WorkspacePage::Tunnels);
            }
            if changes.booted
                && state.version == env!("CARGO_PKG_VERSION")
                && let Some(path) = marker
            {
                let _ = std::fs::OpenOptions::new()
                    .create_new(true)
                    .write(true)
                    .open(path)
                    .and_then(|mut file| {
                        use std::io::Write;
                        file.write_all(env!("CARGO_PKG_VERSION").as_bytes())
                    });
            }
            if changes.quit {
                let _ = slint::quit_event_loop();
            }
        }
        Err(error) => {
            ui.set_failed(true);
            ui.set_feedback(error.message().into());
        }
    }
    if interactive {
        ui.set_busy(false);
        ui.set_diagnosing(false);
    } else {
        ui.set_polling(false);
    }
}
