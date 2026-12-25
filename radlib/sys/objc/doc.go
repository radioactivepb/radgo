// Package objc calls Objective-C and the macOS frameworks from pure Go,
// without cgo, on top of sys/ffi. It is darwin-only; on other systems it
// is empty.
//
// Objects are ID values and messages are sent with Send and its typed
// variants:
//
//	if err := objc.Load(); err != nil { ... }
//	pool := objc.PoolPush()
//	defer objc.PoolPop(pool)
//	s := objc.String("hello")            // autoreleased NSString
//	n := s.SendUint("length")            // 5
//	arr := objc.Class("NSMutableArray").Send("array")
//	arr.Send("addObject:", s)
//
// Frameworks beyond Foundation and CoreFoundation are opened with
// Framework; C functions and globals in any loaded image are found with
// Func and Global.
//
// This package makes no delegates and no blocks that run Go code
// (sys/ffi's NewCallback gives a C function pointer to build them with).
// Many APIs that want one can be used without: a Collector, an
// NSMutableArray as the target of an action or the observer of a
// notification, with addObject: as the selector, collects the senders for
// the program to poll; and NoopBlock is a completion block that does
// nothing, for APIs that insist on one.
//
// An Objective-C exception, such as one for a selector the object does
// not have, cannot be caught and ends the process.
//
// # Threads
//
// AppKit (NSApplication, windows, menus, status items) must be used from
// the process's main thread. Go runs init functions and main on that
// thread, so a program that uses AppKit locks the main goroutine there
// with runtime.LockOSThread in an init function of package main (or of a
// package it imports, as radui's window package does) and makes those
// calls from it. Foundation and most C APIs may be used from any
// goroutine. Autorelease pools are per thread; PoolPush locks the
// goroutine to its thread until PoolPop.
//
// # Struct arguments
//
// AddArgs passes Point, Size and Rect field by field. That matches the C
// convention while enough floating-point registers are left (eight in
// all); a struct that would straddle the last register and the stack is
// not supported (C passes it whole on the stack).
//
// # Panics
//
// AddArgs panics on an argument of an unsupported type (the supported
// ones are ID, SEL, uintptr, int, int32, uint32, int64, uint64, bool,
// float64, unsafe.Pointer, Point, Size and Rect); it makes no call and
// does not need Load. Send and its typed variants panic on an unsupported
// argument and on a failed call. CallFunc panics on an unsupported
// argument too, although it returns an error for a missing symbol or a
// failed call. Class, Func, Global, New, String, PoolPush and PoolPop,
// and the calls built on them, panic if they run before Load has
// succeeded; so does Send. Sel panics on a name containing NUL. Call Load
// first and check its error.
//
// # Status
//
// Experimental: it is built on sys/ffi, which is Experimental, and its
// AddArgs takes that package's Frame.
//
// The live smoke tests in objc_darwin_test.go run on GitHub's Macs (Apple
// silicon) and have passed on a real Mac (macOS 27). Intel Macs (amd64)
// are compiled and vetted only. The package is empty on other systems.
package objc
