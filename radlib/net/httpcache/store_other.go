//go:build !windows

package httpcache

import (
	"os"
	"time"
)

// openEntry opens an entry file for reading.
func openEntry(p string) (*os.File, error) { return os.Open(p) }

// touch sets the modification time of the entry file f, named p.
func touch(_ *os.File, p string, t time.Time) { os.Chtimes(p, t, t) }
