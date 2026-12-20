//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package fswatch

// newNative falls back to polling where there is no notification API.
func newNative(w *Watcher) (backend, error) { return newPoller(w, fallbackPollInterval) }
