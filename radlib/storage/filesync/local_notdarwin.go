//go:build !darwin

package filesync

import "os"

// makesSidecars is about macOS. Elsewhere, "._" files that a Mac left on a
// drive are files like any other.
func makesSidecars(*os.File) bool { return false }

// respelled is about FAT and exFAT on macOS.
func respelled(_ *folder, name string, fn func(name string) error) error { return fn(name) }
