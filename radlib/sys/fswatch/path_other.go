//go:build !windows

package fswatch

import "os"

// listDir is os.ReadDir; path_windows.go has why Windows differs.
func listDir(path string) ([]os.DirEntry, error) { return os.ReadDir(path) }
