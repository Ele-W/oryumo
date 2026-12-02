package common

import (
	"os"
	"path/filepath"
	"runtime"
)

// GetRunPath 优先使用已安装配置目录，否则使用当前程序目录。
// Windows 安装目录为 C:\Program Files\oryumo，其他系统为 /etc/oryumo。
func GetRunPath() string {
	var path string
	if path = GetInstallPath(); !FileExists(path) {
		return GetAppPath()
	}
	return path
}

// GetInstallPath 返回当前系统约定的产品安装目录。
func GetInstallPath() string {
	var path string
	if IsWindows() {
		path = `C:\Program Files\oryumo`
	} else {
		path = "/etc/oryumo"
	}
	return path
}

// GetAppPath 返回可执行程序所在目录的绝对路径。
func GetAppPath() string {
	if path, err := filepath.Abs(filepath.Dir(os.Args[0])); err == nil {
		return path
	}
	return os.Args[0]
}

// IsWindows 判断当前系统是否为 Windows。
func IsWindows() bool {
	if runtime.GOOS == "windows" {
		return true
	}
	return false
}

// GetLogPath 返回服务端日志路径。
func GetLogPath() string {
	var path string
	if IsWindows() {
		path = filepath.Join(GetAppPath(), "oryumo.log")
	} else {
		path = "/var/log/oryumo.log"
	}
	return path
}

// GetOryumoClientLogPath 返回传统客户端日志路径。
func GetOryumoClientLogPath() string {
	var path string
	if IsWindows() {
		path = filepath.Join(GetAppPath(), "oryumo-client.log")
	} else {
		path = "/var/log/oryumo-client.log"
	}
	return path
}

// GetTmpPath 返回进程运行状态文件的目录。
func GetTmpPath() string {
	var path string
	if IsWindows() {
		path = GetAppPath()
	} else {
		path = "/tmp"
	}
	return path
}

// GetConfigPath 返回传统客户端配置文件路径。
func GetConfigPath() string {
	var path string
	if IsWindows() {
		path = filepath.Join(GetAppPath(), "conf/oryumo-client.conf")
	} else {
		path = "conf/oryumo-client.conf"
	}
	return path
}
