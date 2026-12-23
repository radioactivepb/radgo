//go:build !darwin

package filesync

import "os"

// makesSidecars is about macOS. Elsewhere, "._" files that a Mac left on a
// drive are files like any other.
func makesSidecars(*os.File) bool { return false }

// composed is about FAT on macOS.
func composed(*folder, string) (string, bool) { return "", false }
