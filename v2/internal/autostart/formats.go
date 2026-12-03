package autostart

import (
	"bytes"
	"encoding/xml"
	"strings"
)

// xmlText 使用标准 XML 编码器保护含中文、空格或特殊字符的程序与证书路径。
func xmlText(value string) string {
	var output bytes.Buffer
	_ = xml.EscapeText(&output, []byte(value))
	return output.String()
}

// launchAgent 生成当前用户登录后启动的定义，不把登记密钥或环境变量写入文件。
func launchAgent(spec Spec, logDirectory string) []byte {
	var output strings.Builder
	output.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" + `<plist version="1.0"><dict><key>Label</key><string>` + xmlText(spec.ID) + `</string><key>ProgramArguments</key><array>`)
	for _, argument := range append([]string{spec.Executable}, spec.Arguments...) {
		output.WriteString("<string>" + xmlText(argument) + "</string>")
	}
	output.WriteString(`</array><key>RunAtLoad</key><true/>`)
	// 窗口和一次性后台启动器正常退出后均不应被登录管理器重新拉起。
	if !desktopID(spec.ID) {
		output.WriteString(`<key>KeepAlive</key><true/><key>ThrottleInterval</key><integer>15</integer><key>ProcessType</key><string>Background</string>`)
	}
	output.WriteString(`<key>StandardOutPath</key><string>` + xmlText(logDirectory+"/"+spec.ID+".out.log") + `</string>`)
	output.WriteString(`<key>StandardErrorPath</key><string>` + xmlText(logDirectory+"/"+spec.ID+".err.log") + `</string></dict></plist>` + "\n")
	return []byte(output.String())
}

// systemdArgument 同时处理参数引用、百分号说明符与环境变量展开，不通过 shell 执行。
func systemdArgument(value string) string {
	replacer := strings.NewReplacer("\\", "\\\\", `"`, `\"`, "%", "%%", "$", "$$")
	return `"` + replacer.Replace(value) + `"`
}

// userService 仅绑定当前用户的默认会话目标，enable 时不使用 --now，不重启当前连接。
func userService(spec Spec) []byte {
	arguments := make([]string, 0, len(spec.Arguments)+1)
	for _, argument := range append([]string{spec.Executable}, spec.Arguments...) {
		arguments = append(arguments, systemdArgument(argument))
	}
	return []byte("[Unit]\nDescription=Oryumo device connection\nAfter=network-online.target\n\n[Service]\nType=simple\nExecStart=" + strings.Join(arguments, " ") + "\nRestart=on-failure\nRestartSec=15\n\n[Install]\nWantedBy=default.target\n")
}
