//! 将个人工作台的首行延伸到 Windows 标题栏，复用原版窗口按钮和系统拖动、缩放行为。

use slint::winit_030::{
    EventResult, WinitWindowAccessor,
    winit::raw_window_handle::{HasWindowHandle, RawWindowHandle},
};
use windows_sys::Win32::{
    Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM},
    Graphics::{
        Dwm::{DwmDefWindowProc, DwmExtendFrameIntoClientArea},
        Gdi::ScreenToClient,
    },
    UI::{
        Controls::MARGINS,
        HiDpi::{GetDpiForWindow, GetSystemMetricsForDpi},
        Shell::{DefSubclassProc, RemoveWindowSubclass, SetWindowSubclass},
        WindowsAndMessaging::*,
    },
};

// Slint 使用逻辑像素，系统消息使用物理像素，两者始终由同一行高换算。
const CAPTION_HEIGHT: i32 = 48;
// 与共用组件一致，更新、仓库和设置各占 36 像素，三个窗口按钮各占 46 像素。
const ACTION_WIDTH: i32 = 36 * 3 + 46 * 3;
const SUBCLASS_ID: usize = 0x4f524359;

/// Winit 进入事件循环后才保证句柄可用，首次收到原生事件时再同步界面的标题行。
pub fn attach(window: &slint::Window, set_height: impl Fn(f32) + 'static) {
    let mut attempted = false;
    window.on_winit_window_event(move |window, _| {
        if !attempted && let Some(installed) = install(window) {
            attempted = true;
            if installed {
                set_height(CAPTION_HEIGHT as f32);
            }
        }
        EventResult::Propagate
    });
}

/// 只在 HWND 所在线程操作。扩展失败时撤销子类，让 Windows 完整绘制标准标题栏。
fn install(window: &slint::Window) -> Option<bool> {
    window.with_winit_window(|native| {
        let Ok(handle) = native.window_handle() else {
            return false;
        };
        let RawWindowHandle::Win32(handle) = handle.as_raw() else {
            return false;
        };
        let hwnd = handle.hwnd.get() as HWND;
        // 安全性：句柄来自当前存活窗口，扩展及子类回调均在创建窗口的线程上使用。
        unsafe {
            if SetWindowSubclass(hwnd, Some(frame_proc), SUBCLASS_ID, 0) == 0 {
                return false;
            }
            if !extend_frame(hwnd)
                || SetWindowPos(
                    hwnd,
                    std::ptr::null_mut(),
                    0,
                    0,
                    0,
                    0,
                    SWP_NOSIZE | SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE | SWP_FRAMECHANGED,
                ) == 0
            {
                RemoveWindowSubclass(hwnd, Some(frame_proc), SUBCLASS_ID);
                DwmExtendFrameIntoClientArea(hwnd, &MARGINS::default());
                return false;
            }
        }
        true
    })
}

/// 每次换屏或合成器状态变化时，按当前窗口的 DPI 重新设置顶部扩展高度。
unsafe fn extend_frame(hwnd: HWND) -> bool {
    // 安全性：系统只在同步调用期间读取边距结构。
    unsafe {
        let dpi = GetDpiForWindow(hwnd).max(96) as i32;
        let margins = MARGINS {
            cyTopHeight: (CAPTION_HEIGHT * dpi + 48) / 96,
            ..Default::default()
        };
        DwmExtendFrameIntoClientArea(hwnd, &margins) >= 0
    }
}

/// 调整客户区的上边界与顶行的鼠标命中区域，保留系统的工作区计算和边框缩放。
unsafe extern "system" fn frame_proc(
    hwnd: HWND,
    msg: u32,
    wp: WPARAM,
    lp: LPARAM,
    _: usize,
    _: usize,
) -> LRESULT {
    // 安全性：系统在回调有效期内提供当前窗口句柄及与消息匹配的参数。
    unsafe {
        if msg == WM_NCCALCSIZE && lp != 0 {
            // 两种消息格式都以目标 RECT 起始。先让 Windows 确定边框，再扩展顶部。
            let bounds = lp as *mut RECT;
            let top = (*bounds).top;
            DefSubclassProc(hwnd, msg, wp, lp);
            let dpi = GetDpiForWindow(hwnd).max(96);
            let inset = if IsZoomed(hwnd) != 0 {
                GetSystemMetricsForDpi(SM_CYSIZEFRAME, dpi)
                    + GetSystemMetricsForDpi(SM_CXPADDEDBORDER, dpi)
            } else {
                0
            };
            (*bounds).top = top + inset;
            return 0;
        }

        if msg == WM_NCHITTEST {
            let mut point = POINT {
                x: lp as i16 as i32,
                y: (lp >> 16) as i16 as i32,
            };
            let mut client = RECT::default();
            if ScreenToClient(hwnd, &mut point) != 0 && GetClientRect(hwnd, &mut client) != 0 {
                let dpi = GetDpiForWindow(hwnd).max(96);
                let scale = |value: i32| (value * dpi as i32 + 48) / 96;
                if (0..client.right).contains(&point.x)
                    && (0..scale(CAPTION_HEIGHT)).contains(&point.y)
                {
                    // 普通窗口的上沿和两个角交给系统缩放；最大化后整行均可点击或拖动。
                    let border = GetSystemMetricsForDpi(SM_CYSIZEFRAME, dpi)
                        + GetSystemMetricsForDpi(SM_CXPADDEDBORDER, dpi);
                    if IsZoomed(hwnd) == 0 && point.y < border {
                        return (if point.x < border {
                            HTTOPLEFT
                        } else if point.x >= client.right - border {
                            HTTOPRIGHT
                        } else {
                            HTTOP
                        }) as LRESULT;
                    }
                    // 工具及窗口按钮接收指针事件，品牌与留白交给系统拖动或双击。
                    return (if point.x >= client.right - scale(ACTION_WIDTH) {
                        HTCLIENT
                    } else {
                        HTCAPTION
                    }) as LRESULT;
                }
            }
        }
        let mut result = 0;
        if DwmDefWindowProc(hwnd, msg, wp, lp, &mut result) != 0 {
            return result;
        }
        if msg == WM_DPICHANGED || msg == WM_DWMCOMPOSITIONCHANGED {
            let result = DefSubclassProc(hwnd, msg, wp, lp);
            extend_frame(hwnd);
            return result;
        }
        if msg == WM_NCDESTROY {
            RemoveWindowSubclass(hwnd, Some(frame_proc), SUBCLASS_ID);
        }
        DefSubclassProc(hwnd, msg, wp, lp)
    }
}
