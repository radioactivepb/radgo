//go:build !unix

package dirs

import "io/fs"

// sameDevice is true where the file information names no device: a drive
// mounted on a folder is judged like the folder above it.
func sameDevice(a, b fs.FileInfo) bool { return true }
