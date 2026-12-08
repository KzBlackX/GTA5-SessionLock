//go:build windows

package main

import "syscall"

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleCP    = kernel32.NewProc("SetConsoleCP")
	procSetConsoleOutCP = kernel32.NewProc("SetConsoleOutputCP")
)

// init 把 Windows 控制台切到 UTF-8，否则中文输出会乱码。
func init() {
	_, _, _ = procSetConsoleOutCP.Call(65001)
	_, _, _ = procSetConsoleCP.Call(65001)
}
