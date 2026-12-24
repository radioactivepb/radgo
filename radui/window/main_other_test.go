//go:build !darwin

package window

// onMain runs f: only macOS wants the main thread (main_darwin_test.go).
func onMain(f func()) { f() }
