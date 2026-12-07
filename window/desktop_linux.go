//go:build linux

package window

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/sys/portal"
	"git.radon.win/radon/radui-go/gfx"
)

// portalDesktop gets settings and dialogs from the XDG desktop portal,
// which it opens in the background so a slow or missing session bus
// never holds up the app.
type portalDesktop struct {
	app    *App
	ctx    context.Context
	cancel context.CancelFunc
	ready  chan struct{} // closed once p or err is set
	p      *portal.Portal
	err    error

	mu      sync.Mutex
	look    AppearanceEvent
	dialogs map[int]dialogRun
}

type dialogRun struct {
	w      *Window
	cancel context.CancelFunc
}

func newDesktop(a *App) desktop {
	d := &portalDesktop{app: a, ready: make(chan struct{}), dialogs: map[int]dialogRun{}}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	go d.start()
	return d
}

func (d *portalDesktop) start() {
	defer close(d.ready)
	d.p, d.err = portal.Open()
	if d.err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()
	cs, err := d.p.ColorScheme(ctx)
	if err != nil {
		return // no settings portal; dialogs may still work
	}
	look := AppearanceEvent{Scheme: scheme(cs)}
	look.HighContrast, _ = d.p.HighContrast(ctx)
	if r, g, b, ok, err := d.p.AccentColor(ctx); err == nil && ok {
		look.Accent, look.HasAccent = unitColor(r, g, b), true
	}
	d.publish(look)
	d.p.Watch(func(ns, key string, v any) {
		if ns != "org.freedesktop.appearance" {
			return
		}
		d.mu.Lock()
		look := d.look
		d.mu.Unlock()
		switch key {
		case "color-scheme":
			u, _ := v.(uint32)
			if u > 2 {
				u = 0
			}
			look.Scheme = scheme(portal.ColorScheme(u))
		case "contrast":
			u, _ := v.(uint32)
			look.HighContrast = u == 1
		case "accent-color":
			look.HasAccent = false
			if t, _ := v.([]any); len(t) == 3 {
				r, _ := t[0].(float64)
				g, _ := t[1].(float64)
				b, _ := t[2].(float64)
				look.Accent, look.HasAccent = unitColor(r, g, b), true
			}
		default:
			return
		}
		d.publish(look)
	})
}

func (d *portalDesktop) publish(look AppearanceEvent) {
	d.mu.Lock()
	d.look = look
	d.mu.Unlock()
	d.app.Post(look)
}

func scheme(c portal.ColorScheme) ColorScheme {
	switch c {
	case portal.Dark:
		return PreferDark
	case portal.Light:
		return PreferLight
	}
	return NoPreference
}

func unitColor(r, g, b float64) gfx.Color {
	c := func(v float64) uint8 {
		if !(v > 0) {
			return 0
		}
		return uint8(math.Round(min(v, 1) * 255))
	}
	return gfx.RGB(c(r), c(g), c(b))
}

func (d *portalDesktop) appearance() AppearanceEvent {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.look
}

func (d *portalDesktop) fileDialog(w *Window, id int, fd FileDialog) {
	o := portal.FileOptions{
		Parent: w.be.exportHandle(), Title: fd.Title, AcceptLabel: fd.AcceptLabel,
		Filter: fd.Filter, Folder: fd.Folder,
	}
	for _, f := range fd.Filters {
		o.Filters = append(o.Filters, portal.Filter{Name: f.Name, Patterns: f.Patterns, MIMEs: f.MIMEs})
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.mu.Lock()
	d.dialogs[id] = dialogRun{w, cancel}
	d.mu.Unlock()
	go func() {
		defer cancel()
		ev := FileDialogEvent{Window: w, ID: id, Filter: -1}
		select {
		case <-d.ready:
		case <-ctx.Done():
		}
		var res *portal.FileResult
		var err error
		switch {
		case ctx.Err() != nil:
			err = ctx.Err()
		case d.p == nil:
			err = ErrNoFileDialogs
		default:
			switch fd.Mode {
			case OpenFiles:
				res, err = d.p.OpenFile(ctx, o, true)
			case OpenFolder:
				res, err = d.p.OpenFolder(ctx, o)
			case SaveFile:
				res, err = d.p.SaveFile(ctx, o, fd.Name, fd.File)
			default:
				res, err = d.p.OpenFile(ctx, o, false)
			}
		}
		d.mu.Lock()
		_, live := d.dialogs[id]
		delete(d.dialogs, id)
		d.mu.Unlock()
		if !live {
			return // the window closed
		}
		switch {
		case errors.Is(err, portal.ErrCancelled):
			err = ErrDialogCancelled
		case errors.Is(err, portal.ErrUnavailable):
			err = ErrNoFileDialogs
		}
		ev.Err = err
		if res != nil {
			ev.Paths = res.Paths
			if res.HasFilter {
				for i, f := range fd.Filters {
					if f.Name == res.Filter.Name {
						ev.Filter = i
						break
					}
				}
			}
		}
		d.app.Post(ev)
	}()
}

func (d *portalDesktop) windowClosed(w *Window) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, r := range d.dialogs {
		if r.w == w {
			r.cancel()
			delete(d.dialogs, id)
		}
	}
}

func (d *portalDesktop) close() {
	d.cancel()
	go func() {
		<-d.ready
		if d.p != nil {
			d.p.Close()
		}
	}()
}
