//go:build unix

package portal

import (
	"context"
	"errors"
)

const ifSettings = "org.freedesktop.portal.Settings"

// ColorScheme is the user's light or dark preference.
type ColorScheme uint32

// Colour scheme preferences, as the appearance portal reports them.
const (
	NoPreference ColorScheme = iota
	Dark
	Light
)

// String returns the ColorScheme as readable text.
func (c ColorScheme) String() string {
	switch c {
	case Dark:
		return "dark"
	case Light:
		return "light"
	}
	return "no preference"
}

// Setting reads one setting, such as ("org.freedesktop.appearance",
// "color-scheme"), as the Go types of dbus.Decoder.Value. A setting the
// desktop does not have is an *Error named
// "org.freedesktop.portal.Error.NotFound"; which keys exist differs
// between desktops.
func (p *Portal) Setting(ctx context.Context, namespace, key string) (any, error) {
	vs, err := p.call(ctx, busName, objPath, ifSettings, "ReadOne", "ss", namespace, key)
	var e *Error
	if errors.As(err, &e) && e.Name == "org.freedesktop.DBus.Error.UnknownMethod" {
		// Settings version 1 has only Read (whose value some versions
		// wrap in a second variant, which decoding unwraps).
		vs, err = p.call(ctx, busName, objPath, ifSettings, "Read", "ss", namespace, key)
	}
	if err != nil {
		return nil, err
	}
	if len(vs) != 1 {
		return nil, errors.New("portal: bad settings reply")
	}
	return vs[0], nil
}

// appearance reads a key of org.freedesktop.appearance. A key the
// desktop does not have is a preference nobody expressed: nil and no
// error.
func (p *Portal) appearance(ctx context.Context, key string) (any, error) {
	v, err := p.Setting(ctx, "org.freedesktop.appearance", key)
	var e *Error
	if errors.As(err, &e) && e.Name == "org.freedesktop.portal.Error.NotFound" {
		return nil, nil
	}
	return v, err
}

// ColorScheme returns the user's color scheme preference, NoPreference
// on a desktop that has none to report.
func (p *Portal) ColorScheme(ctx context.Context) (ColorScheme, error) {
	v, err := p.appearance(ctx, "color-scheme")
	if err != nil {
		return NoPreference, err
	}
	return colorScheme(v), nil
}

func colorScheme(v any) ColorScheme {
	if u, ok := v.(uint32); ok && u <= 2 {
		return ColorScheme(u)
	}
	return NoPreference
}

// AccentColor returns the user's accent colour, with components from 0
// to 1; ok is false when the user hasn't chosen one, and on a desktop
// that does not report one (GNOME 46, for example).
func (p *Portal) AccentColor(ctx context.Context) (r, g, b float64, ok bool, err error) {
	v, err := p.appearance(ctx, "accent-color")
	if err != nil {
		return 0, 0, 0, false, err
	}
	r, g, b, ok = accent(v)
	return r, g, b, ok, nil
}

func accent(v any) (r, g, b float64, ok bool) {
	t, _ := v.([]any)
	if len(t) != 3 {
		return 0, 0, 0, false
	}
	var c [3]float64
	for i, x := range t {
		f, isF := x.(float64)
		if !isF || !(f >= 0 && f <= 1) { // also rejects NaN
			return 0, 0, 0, false
		}
		c[i] = f
	}
	return c[0], c[1], c[2], true
}

// HighContrast reports whether the user asked for higher contrast. It
// is false on a desktop that does not report it (KDE Plasma 5.27 and
// GNOME 46, for example).
func (p *Portal) HighContrast(ctx context.Context) (bool, error) {
	v, err := p.appearance(ctx, "contrast")
	if err != nil {
		return false, err
	}
	u, _ := v.(uint32)
	return u == 1, nil
}

// Watch calls f whenever a setting changes. The Portal's watch
// functions (this, WatchColorScheme, WatchNetwork, WatchPowerSaver) are
// called one at a time, in order, on a goroutine of its own: f may call
// the portal, but the others wait while it runs, and of more than 1024
// changes waiting the oldest are dropped. The returned function stops
// watching.
func (p *Portal) Watch(f func(namespace, key string, value any)) (stop func()) {
	p.mu.Lock()
	id := p.nextW
	p.nextW++
	p.watchers[id] = f
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		delete(p.watchers, id)
		p.mu.Unlock()
	}
}

// WatchColorScheme calls f with the new scheme whenever it changes.
func (p *Portal) WatchColorScheme(f func(ColorScheme)) (stop func()) {
	return p.Watch(func(ns, key string, v any) {
		if ns == "org.freedesktop.appearance" && key == "color-scheme" {
			f(colorScheme(v))
		}
	})
}
