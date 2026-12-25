// Package darwin is the macOS layer under package window: an
// Objective-C runtime bridge built on radlib-go/sys/ffi (no cgo), plus
// the few C APIs the window backend needs (IOSurface for framebuffers,
// Core Foundation basics, and the keyboard layout for text input).
// Apps use package window instead.
//
// # When to use it
//
// Use it to reach a macOS API that radui does not wrap, or when working
// on the macOS backend. Its Objective-C API exists only when building
// for macOS. It is a thin layer and does not hide Objective-C's memory
// rules. Do not use it for windows,
// input or drawing; package window and package widget do that, the same
// on every platform.
//
// # Quick start
//
// Load the system libraries, open an autorelease pool, and send messages.
// PoolPush locks the goroutine to its OS thread, so pop the pool on the
// same goroutine:
//
//	if err := darwin.Load(); err != nil {
//		return err
//	}
//	pool := darwin.PoolPush()
//	defer darwin.PoolPop(pool)
//	info := darwin.Class("NSProcessInfo").Send("processInfo")
//	fmt.Println(info.Send("operatingSystemVersionString").GoString())
//
// AppKit objects may be used only from the main thread, the goroutine that
// called window.NewApp. Once Load has succeeded, Class and Sel may be
// called from any goroutine.
//
// Nothing here calls back from C into Go, which radlib-go/sys/ffi does
// not support. The window backend is built around that: it pulls events
// with -[NSApplication nextEventMatchingMask:...], polls window state,
// and routes button and menu actions to an NSMutableArray it inspects.
//
// Where AppKit insists on calling an object (input methods, drag and
// drop), DefineClass makes a class whose methods are all radlib-go's
// ffi.Stub: SetReply sets what each selector answers, and Recorded
// returns the calls that asked to be recorded, once control is back in
// Go. Call.Arg and ID.Text read their arguments. Objects a reply retains
// or copies (Reply.Retain, Reply.Copy) must be released after reading.
//
// # Status
//
// Experimental: this is the macOS side of package window. The tests, and
// package window's end-to-end tests built on it, run on GitHub's Macs
// (Apple silicon), and before 0.7.0 they passed on a real Mac (Apple
// silicon, macOS 27), the clipboard test apart, which was left out there.
// Intel Macs (amd64) are compiled and vetted only. Package a11y's
// NSAccessibility adapter uses this package; it is tested in-process and
// tried with VoiceOver: a short check passed (1.0); a longer one (0.3)
// found faults, which are fixed since, and has not been repeated; later
// checks of trees, tables, long lists and Markdown lists on macOS 27 were
// driven by a script.
package darwin
