//go:build !unix && !windows

package kv

import "os"

// Platforms with neither flock nor LockFileEx (js/wasm, wasip1, plan9) get no
// file lock: the database is not protected from other processes, nor from a
// second Open in the same process, and Open never returns ErrLocked.
func lockFile(f *os.File, exclusive bool) error { return nil }
func unlockFile(f *os.File)                     {}

const fileLocking = false
