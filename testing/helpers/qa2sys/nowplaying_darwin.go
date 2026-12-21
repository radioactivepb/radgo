//go:build darwin

package main

import (
	"runtime"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// The main goroutine stays on the main thread, where AppKit's run loop
// must run.
func init() { runtime.LockOSThread() }

func openTestWindow() uintptr { return 0 }

// runMainLoop runs NSApplication's run loop on the main thread, so
// MediaPlayer can deliver commands, and calls finish on another
// goroutine (finish exits the program). It returns false when AppKit
// cannot be loaded.
func runMainLoop(finish func()) bool {
	if objc.Framework("AppKit") != nil {
		return false
	}
	app := objc.Class("NSApplication").Send("sharedApplication")
	if app == 0 {
		return false
	}
	app.Send("setActivationPolicy:", 1) // Accessory: no Dock icon
	go finish()
	app.Send("run")
	return true
}
