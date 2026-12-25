//go:build !unix

package fileop

import "io/fs"

// fileID is for file systems that list a name otherwise than it was
// given, which is not known to happen here: HFS+ is read on Unix.
func fileID(fs.FileInfo) (id [2]uint64, ok bool) { return id, false }
