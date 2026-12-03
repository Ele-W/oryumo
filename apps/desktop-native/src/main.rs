#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

mod bridge;
mod workspace;

use bridge::{Bridge, Failure};
use slint::{ComponentHandle, Model, ModelRc, Timer, TimerMode, VecModel, Weak};
use std::ffi::OsString;
use std::path::PathBuf;
use std::sync::mpsc::{self, Receiver, Sender};
use std::time::Duration;
use workspace::{Action, Changes, LocalAction, Profile, Workspace};

slint::include_modules!();

struct Job {
    action: Action,
    interactive: bool,
}

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let mut state_dir = None;
    let mut ready_path = None;
    let mut args = std::env::args_os().skip(1);
    while let Some(flag) = args.next() {
        let arg = args.next().ok_or("desktop argument is missing a value")?;
        if flag == "--state-dir" && state_dir.is_none() {
            state_dir = Some(arg);
        } else if flag == "--update-ready" && ready_path.is_none() {
            ready_path = Some(PathBuf::from(arg));
        } else {
            return Err("unknown desktop argument".into());
        }
    }
    let agent = std::env::current_exe()?.with_file_name(if cfg!(windows) {
        "oryumo-agent.exe"
    } else {
        "oryumo-agent"
    });
    let ui = ConnectWindow::new()?;
    let (sender, jobs) = mpsc::channel::<Job>();
    let window = ui.as_weak();
    let worker = std::thread::spawn(move || work(jobs, window, agent, state_dir, ready_path));

    connect_actions(&ui, &sender);
    send(&ui, &sender, Action::Boot);
    let refresh = Timer::default();
    let window = ui.as_weak();
    let updates = sender.clone();
    refresh.start(TimerMode::Repeated, Duration::from_secs(4), move || {
        if let Some(ui) = window.upgrade()
            && ui.get_signed_in()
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
    drop(refresh);
    drop(ui);
    drop(sender);
    let _ = worker.join();
    result?;
    Ok(())
}

fn send(ui: &ConnectWindow, sender: &Sender<Job>, action: Action) {
    if ui.get_busy() {
        return;
    }
    ui.set_busy(true);
    ui.set_feedback(if matches!(action, Action::InstallUpdate(_)) {
        "正在下载并校验更新…".into()
    } else {
        "".into()
    });
    ui.set_failed(false);
    if sender
        .send(Job {
            action,
            interactive: true,
        })
        .is_err()
    {
        ui.set_busy(false);
        ui.set_failed(true);
        ui.set_feedback("桌面后台已退出，请重新打开应用".into());
    }
}

fn connect_actions(ui: &ConnectWindow, sender: &Sender<Job>) {
    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_login(move || {
        if let Some(ui) = window.upgrade() {
            let password = ui.get_password().to_string();
            ui.set_password("".into());
            send(
                &ui,
                &tx,
                Action::Login {
                    profile: Profile {
                        server: ui.get_server().trim().into(),
                        bridge: ui.get_bridge().trim().into(),
                        ca: ui.get_ca().trim().into(),
                        insecure_loopback: ui.get_insecure_loopback(),
                    },
                    username: ui.get_username().to_string(),
                    password,
                },
            );
        }
    });

    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_bind(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Bind(ui.get_device_name().to_string()));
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
    ui.on_local(move |operation| {
        if let Some(ui) = window.upgrade() {
            let action = match operation.as_str() {
                "start" => Action::Local(LocalAction::Start),
                "pause" => Action::Local(LocalAction::Pause),
                "detach" => Action::Local(LocalAction::Detach),
                "shutdown" => Action::Local(LocalAction::Shutdown),
                "reset" => Action::Reset,
                _ => return,
            };
            send(&ui, &tx, action);
        }
    });

    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_create_tunnel(move || {
        if let Some(ui) = window.upgrade() {
            send(
                &ui,
                &tx,
                Action::Create {
                    name: ui.get_tunnel_name().to_string(),
                    target: ui.get_target().to_string(),
                    endpoint: ui.get_endpoint().to_string(),
                    http: ui.get_is_http(),
                },
            );
        }
    });

    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_toggle(move |id| {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Toggle(id.to_string()));
        }
    });

    let window = ui.as_weak();
    ui.on_copy_address(move |address| {
        if let Some(ui) = window.upgrade() {
            match arboard::Clipboard::new()
                .and_then(|mut clipboard| clipboard.set_text(address.as_str()))
            {
                Ok(()) => {
                    ui.set_feedback("已复制访问地址".into());
                    ui.set_failed(false);
                }
                Err(_) => {
                    ui.set_feedback("无法访问系统剪贴板".into());
                    ui.set_failed(true);
                }
            }
        }
    });

    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_update(move || {
        if let Some(ui) = window.upgrade() {
            let available = ui.get_available_version();
            let action = if available.is_empty() {
                Action::CheckUpdate
            } else {
                Action::InstallUpdate(available.to_string())
            };
            send(&ui, &tx, action);
        }
    });

    let window = ui.as_weak();
    let tx = sender.clone();
    ui.on_logout(move || {
        if let Some(ui) = window.upgrade() {
            send(&ui, &tx, Action::Logout);
        }
    });
}

