//! 融合标题栏的 Windows 系统命中区域：拖动、双击和边缘缩放由系统直接处理。
//! 服务器选择与窗口按钮始终属于客户区，避免拖动手势抢走正常控件输入。

#[cfg(windows)]
mod native {
    use crate::application::ConnectWindow;
    use slint::ComponentHandle;
    use slint::winit_030::{
        EventResult, WinitWindowAccessor,
        winit::raw_window_handle::{HasWindowHandle, RawWindowHandle},
    };
    use windows_sys::Win32::{
        Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM},
        Graphics::Gdi::{CreateRoundRectRgn, DeleteObject, ScreenToClient, SetWindowRgn},
        UI::{
            HiDpi::GetDpiForWindow,
            Shell::{DefSubclassProc, RemoveWindowSubclass, SetWindowSubclass},
            WindowsAndMessaging::*,
        },
    };

    const SUBCLASS_ID: usize = 0x4f525955;
    // 顶栏右侧是两个 36 像素工具按钮和三个 46 像素系统按钮，外侧另有一像素边框。
    const TITLE_CONTROLS_WIDTH: f32 = 2.0 * 36.0 + 3.0 * 46.0 + 1.0;
    const TITLE_HEIGHT: f32 = 58.0;
    const RESIZE_BORDER: f32 = 5.0;

    /// 在窗口实际创建后的首次事件安装系统回调，不持有裸窗口指针或额外堆分配。
    pub fn attach(ui: &ConnectWindow) {
        let window = ui.as_weak();
        let mut installed = false;
        ui.window().on_winit_window_event(move |slint_window, _| {
            if !installed {
                installed = slint_window
                    .with_winit_window(|native| {
                        let Ok(handle) = native.window_handle() else {
                            return false;
                        };
                        let RawWindowHandle::Win32(handle) = handle.as_raw() else {
                            return false;
                        };
                        // 安全性：句柄来自当前事件所属的存活窗口，回调运行在窗口创建线程。
                        unsafe {
                            update_corners(handle.hwnd.get() as HWND);
                            SetWindowSubclass(
                                handle.hwnd.get() as HWND,
                                Some(window_proc),
                                SUBCLASS_ID,
                                0,
                            ) != 0
                        }
                    })
                    .unwrap_or(false);
                if installed && let Some(ui) = window.upgrade() {
                    ui.set_native_frame(true);
                }
            }
            EventResult::Propagate
        });
    }

    /// 无边框窗口按实际外框裁切，让桌面从四角透出；最大化时清空裁切以贴合屏幕。
    unsafe fn update_corners(hwnd: HWND) {
        // 安全性：回调和首次绑定只传入当前线程所属的有效窗口，无需保存句柄。
        unsafe {
            if IsIconic(hwnd) != 0 {
                return;
            }
            if IsZoomed(hwnd) != 0 {
                SetWindowRgn(hwnd, std::ptr::null_mut(), 1);
                return;
            }
            let mut rect = RECT::default();
            if GetWindowRect(hwnd, &mut rect) == 0 {
                return;
            }
            // 与共享界面的 14 个逻辑像素半径一致，区域的右边界和下边界为开区间。
            let diameter = (28 * GetDpiForWindow(hwnd).max(96) as i32 + 48) / 96;
            let region = CreateRoundRectRgn(
                0,
                0,
                rect.right - rect.left + 1,
                rect.bottom - rect.top + 1,
                diameter,
                diameter,
            );
            if !region.is_null() && SetWindowRgn(hwnd, region, 1) == 0 {
                // 成功时所有权已转交 Windows，失败才由调用方释放。
                DeleteObject(region);
            }
        }
    }

    /// 纯几何命中判断使用逻辑坐标，负坐标与边界均独立测试，不读取设备或网络状态。
    fn hit_test(x: f32, y: f32, width: f32, height: f32, maximized: bool) -> Option<u32> {
        if x < 0.0 || y < 0.0 || x >= width || y >= height {
            return None;
        }
        if !maximized {
            let left = x < RESIZE_BORDER;
            let right = x >= width - RESIZE_BORDER;
            let top = y < RESIZE_BORDER;
            let bottom = y >= height - RESIZE_BORDER;
            let edge = match (left, right, top, bottom) {
                (true, _, true, _) => Some(HTTOPLEFT),
                (_, true, true, _) => Some(HTTOPRIGHT),
                (true, _, _, true) => Some(HTBOTTOMLEFT),
                (_, true, _, true) => Some(HTBOTTOMRIGHT),
                (true, _, _, _) => Some(HTLEFT),
                (_, true, _, _) => Some(HTRIGHT),
                (_, _, true, _) => Some(HTTOP),
                (_, _, _, true) => Some(HTBOTTOM),
                _ => None,
            };
            if edge.is_some() {
                return edge;
            }
        }
        // 品牌区与中间空白可拖动；避开页签和右上角三个系统按钮。
        if y < TITLE_HEIGHT && (x < 229.0 || (x >= 694.0 && x < width - TITLE_CONTROLS_WIDTH)) {
            return Some(HTCAPTION);
        }
        None
    }

    /// 随窗口尺寸更新圆角，保留原生缩放、标题栏命中测试和 Slint 消息处理。
    unsafe extern "system" fn window_proc(
        hwnd: HWND,
        message: u32,
        wparam: WPARAM,
        lparam: LPARAM,
        _id: usize,
        _data: usize,
    ) -> LRESULT {
        if message == WM_NCHITTEST {
            // 屏幕坐标按有符号 16 位拆分，兼容位于主屏左侧、上方的显示器。
            let mut point = POINT {
                x: lparam as i16 as i32,
                y: (lparam >> 16) as i16 as i32,
            };
            let mut rect = RECT {
                left: 0,
                top: 0,
                right: 0,
                bottom: 0,
            };
            // 安全性：结构体地址有效且只在此次同步系统调用期间借用，窗口句柄由系统回调提供。
            if unsafe {
                ScreenToClient(hwnd, &mut point) != 0 && GetClientRect(hwnd, &mut rect) != 0
            } {
                let scale = (unsafe { GetDpiForWindow(hwnd) }).max(96) as f32 / 96.0;
                let maximized = unsafe { IsZoomed(hwnd) != 0 };
                if let Some(hit) = hit_test(
                    point.x as f32 / scale,
                    point.y as f32 / scale,
                    rect.right as f32 / scale,
                    rect.bottom as f32 / scale,
                    maximized,
                ) {
                    return hit as LRESULT;
                }
            }
        } else if message == WM_SIZE || message == WM_DPICHANGED {
            // 安全性：先让系统应用新尺寸及 DPI，再根据最终外框更新区域。
            unsafe {
                let result = DefSubclassProc(hwnd, message, wparam, lparam);
                update_corners(hwnd);
                return result;
            }
        } else if message == WM_NCDESTROY {
            // 安全性：仅撤销本模块注册的回调，销毁前不访问已经释放的界面对象。
            unsafe {
                RemoveWindowSubclass(hwnd, Some(window_proc), SUBCLASS_ID);
            }
        }
        // 安全性：保持系统原始消息和参数，不替换其他模块的窗口过程或数据所有权。
        unsafe { DefSubclassProc(hwnd, message, wparam, lparam) }
    }

    #[cfg(test)]
    mod tests {
        use super::*;

        /// 核对拖动区和重要控件的边界，保证服务器选择与标题栏按钮不会被拖动区域覆盖。
        #[test]
        fn title_controls_remain_interactive() {
            for width in [960.0, 1160.0, 1920.0] {
                assert_eq!(hit_test(100.0, 28.0, width, 800.0, false), Some(HTCAPTION));
                assert_eq!(hit_test(740.0, 28.0, width, 800.0, false), Some(HTCAPTION));
                for x in [
                    300.0,
                    600.0,
                    680.0,
                    width - 193.0,
                    width - 157.0,
                    width - 100.0,
                    width - 25.0,
                ] {
                    assert_eq!(hit_test(x, 28.0, width, 800.0, false), None);
                }
            }
        }

        /// 八个缩放方向有效，最大化后禁用边缘缩放，客户区和窗口外不产生错误命中。
        #[test]
        fn resize_edges_and_maximized_state() {
            for (x, y, expected) in [
                (1.0, 1.0, HTTOPLEFT),
                (1158.0, 1.0, HTTOPRIGHT),
                (1.0, 798.0, HTBOTTOMLEFT),
                (1158.0, 798.0, HTBOTTOMRIGHT),
                (1.0, 400.0, HTLEFT),
                (1158.0, 400.0, HTRIGHT),
                (500.0, 1.0, HTTOP),
                (500.0, 798.0, HTBOTTOM),
            ] {
                assert_eq!(hit_test(x, y, 1160.0, 800.0, false), Some(expected));
            }
            assert_eq!(hit_test(1.0, 400.0, 1160.0, 800.0, true), None);
            assert_eq!(hit_test(-1.0, 20.0, 1160.0, 800.0, false), None);
            assert_eq!(hit_test(600.0, 300.0, 1160.0, 800.0, false), None);
        }
    }
}

