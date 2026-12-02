//go:build windows

// oryumo-desktop 是 Windows 原生窗口；WebView 随窗口退出，独立 Agent 继续运行。
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Ele-W/oryumo/v2/internal/desktop"
	"github.com/Ele-W/oryumo/v2/internal/desktopui"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "桌面启动失败：", err)
	}
}

// run 保留系统窗口装饰，后台进程的启动不依赖任何远程页面或用户输入的可执行路径。
func run() error {
	base, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	data := flag.String("data-dir", filepath.Join(base, "OryumoConnect"), "当前 OS 用户的 OryumoConnect 独立数据目录")
	flag.Parse()
	// 按完整产品前缀校验目录，避免品牌名称长度变化导致合法目录被拒绝。
	if !strings.HasPrefix(filepath.Base(*data), "OryumoConnect") {
		return fmt.Errorf("数据目录名必须以 OryumoConnect 开头")
	}
	assets, err := desktopui.Assets()
	if err != nil {
		return err
	}
	if _, err = fs.ReadFile(assets, "index.html"); err != nil {
		return fmt.Errorf("请先在 apps/desktop 执行 npm ci 和 npm run build")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	agentPath := filepath.Join(filepath.Dir(executable), "oryumo-agent.exe")
	app := desktop.New(*data, func() error {
		if _, err := os.Stat(agentPath); err != nil {
			return fmt.Errorf("未找到同目录的 oryumo-agent.exe，请使用完整桌面包")
		}
		process, err := desktop.SpawnAgent(agentPath, *data)
		if err != nil {
			return fmt.Errorf("无法启动后台服务：%w", err)
		}
		return process.Release()
	})
	return wails.Run(&options.App{Title: "Oryumo Connect", Width: 1000, Height: 740, MinWidth: 780, MinHeight: 580, HideWindowOnClose: false, AssetServer: &assetserver.Options{Assets: assets}, Bind: []interface{}{app}, BackgroundColour: options.NewRGB(255, 255, 255),
		OnStartup: func(ctx context.Context) {
			desktop.ConfigureWindow(app, func() { runtime.Quit(ctx) }, func(text string) error { return runtime.ClipboardSetText(ctx, text) })
		},
		OnShutdown: func(context.Context) { app.ShutdownWindow() },
		Windows:    &windows.Options{Theme: windows.SystemDefault, WebviewUserDataPath: filepath.Join(*data, "webview"), DisableWindowIcon: true, BackdropType: windows.None},
	})
}
