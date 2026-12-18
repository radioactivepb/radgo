//go:build unix && !darwin && !ios

package fontconfig

import (
	"context"
	"errors"
	"fmt"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

const (
	portalName = "org.freedesktop.portal.Desktop"
	portalPath = "/org/freedesktop/portal/desktop"
	portalIf   = "org.freedesktop.portal.Settings"
)

func readDesktop(ctx context.Context, opt *DesktopOptions) (*Desktop, error) {
	getenv := getenvOr(opt.Getenv)
	d := &Desktop{}
	kde := isKDE(getenv)
	if kde && readKDE(opt, getenv, d) {
		d.Source = "kde"
		return d, nil
	}
	bus := opt.Bus
	if bus == nil {
		var err error
		bus, err = dbus.SessionClientContext(ctx)
		if err != nil {
			if kde {
				d.Source = "kde" // rendering keys may still have been read
			}
			return d, fmt.Errorf("%w: %w", ErrNoDesktop, err)
		}
		defer bus.Close()
	}
	read := func(ctx context.Context, ns, key string) (any, error) {
		vs, err := bus.Call(ctx, portalName, portalPath, portalIf, "ReadOne", "ss", ns, key)
		var ce *dbus.CallError
		if errors.As(err, &ce) && ce.Name == "org.freedesktop.DBus.Error.UnknownMethod" {
			// Settings version 1 has only Read, whose value some
			// versions wrap in a second variant (decoding unwraps it).
			vs, err = bus.Call(ctx, portalName, portalPath, portalIf, "Read", "ss", ns, key)
		}
		if err != nil {
			return nil, err
		}
		if len(vs) != 1 {
			return nil, errors.New("fontconfig: bad settings portal reply")
		}
		return vs[0], nil
	}
	found, err := readPortal(ctx, read, kde, d)
	if found {
		d.Source = "portal"
		return d, nil
	}
	if kde {
		d.Source = "kde"
	}
	if err != nil {
		return d, fmt.Errorf("%w: %w", ErrNoDesktop, err)
	}
	return d, ErrNoDesktop
}