#[cfg(windows)]
pub use native::attach;

/// 保留 AppKit 窗口按钮，将工具栏和侧栏延伸进标题栏。
#[cfg(target_os = "macos")]
pub fn configure() -> Result<(), slint::PlatformError> {
    use slint::winit_030::winit::platform::macos::WindowAttributesExtMacOS;

    slint::BackendSelector::new()
        .with_winit_window_attributes_hook(|attributes| {
            attributes
                .with_title_hidden(true)
                .with_titlebar_transparent(true)
                .with_fullsize_content_view(true)
        })
        .select()
}

/// macOS 原生标题栏与窗口内的外观预览使用同一个主题。
#[cfg(target_os = "macos")]
pub fn attach(ui: &crate::application::ConnectWindow) {
    use slint::ComponentHandle;
    use slint::winit_030::{WinitWindowAccessor, winit::window::Theme};

    let window = ui.as_weak();
    ui.on_native_appearance_changed(move || {
        if let Some(ui) = window.upgrade() {
            let theme = match ui.get_appearance_mode() {
                1 => Some(Theme::Light),
                2 => Some(Theme::Dark),
                _ => None,
            };
            ui.window()
                .with_winit_window(|native| native.set_theme(theme));
        }
    });
    attach_sidebar_material(ui);
}

