//go:build windows

package main

import "git.radon.win/radon/radgo/radlib/sys/win32"

// frontWindow is the window the user works in: the console qa2sys was
// started from.
func frontWindow() uintptr { return uintptr(win32.GetForegroundWindow()) }
