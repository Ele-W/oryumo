/// 默认品牌色与现有已保存设置兼容，空 HEX 输入仍表示沿用此颜色。
pub const DEFAULT_ACCENT: u32 = 0x6755d8;

/// 解析完整六位 RGB，不接受透明度、样式表达式或部分输入。
pub fn parse_hex(value: &str) -> Option<u32> {
    let value = value.trim();
    if value.is_empty() {
        return Some(DEFAULT_ACCENT);
    }
    let value = value.strip_prefix('#')?;
    if value.len() != 6 || !value.bytes().all(|byte| byte.is_ascii_hexdigit()) {
        return None;
    }
    u32::from_str_radix(value, 16).ok()
}

/// 将色盘坐标转换为 RGB；色相首尾相接，拖动边缘时饱和度和明度限制在有效范围。
#[cfg(test)]
pub fn hsv_to_rgb(hue: f32, saturation: f32, value: f32) -> u32 {
    let hue = hue.rem_euclid(360.0) / 60.0;
    let saturation = saturation.clamp(0.0, 1.0);
    let value = value.clamp(0.0, 1.0);
    let chroma = value * saturation;
    let middle = chroma * (1.0 - (hue % 2.0 - 1.0).abs());
    let (red, green, blue) = match hue as u32 {
        0 => (chroma, middle, 0.0),
        1 => (middle, chroma, 0.0),
        2 => (0.0, chroma, middle),
        3 => (0.0, middle, chroma),
        4 => (middle, 0.0, chroma),
        _ => (chroma, 0.0, middle),
    };
    let channel = |component: f32| ((component + value - chroma) * 255.0).round() as u32;
    (channel(red) << 16) | (channel(green) << 8) | channel(blue)
}

/// 从已保存或手输的 RGB 还原色盘位置；灰色没有唯一色相，使用零作为稳定默认值。
#[cfg(test)]
pub fn rgb_to_hsv(color: u32) -> (f32, f32, f32) {
    let red = ((color >> 16) & 255) as f32 / 255.0;
    let green = ((color >> 8) & 255) as f32 / 255.0;
    let blue = (color & 255) as f32 / 255.0;
    let maximum = red.max(green).max(blue);
    let minimum = red.min(green).min(blue);
    let delta = maximum - minimum;
    let hue = if delta == 0.0 {
        0.0
    } else if maximum == red {
        60.0 * ((green - blue) / delta).rem_euclid(6.0)
    } else if maximum == green {
        60.0 * ((blue - red) / delta + 2.0)
    } else {
        60.0 * ((red - green) / delta + 4.0)
    };
    (
        hue,
        if maximum == 0.0 { 0.0 } else { delta / maximum },
        maximum,
    )
}

/// 根据相对亮度选择黑白按钮文字，使很浅或很深的自定义主题色仍然可读。
pub fn foreground(color: u32) -> u32 {
    if contrast(color, 0xffffff) >= 4.5 {
        0xffffffff
    } else if contrast(color, 0x111111) >= 4.5 {
        0xff111111
    } else {
        0xff000000
    }
}

/// 相对亮度使用 sRGB 线性化，不以简单 RGB 平均值判断主题文字是否清晰。
fn luminance(color: u32) -> f64 {
    let channels = [((color >> 16) & 255), ((color >> 8) & 255), color & 255].map(|value| {
        let value = value as f64 / 255.0;
        if value <= 0.04045 {
            value / 12.92
        } else {
            ((value + 0.055) / 1.055).powf(2.4)
        }
    });
    channels[0] * 0.2126 + channels[1] * 0.7152 + channels[2] * 0.0722
}

/// 计算两种颜色的文字对比度，供按钮前景和强调文字复用。
fn contrast(a: u32, b: u32) -> f64 {
    let a = luminance(a);
    let b = luminance(b);
    (a.max(b) + 0.05) / (a.min(b) + 0.05)
}

/// 保留用户选色作为按钮背景，仅调整文字用强调色的明度，避免白色或黑色主题字消失。
pub fn accent_ink(color: u32, dark: bool) -> u32 {
    let background = if dark { 0x222328 } else { 0xffffff };
    let target = if dark { 255.0 } else { 0.0 };
    for step in 0..=100 {
        let amount = step as f64 / 100.0;
        let channel = |shift: u32| {
            let value = ((color >> shift) & 255u32) as f64;
            (value + (target - value) * amount).round() as u32
        };
        let candidate = (channel(16) << 16) | (channel(8) << 8) | channel(0);
        // 为侧栏与标签的轻微着色背景预留余量，避免透明混色后文字对比度再次降低。
        if contrast(candidate, background) >= 7.0 {
            return candidate;
        }
    }
    if dark { 0xffffff } else { 0 }
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 极浅、极深和高饱和主题都保留可读文字，覆盖色盘直接选择黑白的边界。
    #[test]
    fn custom_color_text_stays_readable() {
        for color in [
            0xffffff,
            0,
            0xffff00,
            0x00ffff,
            0x0000ff,
            DEFAULT_ACCENT,
            0x777777,
        ] {
            assert!(contrast(color, foreground(color) & 0xffffff) >= 4.5);
            assert!(contrast(accent_ink(color, false), 0xffffff) >= 4.5);
            assert!(contrast(accent_ink(color, true), 0x222328) >= 4.5);
        }
    }

    /// 核对色盘六个主色、首尾闭合和黑白边界，防止色相条与选择结果错位。
    #[test]
    fn palette_endpoints() {
        for (hue, expected) in [
            (0.0, 0xff0000),
            (60.0, 0xffff00),
            (120.0, 0x00ff00),
            (180.0, 0x00ffff),
            (240.0, 0x0000ff),
            (300.0, 0xff00ff),
            (360.0, 0xff0000),
        ] {
            assert_eq!(hsv_to_rgb(hue, 1.0, 1.0), expected);
        }
        assert_eq!(hsv_to_rgb(90.0, 0.0, 1.0), 0xffffff);
        assert_eq!(hsv_to_rgb(90.0, 1.0, 0.0), 0);
    }

    /// 已保存主题色必须能还原到色盘后无损往返，非法和不完整 HEX 不应改变预览。
    #[test]
    fn saved_color_roundtrip() {
        for color in [
            DEFAULT_ACCENT,
            0x2678d4,
            0x168568,
            0xd17c32,
            0xffffff,
            0x808080,
            0,
        ] {
            let (hue, saturation, value) = rgb_to_hsv(color);
            assert_eq!(hsv_to_rgb(hue, saturation, value), color);
        }
        assert_eq!(parse_hex(""), Some(DEFAULT_ACCENT));
        assert_eq!(parse_hex("#ABCDEF"), Some(0xabcdef));
        for value in ["#fff", "#123456ff", "#gggggg", "red"] {
            assert_eq!(parse_hex(value), None);
        }
        assert_eq!(foreground(0xffffff), 0xff111111);
        assert_eq!(foreground(0), 0xffffffff);
    }
}
