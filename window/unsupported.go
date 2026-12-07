//go:build !linux && !darwin

package window

func newBackend(*App) (backend, error) { return nil, ErrUnsupported }
