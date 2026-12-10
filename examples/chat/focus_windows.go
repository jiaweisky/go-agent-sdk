//go:build windows

package main

import (
	"runtime"
	"syscall"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procIsWindow                 = user32.NewProc("IsWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procShowWindow               = user32.NewProc("ShowWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procGetWindowThreadProcessID = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")

	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

const swRestore = 9

func captureFocusWindow() uintptr {
	window, _, _ := procGetForegroundWindow.Call()

	return window
}

// restoreFocusWindow returns focus to the recorded window. SetForegroundWindow is
// restricted for a process that is not itself foreground, so attach to the
// foreground thread's input queue first; this is the standard way for a console
// or daemon to reclaim focus that an app stole during a turn.
func restoreFocusWindow(window uintptr) {
	if window == 0 {
		return
	}

	if valid, _, _ := procIsWindow.Call(window); valid == 0 {
		return
	}

	if iconic, _, _ := procIsIconic.Call(window); iconic != 0 {
		procShowWindow.Call(window, swRestore)
	}

	// Keep this goroutine on one OS thread so the thread id used for
	// AttachThreadInput stays valid across the calls.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	foreground, _, _ := procGetForegroundWindow.Call()
	if foreground != 0 && foreground != window {
		foregroundThread, _, _ := procGetWindowThreadProcessID.Call(foreground, 0)
		currentThread, _, _ := procGetCurrentThreadID.Call()
		if foregroundThread != 0 && foregroundThread != currentThread {
			procAttachThreadInput.Call(currentThread, foregroundThread, 1)
			procSetForegroundWindow.Call(window)
			procBringWindowToTop.Call(window)
			procAttachThreadInput.Call(currentThread, foregroundThread, 0)

			return
		}
	}

	procSetForegroundWindow.Call(window)
	procBringWindowToTop.Call(window)
}
