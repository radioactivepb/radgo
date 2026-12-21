//go:build !windows && !darwin

package main

func openTestWindow() uintptr { return 0 }

// runMainLoop is for macOS only.
func runMainLoop(func()) bool { return false }
