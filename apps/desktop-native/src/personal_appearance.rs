//! 工作台外观独立于账户；同一系统用户继续沿用旧版保存的模式和主题色。
use crate::{
    bridge::{Bridge, Failure},
    colors,
    personal::Workspace,
};
use serde::{Deserialize, Serialize};
use serde_json::json;
use slint::Color;

/// 模式和主题色共用本机偏好文件，空色值代表默认品牌紫。
#[derive(Deserialize, Serialize)]
pub struct Appearance {
    pub mode: String,
    pub accent: String,
}

/// 复用桥接的本机原子写入，读取和保存都以桥接回传的规范值为准。
pub fn exchange(bridge: &mut Bridge, value: Option<Appearance>) -> Result<Appearance, Failure> {
    let request = match value {
        Some(settings) => json!({"operation":"save_appearance","appearance":settings}),
        None => json!({"operation":"appearance"}),
    };
    bridge.call(request)
}

/// 输入框允许使用已有的任意六位颜色；空值恢复品牌色。
pub fn settings(mode: i32, accent: &str) -> Option<Appearance> {
    colors::parse_hex(accent)?;
    let mode = ["system", "light", "dark"].get(mode as usize)?;
    Some(Appearance {
        mode: (*mode).into(),
        accent: accent.trim().to_lowercase(),
    })
}

/// 分别为深浅背景计算强调文字色，系统切换时界面可以立即选取可读的那一组。
pub fn apply(w: &Workspace, value: &Appearance) {
    let rgb = colors::parse_hex(&value.accent).unwrap_or(colors::DEFAULT_ACCENT);
    let color = |rgb: u32| Color::from_argb_encoded(rgb | 0xff000000);
    w.set_theme_accent(color(rgb));
    w.set_accent_on_fill(color(colors::foreground(rgb)));
    w.set_accent_on_light(color(colors::accent_ink(rgb, false)));
    w.set_accent_on_dark(color(colors::accent_ink(rgb, true)));
    let index = match value.mode.as_str() {
        "light" => 1,
        "dark" => 2,
        _ => 0,
    };
    w.set_saved_theme_mode(index);
    w.set_saved_accent(value.accent.as_str().into());
    w.invoke_apply_scheme(index);
}
