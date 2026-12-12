//go:build windows

package main

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	shell32DLL     = syscall.NewLazyDLL("shell32.dll")
	procShellExecW = shell32DLL.NewProc("ShellExecuteW")
)

const swShowNormal = 1

// openLocalPath 使用 Windows ShellExecuteW 打开本地目录或文件，避免路径含特殊字符时被 URL 协议错误解析。
func openLocalPath(path string) error {
	verbPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	ret, _, callErr := procShellExecW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(pathPtr)),
		0,
		0,
		uintptr(swShowNormal),
	)
	if ret <= 32 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return fmt.Errorf("无法打开路径：%w", callErr)
		}
		return fmt.Errorf("无法打开路径（系统错误码 %d）", ret)
	}
	return nil
}
