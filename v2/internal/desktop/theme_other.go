//go:build !windows && !darwin && !linux

package desktop

// SystemDark 非交付平台使用稳定的浅色回退，不影响已有后台通信。
func SystemDark() bool { return false }
