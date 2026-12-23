package main

import (
	"runtime"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

func init() {
	// AppKit wants the main thread: keep main on it.
	runtime.LockOSThread()
	ownWindow = macOwnWindow
}

// macOwnWindow opens a titled window filled with sRGB 153,102,51 and
// runs the run loop for half a second so it is drawn. It returns the
// window's CGWindowID (its windowNumber).
func macOwnWindow() (uintptr, func(), error) {
	if err := objc.Framework("AppKit"); err != nil {
		return 0, nil, err
	}
	pool := objc.PoolPush()
	app := objc.Class("NSApplication").Send("sharedApplication")
	app.Send("setActivationPolicy:", 0) // regular, so the window can come to the front
	var r objc.Rect
	r.Origin.X, r.Origin.Y, r.Size.W, r.Size.H = 200, 200, 400, 300
	const titledClosableMiniaturizableResizable, backingBuffered = 15, 2
	w := objc.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
		r, uint64(titledClosableMiniaturizableResizable), uint64(backingBuffered), false)
	w.Send("setReleasedWhenClosed:", false)
	w.Send("setTitle:", objc.String("qa2sys screenshot"))
	w.Send("setBackgroundColor:", objc.Class("NSColor").Send("colorWithSRGBRed:green:blue:alpha:", 0.6, 0.4, 0.2, 1.0))
	w.Send("makeKeyAndOrderFront:", objc.ID(0))
	app.Send("activateIgnoringOtherApps:", true)
	objc.Class("NSRunLoop").Send("currentRunLoop").Send("runUntilDate:",
		objc.Class("NSDate").Send("dateWithTimeIntervalSinceNow:", 0.5))
	id := w.SendUint("windowNumber")
	return uintptr(id), func() {
		w.Send("close")
		w.Release()
		objc.PoolPop(pool)
	}, nil
}
