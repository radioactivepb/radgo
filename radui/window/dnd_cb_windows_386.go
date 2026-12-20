//go:build windows && 386

package window

import "syscall"

// dropTargetPointCallbacks makes IDropTarget's DragEnter, DragOver and
// Drop callbacks for 32-bit Windows. COM methods are stdcall there, and
// the POINTL passed by value takes two 4-byte stack slots, x then y, so
// each callback has one more argument than on 64-bit Windows. The
// argument count must be exact: syscall.NewCallback derives from it how
// many bytes the callback pops off the stack on return.
func dropTargetPointCallbacks() (enter, over, drop uintptr) {
	enter = syscall.NewCallback(func(this, data, keys, x, y, effect uintptr) uintptr {
		return targetEnter(this, data, uint32(keys), int32(x), int32(y), effect)
	})
	over = syscall.NewCallback(func(this, keys, x, y, effect uintptr) uintptr {
		return targetOver(this, uint32(keys), int32(x), int32(y), effect)
	})
	drop = syscall.NewCallback(func(this, data, keys, x, y, effect uintptr) uintptr {
		return targetDrop(this, data, uint32(keys), int32(x), int32(y), effect)
	})
	return enter, over, drop
}
