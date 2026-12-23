//go:build !unix

package atomicfile

import (
	"io/fs"
	"os"
)

func keepOwner(_ *os.File, old fs.FileInfo) fs.FileMode { return old.Mode().Perm() }
