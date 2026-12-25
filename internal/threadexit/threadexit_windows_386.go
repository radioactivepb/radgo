package threadexit

import "runtime"

// Unlock gives the calling goroutine's thread back to the scheduler. Call
// it for a locked thread that is fit for other goroutines again.
func Unlock() { runtime.UnlockOSThread() }

// Park blocks for good, so that the calling goroutine keeps its thread and
// no other goroutine runs on it. Call it for a thread that is not fit for
// reuse; the thread stays until the process ends.
func Park() { select {} }
