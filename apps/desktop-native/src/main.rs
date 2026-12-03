#![cfg_attr(all(windows, not(debug_assertions)), windows_subsystem = "windows")]

mod application;
mod bridge;
mod colors;
mod state;
mod window_frame;

#[cfg(test)]
mod tests;

/// 原生窗口入口；连接与凭据由独立的 Go Agent 管理。
fn main() -> Result<(), Box<dyn std::error::Error>> {
    application::run()
}
