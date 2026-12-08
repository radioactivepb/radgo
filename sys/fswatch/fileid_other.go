//go:build !unix

package fswatch

import "io/fs"

type fileID struct{}

func (f fileID) valid() bool { return false }

func idOf(fs.FileInfo) fileID { return fileID{} }

func isNotDir(error) bool { return false }