/// 将原生侧栏材质置于渲染视图下方，让 AppKit 管理窗口焦点、明暗和辅助显示设置。
#[cfg(target_os = "macos")]
fn attach_sidebar_material(ui: &crate::application::ConnectWindow) {
    use objc2::rc::Retained;
    use objc2::{MainThreadMarker, MainThreadOnly};
    use objc2_app_kit::{
        NSView, NSVisualEffectBlendingMode, NSVisualEffectMaterial, NSVisualEffectState,
        NSVisualEffectView, NSWindowOrderingMode, NSWorkspace,
    };
    use slint::ComponentHandle;
    use slint::winit_030::{
        EventResult, WinitWindowAccessor,
        winit::{
            event::WindowEvent,
            raw_window_handle::{HasWindowHandle, RawWindowHandle},
        },
    };

    let window = ui.window();
    let ui = ui.as_weak();
    let mut material: Option<Retained<NSVisualEffectView>> = None;
    let mut configured = false;
    window.on_winit_window_event(move |slint_window, event| {
        if configured && !matches!(event, WindowEvent::Resized(_) | WindowEvent::Focused(_)) {
            return EventResult::Propagate;
        }
        let Some(ui) = ui.upgrade() else {
            return EventResult::Propagate;
        };
        let applied = slint_window
            .with_winit_window(|native| {
                let main = MainThreadMarker::new()?;
                if NSWorkspace::sharedWorkspace().accessibilityDisplayShouldReduceTransparency() {
                    if let Some(view) = material.take() {
                        view.removeFromSuperview();
                    }
                    return Some(false);
                }
                let handle = native.window_handle().ok()?;
                let RawWindowHandle::AppKit(handle) = handle.as_raw() else {
                    return None;
                };
                // AppKit 窗口句柄由 Winit 持有，且这里只在主线程同步借用其 NSView。
                let content = unsafe { handle.ns_view.cast::<NSView>().as_ref() };
                // AppKit 在调整窗口样式时可能更换容器，每次同步以当前父视图为准。
                let parent = unsafe { content.superview() }?;
                let mut frame = content.frame();
                frame.size.width = f64::from(ui.get_sidebar_width());
                let view = material.get_or_insert_with(|| {
                    let view =
                        NSVisualEffectView::initWithFrame(NSVisualEffectView::alloc(main), frame);
                    view.setMaterial(NSVisualEffectMaterial::Sidebar);
                    view.setBlendingMode(NSVisualEffectBlendingMode::BehindWindow);
                    view.setState(NSVisualEffectState::FollowsWindowActiveState);
                    view
                });
                view.setFrame(frame);
                if unsafe { view.superview() }.as_deref() != Some(&*parent) {
                    parent.addSubview_positioned_relativeTo(
                        view,
                        NSWindowOrderingMode::Below,
                        Some(content),
                    );
                }
                Some(true)
            })
            .flatten();
        configured = applied.is_some();
        let applied = applied.unwrap_or(false);
        if ui.get_mac_sidebar_material() != applied {
            ui.set_mac_sidebar_material(applied);
        }
        EventResult::Propagate
    });
}

#[cfg(not(any(windows, target_os = "macos")))]
pub fn attach(_: &crate::application::ConnectWindow) {}
