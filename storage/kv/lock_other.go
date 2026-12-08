//go:build !unix

package kv

import "os"

// Without flock the database is not protected from other processes.
func lockFile(f *os.File, exclusive bool) error { return nil }
func unlockFile(f *os.File)                     {}
