//go:build !windows

package main

func captureFocusWindow() uintptr { return 0 }

func restoreFocusWindow(uintptr) {}
