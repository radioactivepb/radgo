//go:build !windows

package filecache

import (
	"os"
	"time"
)

// Open opens an entry file for reading.
func Open(p string) (*os.File, error) { return os.Open(p) }

// Touch sets the modification time of the entry file f, named p.
func Touch(_ *os.File, p string, t time.Time) { os.Chtimes(p, t, t) }
