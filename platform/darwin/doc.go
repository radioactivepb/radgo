// Package darwin is the macOS layer under package window: an
// Objective-C runtime bridge built on radlib-go/sys/ffi (no cgo), plus
// the few C APIs the window backend needs (IOSurface for framebuffers,
// Core Foundation basics, and the keyboard layout for text input).
// Apps use package window instead.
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
// Experimental, with the macOS side of package window: the live tests
// passed on macOS 27 (arm64, and amd64 under Rosetta) on 2026-12-08, but
// changes since then have only been compiled for macOS, not run, and
// accessibility (NSAccessibility, VoiceOver) is not there yet.
package darwin
