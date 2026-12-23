//go:build !unix

package fontconfig

import (
	"io/fs"
	"os"
)

// openFile opens a configuration file or directory for reading.
func openFile(path string) (*os.File, error) { return os.Open(path) }

// fileID identifies a file on this machine.
type fileID struct{}

// idOf reports no identity: without a Unix inode, files are told apart
// by their cleaned paths only (the directory-entry and file budgets
// bound the rest).
func idOf(fs.FileInfo) (fileID, bool) { return fileID{}, false }
