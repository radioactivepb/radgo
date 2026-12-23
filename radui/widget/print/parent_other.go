//go:build !darwin

package print

// parentOfView is only called on macOS.
func parentOfView(uintptr) string { return "" }
