//go:build !darwin && !linux

package fontfile

import (
	"errors"
	"io/fs"
	"os"
)

// mapFile maps no file here: the caller reads it. Only macOS has files to
// map (see Map and sealed).
func mapFile(string, *os.File, fs.FileInfo) ([]byte, error) { return nil, errors.ErrUnsupported }
