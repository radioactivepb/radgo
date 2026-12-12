//go:build windows && !386

package window

import "syscall"

// dropTargetPointCallbacks makes IDropTarget's DragEnter, DragOver and
// Drop callbacks for 64-bit Windows. Their POINTL argument is passed by
// value; at 8 bytes it fits one register on amd64 (Microsoft x64 calling
// convention) and on arm64 (AAPCS64, composites of up to 16 bytes go in
// general registers), so it arrives as one uintptr: x in the low 32
// bits, y in the high. DWORD arguments arrive in 64-bit registers whose
// upper halves are undefined, so they are cut to 32 bits.
func dropTargetPointCallbacks() (enter, over, drop uintptr) {
	enter = syscall.NewCallback(func(this, data, keys, pt, effect uintptr) uintptr {
		x, y := pointLParts(uint64(pt))
		return targetEnter(this, data, uint32(keys), x, y, effect)
	})
	over = syscall.NewCallback(func(this, keys, pt, effect uintptr) uintptr {
		x, y := pointLParts(uint64(pt))
		return targetOver(this, uint32(keys), x, y, effect)
	})
	drop = syscall.NewCallback(func(this, data, keys, pt, effect uintptr) uintptr {
		x, y := pointLParts(uint64(pt))
		return targetDrop(this, data, uint32(keys), x, y, effect)
	})
	return enter, over, drop
}
