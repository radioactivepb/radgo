//go:build !linux && !darwin && !windows

package window

func newBackend(*App) (backend, error) { return nil, ErrUnsupported }

func newDesktop(*App) desktop { return nil }
