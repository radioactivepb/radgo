//go:build !linux

package window

func newBackend(*App) (backend, error) { return nil, ErrUnsupported }
