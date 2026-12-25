//go:build !(windows && 386)

package threadexit

// Unlock does nothing here: the thread ends with its goroutine.
func Unlock() {}

// Park does nothing here: the thread ends with its goroutine.
func Park() {}
