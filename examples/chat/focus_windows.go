//go:build windows

package main

import "syscall"

var (
	user32                  = syscall.NewLazyDLL("user32.dll")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procIsWindow            = user32.NewProc("IsWindow")
)

func captureFocusWindow() uintptr {
	window, _, _ := procGetForegroundWindow.Call()

	return window
}

func restoreFocusWindow(window uintptr) {
	if window == 0 {
		return
	}

	if valid, _, _ := procIsWindow.Call(window); valid == 0 {
		return
	}

	_, _, _ = procSetForegroundWindow.Call(window)
}
