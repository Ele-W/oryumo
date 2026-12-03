//go:build windows

package desktop

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// openFileName 对应 Windows OPENFILENAMEW；指针字段按当前平台自然对齐。
// 系统对话框只返回用户明确选择的现有文件，取消时不触发导入或连接。
type openFileName struct {
	Size            uint32
	Owner, Instance windows.Handle
	Filter          *uint16
	CustomFilter    *uint16
	MaxCustomFilter uint32
	FilterIndex     uint32
	File            *uint16
	MaxFile         uint32
	FileTitle       *uint16
	MaxFileTitle    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefaultExt      *uint16
	CustomData      uintptr
	Hook            uintptr
	TemplateName    *uint16
	Reserved        uintptr
	ReservedSize    uint32
	FlagsEx         uint32
}

// selectClientConfig 使用系统文件选择器，禁止更改进程工作目录，不接受命令或脚本。
func selectClientConfig() (string, error) {
	library := windows.NewLazySystemDLL("comdlg32.dll")
	buffer := make([]uint16, 32768)
	filter, _ := windows.UTF16FromString("Oryumo 接入配置 (*.oryumo.json;*.json)")
	pattern, _ := windows.UTF16FromString("*.oryumo.json;*.json")
	filter = append(append(filter, pattern...), 0)
	title, _ := windows.UTF16PtrFromString("导入服务端接入配置")
	request := openFileName{Filter: &filter[0], FilterIndex: 1, File: &buffer[0], MaxFile: uint32(len(buffer)), Title: title, Flags: 0x00080000 | 0x00001000 | 0x00000800 | 0x00000008}
	request.Size = uint32(unsafe.Sizeof(request))
	result, _, _ := library.NewProc("GetOpenFileNameW").Call(uintptr(unsafe.Pointer(&request)))
	if result == 0 {
		code, _, _ := library.NewProc("CommDlgExtendedError").Call()
		if code != 0 {
			return "", errors.New("无法打开配置文件选择器，请稍后重试")
		}
		return "", nil
	}
	return windows.UTF16ToString(buffer), nil
}
