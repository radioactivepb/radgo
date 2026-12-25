//go:build darwin

package idle

import (
	"context"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Time returns the time since the last keyboard or mouse input, from
// IOKit's HIDIdleTime.
func Time(ctx context.Context) (time.Duration, error) {
	if err := objc.Framework("IOKit"); err != nil {
		return 0, ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	name := ffi.CString("IOHIDSystem")
	matching, _ := objc.CallFunc("IOServiceMatching", unsafe.Pointer(&name[0]))
	if matching == 0 {
		return 0, ErrUnsupported
	}
	// IOServiceGetMatchingService consumes the matching dictionary.
	svc, _ := objc.CallFunc("IOServiceGetMatchingService", uintptr(0), matching)
	if svc == 0 {
		return 0, ErrUnsupported
	}
	defer objc.CallFunc("IOObjectRelease", svc)
	num, _ := objc.CallFunc("IORegistryEntryCreateCFProperty", svc, objc.String("HIDIdleTime"), uintptr(0), uintptr(0))
	if num == 0 {
		return 0, ErrUnsupported
	}
	ns := objc.ID(num).SendUint("unsignedLongLongValue")
	objc.ID(num).Release()
	return time.Duration(ns), nil
}

// Locked reports whether the screen is locked, from the window server's
// session dictionary.
func Locked(ctx context.Context) (bool, error) {
	if err := objc.Framework("CoreGraphics"); err != nil {
		return false, ErrUnsupported
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	d, _ := objc.CallFunc("CGSessionCopyCurrentDictionary")
	if d == 0 {
		return false, ErrUnsupported
	}
	defer objc.ID(d).Release()
	v := objc.ID(d).Send("objectForKey:", objc.String("CGSSessionScreenIsLocked"))
	return v != 0 && v.SendBool("boolValue"), nil
}

// lockEvents has no source without a run loop; Watch polls instead.
func lockEvents(context.Context) (<-chan bool, func()) { return nil, func() {} }

func newSource(time.Duration) source { return plainSource{} }
