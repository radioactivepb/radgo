//go:build linux

package window

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"sync"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/portal"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// portalDesktop gets settings and dialogs from the XDG desktop portal,
// which it opens in the background so a slow or missing session bus
// never holds up the app.
type portalDesktop struct {
	app    *App
	ctx    context.Context
	cancel context.CancelFunc
	// ready is closed once p or err is set: once the bus is connected,
	// not after the appearance settings are read, which file dialogs do
	// not wait for (issue #90).
	ready chan struct{}
	p     *portal.Portal
	err   error

	mu   sync.Mutex
	look AppearanceEvent
	// gnomeStill and kdeStill say GNOME's and KDE's settings turn
	// animations off; look.ReduceMotion is either.
	gnomeStill, kdeStill bool
	dialogs              map[int]dialogRun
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

// portalDebug logs to stderr how long each step of a file dialog takes
// (RADUI_PORTAL_DEBUG=1), to tell a delay in this process from one in the
// portal; RADUI_PORTAL_NOPARENT=1 leaves the parent window out of the
// request, to tell whether a desktop is slow to import it (issue #90).
var (
	portalDebug    = os.Getenv("RADUI_PORTAL_DEBUG") != ""
	portalNoParent = os.Getenv("RADUI_PORTAL_NOPARENT") != ""
)

// settingsTimeout bounds reading the appearance settings at startup. A
// variable for tests.
var settingsTimeout = 5 * time.Second

func (d *portalDesktop) start() {
	d.p, d.err = portal.Open()
	close(d.ready)
	if d.err != nil {
		return
	}
	// A portal backend can be slow to answer Settings (the portal asks
	// every backend that implements it); dialogs already go ahead.
	ctx, cancel := context.WithTimeout(d.ctx, settingsTimeout)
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
	if v, err := d.p.Setting(ctx, gnomeInterface, textScalingKey); err == nil {
		look.TextScale = textScale(v)
	}
	var gnomeStill, kdeStill bool
	if v, err := d.p.Setting(ctx, gnomeInterface, animationsKey); err == nil {
		gnomeStill, _ = gnomeAnimations(v)
	}
	if v, err := d.p.Setting(ctx, kdeGlobals, kdeAnimationKey); err == nil {
		kdeStill, _ = kdeAnimationFactor(v)
	}
	look.ReduceMotion = gnomeStill || kdeStill
	d.mu.Lock()
	d.gnomeStill, d.kdeStill = gnomeStill, kdeStill
	d.mu.Unlock()
	d.publish(look)
	d.p.Watch(func(ns, key string, v any) {
		d.mu.Lock()
		look := d.look
		switch {
		case ns == gnomeInterface && key == animationsKey:
			d.gnomeStill, _ = gnomeAnimations(v)
		case ns == kdeGlobals && key == kdeAnimationKey:
			d.kdeStill, _ = kdeAnimationFactor(v)
		}
		look.ReduceMotion = d.gnomeStill || d.kdeStill
		d.mu.Unlock()
		if ns == gnomeInterface && key == textScalingKey {
			look.TextScale = textScale(v)
			d.publish(look)
			return
		}
		if (ns == gnomeInterface && key == animationsKey) || (ns == kdeGlobals && key == kdeAnimationKey) {
			d.publish(look)
			return
		}
		if ns != "org.freedesktop.appearance" {
			return
		}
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

// GNOME's text size setting, which the GNOME and GTK portal backends
// pass on from GSettings.
const (
	gnomeInterface = "org.gnome.desktop.interface"
	textScalingKey = "text-scaling-factor"
	// GNOME's switch for animations, and KDE's animation speed (0 is
	// instant), which the KDE portal backend passes on from kdeglobals.
	animationsKey   = "enable-animations"
	kdeGlobals      = "org.kde.kdeglobals.KDE"
	kdeAnimationKey = "AnimationDurationFactor"
)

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
	start := time.Now()
	var parent string
	if !portalNoParent {
		parent = w.be.exportHandle()
	}
	if portalDebug {
		log.Printf("radui: file dialog %d: parent %q after %v", id, parent, time.Since(start))
	}
	o := portal.FileOptions{
		Parent: parent, Title: fd.Title, AcceptLabel: fd.AcceptLabel,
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
		if portalDebug {
			log.Printf("radui: file dialog %d: portal connected, request sent after %v", id, time.Since(start))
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
		if portalDebug {
			log.Printf("radui: file dialog %d: answered after %v: %v", id, time.Since(start), err)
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
