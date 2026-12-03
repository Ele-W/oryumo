//go:build ignore

// 此程序只在打包时按显式文件路径运行，检查实际发行程序的架构与额外运行库依赖。
package main

import (
	"debug/pe"
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "请指定需要验证的 Windows 程序")
		os.Exit(1)
	}
	for _, path := range os.Args[1:] {
		if err := verify(path); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println("Windows 程序架构与独立运行依赖检查通过")
}

// verify 使用 PE 导入表判断运行库依赖，不通过启动任意下载程序推测兼容性。
func verify(path string) error {
	file, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("无法读取 Windows 程序：%w", err)
	}
	defer file.Close()
	if file.Machine != pe.IMAGE_FILE_MACHINE_AMD64 {
		return fmt.Errorf("本期安装包仅允许 Windows x64 程序")
	}
	// Go 的 PE ImportedLibraries 目前仍返回空列表；从实际导入符号的库名部分检查依赖。
	// Windows 程序必需导入系统函数，空列表也拒绝，避免把未读取到的导入表当作通过。
	symbols, err := file.ImportedSymbols()
	if err != nil {
		return fmt.Errorf("无法检查 Windows 程序依赖：%w", err)
	}
	if len(symbols) == 0 {
		return fmt.Errorf("Windows 程序导入表为空，无法确认运行库依赖")
	}
	for _, symbol := range symbols {
		separator := strings.LastIndexByte(symbol, ':')
		if separator < 0 {
			return fmt.Errorf("Windows 程序导入符号格式无效")
		}
		library := symbol[separator+1:]
		upper := strings.ToUpper(library)
		if strings.HasPrefix(upper, "VCRUNTIME") || strings.HasPrefix(upper, "MSVCP") || strings.HasPrefix(upper, "CONCRT") {
			return fmt.Errorf("发行程序仍依赖额外 C++ 运行库：%s，请使用静态运行库重新构建", library)
		}
	}
	return nil
}
