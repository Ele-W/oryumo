//! 复用正式窗口检查编辑面板在不同尺寸与主题下的布局，不启动后台，也不读取实际账户。
#![cfg_attr(target_os = "windows", windows_subsystem = "windows")]

use slint::{ComponentHandle, LogicalSize, ModelRc, VecModel};
use std::{path::PathBuf, rc::Rc};

slint::include_modules!();

/// 命令行只设置验收窗口的初始尺寸、主题和回执路径，业务写入始终落在指定的验收文件。
fn main() -> Result<(), Box<dyn std::error::Error>> {
    let arguments: Vec<String> = std::env::args().collect();
    let width = arguments
        .get(1)
        .and_then(|v| v.parse().ok())
        .unwrap_or(1160.0);
    let height = arguments
        .get(2)
        .and_then(|v| v.parse().ok())
        .unwrap_or(720.0);
    let dark = arguments.get(3).is_some_and(|v| v == "dark");
    let receipt = arguments.get(4).map(PathBuf::from);
    let window = Workspace::new()?;
    window.window().set_size(LogicalSize::new(width, height));
    window.set_caption_height(48.0);
    window.invoke_apply_scheme(if dark { 2 } else { 1 });
    window.set_app_version(env!("CARGO_PKG_VERSION").into());
    window.set_scope("all".into());
    window.set_heading("我的连接".into());
    window.set_signed_in(true);
    window.set_account_name("布局验收".into());
    window.set_form_name("现场远程桌面 · 较长名称适配检查".into());
    window.set_form_target("[2001:db8:1234:5678::100]:3389".into());
    window.set_form_enabled(true);
    window.set_selected(TunnelItem {
        id: "layout-check".into(),
        name: "现场远程桌面 · 较长名称适配检查".into(),
        device: "现场 Windows 设备".into(),
        kind: "RDP".into(),
        status: "运行中".into(),
        endpoint: "access-long-hostname.example.net:28010".into(),
        enabled: true,
        ..Default::default()
    });
    window.set_options(ModelRc::from(Rc::new(VecModel::from(vec![
        "现场 Windows 设备".into(),
    ]))));
    window.set_report("配置版本 4 · 已生效 4".into());
    window.set_mode("edit".into());
    // 回调只记录当前表单值，用来检查输入绑定与取消操作，不会发起任何服务器请求。
    let weak = window.as_weak();
    window.on_save(move || {
        if let Some(window) = weak.upgrade() {
            if let Some(path) = &receipt {
                let value = serde_json::json!({"name":window.get_form_name().as_str(),"target":window.get_form_target().as_str(),"enabled":window.get_form_enabled()});
                let _ = std::fs::write(path, value.to_string());
            }
            window.set_mode("detail".into());
        }
    });
    let weak = window.as_weak();
    window.on_action(move |action| {
        if let Some(window) = weak.upgrade() {
            match action.as_str() {
                "back" => window.set_mode("detail".into()),
                "details" => window.set_mode("edit".into()),
                _ => {}
            }
        }
    });
    window.on_close_window(|| {
        let _ = slint::quit_event_loop();
    });
    window.run()?;
    Ok(())
}