fn work(
    jobs: Receiver<Job>,
    window: Weak<ConnectWindow>,
    agent: PathBuf,
    state: Option<OsString>,
    mut ready_path: Option<PathBuf>,
) {
    let mut bridge = None;
    let mut workspace = Workspace::default();
    for job in jobs {
        let installing = matches!(job.action, Action::InstallUpdate(_));
        let ready = if matches!(job.action, Action::Boot) {
            ready_path.take()
        } else {
            None
        };
        let result = (|| {
            if bridge.is_none() {
                bridge = Some(Bridge::launch(&agent, state.as_deref())?);
            }
            workspace.execute(bridge.as_mut().unwrap(), job.action)
        })();
        if matches!(result, Err(Failure::Connection)) {
            bridge = None;
        }
        if matches!(result, Err(Failure::Connection | Failure::SignedOut)) {
            workspace = Workspace::default();
        }

        let snapshot = workspace.clone();
        let delivered = window.upgrade_in_event_loop(move |ui| {
            if installing && result.is_err() {
                ui.set_available_version("".into());
            }
            present(&ui, snapshot, result, job.interactive, ready);
        });
        if delivered.is_err() {
            break;
        }
    }
}

fn present(
    ui: &ConnectWindow,
    workspace: Workspace,
    result: Result<Changes, Failure>,
    interactive: bool,
    ready_path: Option<PathBuf>,
) {
    let prior_login = ui.get_signed_in();
    ui.set_signed_in(workspace.session.is_some());
    if let Some(session) = workspace.session {
        ui.set_account(session.user.username.into());
        ui.set_port_range(
            format!("{}–{}", session.policy.port_min, session.policy.port_max).into(),
        );
        ui.set_first_port(session.policy.port_min.to_string().into());
        ui.set_http_available(!session.policy.domain_suffix.is_empty());
        if session.policy.domain_suffix.is_empty() && ui.get_is_http() {
            ui.set_is_http(false);
            ui.set_endpoint("".into());
        }
    } else if prior_login {
        ui.set_creating(false);
        ui.set_confirmation("".into());
        ui.set_tunnel_name("".into());
        ui.set_target("".into());
        ui.set_endpoint("".into());
        ui.set_is_http(false);
    }
    ui.set_bound(workspace.local.bound);
    ui.set_mismatch(workspace.local.different_account);
    ui.set_connected(workspace.local.connected);
    ui.set_running(workspace.local.running);
    ui.set_local_error(workspace.local.error.into());
    if !workspace.local.bound || workspace.local.different_account {
        ui.set_creating(false);
    }
    let rows: Vec<_> = workspace
        .tunnels
        .into_iter()
        .map(|tunnel| {
            let label = match tunnel.state.as_str() {
                "running" => "运行中",
                "waiting_device" => "等待设备",
                "paused" => "已暂停",
                "apply_failed" => "应用失败",
                "device_revoked" => "设备已撤销",
                _ => "待应用",
            };
            TunnelRow {
                id: tunnel.id.into(),
                name: tunnel.name.into(),
                protocol: tunnel.protocol.to_uppercase().into(),
                target: tunnel.target.into(),
                address: tunnel.access_url.into(),
                state: label.into(),
                detail: tunnel.last_error.into(),
                enabled: tunnel.enabled,
                ready: tunnel.state == "running",
                revoked: tunnel.state == "device_revoked",
            }
        })
        .collect();
    if !ui.get_tunnels().iter().eq(rows.iter().cloned()) {
        ui.set_tunnels(ModelRc::new(VecModel::from(rows)));
    }

    match result {
        Ok(changes) => {
            if interactive || ui.get_failed() {
                ui.set_feedback(changes.notice.into());
                ui.set_failed(false);
            }
            if let Some(available) = changes.available_version {
                ui.set_available_version(available.into());
            }
            if let Some(boot) = changes.boot {
                ui.set_version(env!("CARGO_PKG_VERSION").into());
                if !boot.update.message.is_empty() {
                    ui.set_feedback(boot.update.message.into());
                    ui.set_failed(boot.update.failed);
                }
                if let Some(path) = ready_path
                    && boot.version == env!("CARGO_PKG_VERSION")
                {
                    use std::io::Write;
                    if let Ok(mut marker) = std::fs::OpenOptions::new()
                        .create_new(true)
                        .write(true)
                        .open(path)
                    {
                        let _ = marker.write_all(env!("CARGO_PKG_VERSION").as_bytes());
                    }
                }
                ui.set_server(boot.profile.server.into());
                ui.set_bridge(boot.profile.bridge.into());
                ui.set_ca(boot.profile.ca.into());
                ui.set_insecure_loopback(boot.profile.insecure_loopback);
                ui.set_device_name(boot.hostname.into());
            }
            if changes.tunnel_created {
                ui.set_creating(false);
                ui.set_tunnel_name("".into());
                ui.set_target("".into());
                ui.set_endpoint("".into());
            }
            if changes.quit {
                let _ = slint::quit_event_loop();
            }
        }
        Err(error) => {
            ui.set_feedback(error.message().into());
            ui.set_failed(true);
        }
    }
    if interactive {
        ui.set_busy(false);
    } else {
        ui.set_polling(false);
    }
}
