use crate::bridge::Bridge;
use serde_json::json;
use std::{ffi::OsString, path::PathBuf};

/// Windows 窗口沿用当前用户数据目录，自启仅后台模式不会创建图形窗口。
pub fn run() -> Result<(), Box<dyn std::error::Error>> {
    let mut state_dir: Option<OsString> = None;
    let mut ready_path = None;
    let mut startup = String::new();
    // 历史设置和维护快捷方式只选择工作台初始面板。
    let mut workspace = None;
    let mut args = std::env::args_os().skip(1);
    while let Some(flag) = args.next() {
        let value = args.next().ok_or("启动参数缺少值")?;
        if flag == "--state-dir" && state_dir.is_none() {
            state_dir = Some(value);
        } else if flag == "--update-ready" && ready_path.is_none() {
            ready_path = Some(PathBuf::from(value));
        } else if flag == "--startup-mode" && startup.is_empty() {
            startup = value.to_string_lossy().into_owned();
        } else if flag == "--workspace"
            && workspace.is_none()
            && (value == "settings" || value == "maintenance")
        {
            workspace = Some(value);
        } else {
            return Err("启动参数无效".into());
        }
    }
    let agent = std::env::current_exe()?.with_file_name(if cfg!(windows) {
        "oryumo-agent.exe"
    } else {
        "oryumo-agent"
    });
    if !startup.is_empty() {
        if startup != "background" && startup != "window" {
            return Err("自启模式无效".into());
        }
        let mut bridge = Bridge::launch(&agent, state_dir.as_deref())
            .map_err(|error| error.message().to_owned())?;
        bridge
            .call::<()>(json!({"operation":"start_saved"}))
            .map_err(|error| error.message().to_owned())?;
        if startup == "background" {
            return Ok(());
        }
    }
    crate::personal::run(
        agent,
        state_dir,
        ready_path,
        workspace.as_deref().and_then(|name| name.to_str()),
    )
}
