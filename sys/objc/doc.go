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
// C cannot call back into Go (see sys/ffi), so APIs that want a delegate
// or a block are used in callback-free ways: an NSMutableArray as the
// target of an action or the observer of a notification, with addObject:
// as the selector, collects the senders for the program to poll; and
// NoopBlock is a completion block that does nothing, for APIs that
// insist on one.
package objc
