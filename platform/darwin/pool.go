package darwin

import "runtime"

// lockedPush locks the goroutine to its OS thread and runs push, which
// starts an autorelease pool. The lock is undone if push panics, so no
// path leaves it behind without a pool to pop. It has no build tag so
// that it is tested on every platform.
func lockedPush(push func() uintptr) uintptr {
	runtime.LockOSThread()
	ok := false
	defer func() {
		if !ok {
			runtime.UnlockOSThread()
		}
	}()
	p := push()
	ok = true
	return p
}

// lockedPop runs pop on p and then undoes lockedPush's lock, also when
// pop panics.
func lockedPop(pop func(uintptr), p uintptr) {
	defer runtime.UnlockOSThread()
	pop(p)
}
