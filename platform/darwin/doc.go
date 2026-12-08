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
// Status: tested on macOS 27 on arm64, and on amd64 under Rosetta.
package darwin
