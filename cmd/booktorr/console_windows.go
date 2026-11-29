//go:build windows

package main

import "syscall"

var (
	kernel32Console  = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleCP = kernel32Console.NewProc("SetConsoleOutputCP")
	procSetConsoleIn = kernel32Console.NewProc("SetConsoleCP")
	utf8CodePage     = uintptr(65001)
)

// setupConsole switches the Windows console to UTF-8 so the Cyrillic banner and
// console commands are readable instead of the default OEM code page mojibake.
// It is best-effort: redirected output and Windows Terminal profiles that
// already use UTF-8 keep working.
func initConsoleUTF8() {
	_, _, _ = procSetConsoleCP.Call(utf8CodePage)
	_, _, _ = procSetConsoleIn.Call(utf8CodePage)
}
