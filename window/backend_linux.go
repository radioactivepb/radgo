//go:build linux

package window

import (
	"errors"
	"os"
)

// newBackend picks Wayland, falling back to X11 when no compositor
// answers and DISPLAY is set. RADUI_BACKEND=x11 or =wayland forces one;
// it is meant for testing and is not a stable interface.
func newBackend(a *App) (backend, error) {
	switch os.Getenv("RADUI_BACKEND") {
	case "x11":
		return x11OrNil(newX11(a))
	case "wayland":
		return waylandOrNil(newWayland(a))
	}
	wb, werr := newWayland(a)
	if werr == nil {
		return wb, nil
	}
	if os.Getenv("DISPLAY") == "" {
		return nil, werr
	}
	xb, xerr := newX11(a)
	if xerr != nil {
		return nil, errors.Join(werr, xerr)
	}
	return xb, nil
}

// These keep a nil concrete pointer out of the backend interface.
func x11OrNil(b *x11Backend, err error) (backend, error) {
	if err != nil {
		return nil, err
	}
	return b, nil
}

func waylandOrNil(b *wlBackend, err error) (backend, error) {
	if err != nil {
		return nil, err
	}
	return b, nil
}
