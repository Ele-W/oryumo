//go:build !windows

package desktopupdate

// stopWorkspaceForRollback 本期只扩展 Windows 多服务器交接，其他平台沿用已有更新流程。
func stopWorkspaceForRollback(string) error { return nil }
