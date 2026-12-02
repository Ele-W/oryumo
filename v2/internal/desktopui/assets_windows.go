//go:build windows

// Package desktopui 仅嵌入专用桌面资源，不加载 Web 管理后台或外部网页。
package desktopui

import (
	"embed"
	"io/fs"
)

//go:embed all:web
var resources embed.FS

// Assets 在构建桌面界面后返回只读资源树。
func Assets() (fs.FS, error) { return fs.Sub(resources, "web") }
