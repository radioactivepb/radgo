//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly

package fswatch

import "time"

// newNative falls back to polling where there is no notification API.
func newNative(w *Watcher) (backend, error) { return newPoller(w, 500*time.Millisecond) }
