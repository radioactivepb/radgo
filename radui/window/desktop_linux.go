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

	"git.radon.win/radon/radgo/radlib/sys/portal"
	"git.radon.win/radon/radgo/radui/gfx"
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

	gnome bool // the desktop is GNOME

	mu   sync.Mutex
	look AppearanceEvent
	// motion holds what the desktop's settings say about animations:
	// look.ReduceMotion is motion.reduce().
	motion  motionSettings
	buttons TitleButtonLayout
	dialogs map[int]dialogRun
}

type dialogRun struct {
	w      *Window
	cancel context.CancelFunc
}

func newDesktop(a *App) desktop {
	d := &portalDesktop{app: a, ready: make(chan struct{}), dialogs: map[int]dialogRun{}, buttons: defaultTitleButtons()}
	if onDesktop(os.Getenv, "KDE") {
		d.buttons = kdeTitleButtons(os.Getenv, readSmall)
	}
	d.gnome = onDesktop(os.Getenv, "GNOME")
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
	d.p, d.err = portal.Open(d.ctx)
	close(d.ready)
	if d.err != nil {
		return
	}
	// Watched before they are read, so that a change in between is not
	// lost. It waits in early for the first look (#378).
	type change struct {
		ns, key string
		v       any
	}
	var mu sync.Mutex
	var early []change
	started := false
	stop := d.p.Watch(func(ns, key string, v any) {
		mu.Lock()
		defer mu.Unlock()
		if !started {
			early = append(early, change{ns, key, v})
			return
		}
		d.changed(ns, key, v)
	})
	// A portal backend can be slow to answer Settings (the portal asks
	// every backend that implements it); dialogs already go ahead.
	ctx, cancel := context.WithTimeout(d.ctx, settingsTimeout)
	defer cancel()
	cs, err := d.p.ColorScheme(ctx)
	if err != nil {
		stop()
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
	var motion motionSettings
	for _, k := range motionKeys {
		if v, err := d.p.Setting(ctx, k[0], k[1]); err == nil {
			motion.set(k[0], k[1], v)
		}
	}
	look.ReduceMotion = motion.reduce()
	d.mu.Lock()
	d.motion = motion
	d.mu.Unlock()
	d.publish(look)
	if d.gnome {
		if v, err := d.p.Setting(ctx, gnomeWM, buttonLayoutKey); err == nil {
			d.setTitleButtons(v)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, c := range early {
		d.changed(c.ns, c.key, c.v)
	}
	early, started = nil, true
}

// changed sends the app the look after setting ns/key changed to v.
func (d *portalDesktop) changed(ns, key string, v any) {
	if ns == gnomeWM {
		if d.gnome && key == buttonLayoutKey {
			d.setTitleButtons(v)
		}
		return
	}
	d.mu.Lock()
	look := d.look
	isMotion := d.motion.set(ns, key, v)
	look.ReduceMotion = d.motion.reduce()
	d.mu.Unlock()
	if ns == gnomeInterface && key == textScalingKey {
		look.TextScale = textScale(v)
		d.publish(look)
		return
	}
	if isMotion {
		d.publish(look)
		return
	}
	if ns != appearanceNS {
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
	// The standard setting (xdg-desktop-portal 1.21 and later).
	appearanceNS     = "org.freedesktop.appearance"
	reducedMotionKey = "reduced-motion"
)

// motionKeys are the settings read for reduced motion: the standard
// key first, then GNOME's and KDE's for portals without it.
var motionKeys = [][2]string{
	{appearanceNS, reducedMotionKey},
	{gnomeInterface, animationsKey},
	{kdeGlobals, kdeAnimationKey},
}

// motionSettings is what each reduced-motion setting says: true where
// it asks for reduced motion.
type motionSettings struct {
	std, gnome, kde bool
}

// set records setting ns/key with value v and reports whether it is a
// reduced-motion setting.
func (m *motionSettings) set(ns, key string, v any) bool {
	switch {
	case ns == appearanceNS && key == reducedMotionKey:
		m.std, _ = portalReducedMotion(v)
	case ns == gnomeInterface && key == animationsKey:
		m.gnome, _ = gnomeAnimations(v)
	case ns == kdeGlobals && key == kdeAnimationKey:
		m.kde, _ = kdeAnimationFactor(v)
	default:
		return false
	}
	return true
}

// reduce reports whether the desktop asks for reduced motion: any of
// the settings does. The standard key alone cannot be the answer when
// it says no preference: a portal whose backend does not fill it in
// may still report it, as 0, while GNOME's or KDE's own setting turns
// animations off.
func (m *motionSettings) reduce() bool { return m.std || m.gnome || m.kde }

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
	o := &portal.FileOptions{
		Parent: parent, Title: fd.Title, AcceptLabel: fd.AcceptLabel,
		Filter: fd.Filter, Folder: fd.Folder, Multiple: fd.Mode == OpenFiles,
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
			case OpenFolder:
				res, err = d.p.OpenFolder(ctx, o)
			case SaveFile:
				res, err = d.p.SaveFile(ctx, o, fd.Name, fd.File)
			default:
				res, err = d.p.OpenFile(ctx, o)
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
