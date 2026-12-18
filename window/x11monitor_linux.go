//go:build linux

package window

import (
	"math"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/internal/x11"
)

// Monitors on X11, from RandR (internal/x11.RandR): RRGetMonitors with
// RandR 1.5, the enabled CRTCs with 1.2 to 1.4, and the whole root
// window without RandR 1.2 or when the server lists no monitor.
//
// The list is read at start and again after a batch of events that holds
// an RRScreenChangeNotify, an RRNotify or a ConfigureNotify of the root
// window (RRSetMonitor and RRDeleteMonitor announce themselves only with
// the last). A top-level window is on the monitor it overlaps most, by
// its root-relative geometry, worked out again when it is configured
// (moved or resized; one TranslateCoordinates per window and batch) and
// when the monitors change; a window on no monitor takes the nearest.
// Popups use their top-level's monitor.
//
// Frames are paced at the refresh rate of the window's monitor (its CRTC
// mode's dot clock / (htotal * vtotal), with the interlace and
// double-scan flags), clamped to 20 to 500 Hz; 60 Hz when the mode does
// not say (Xvfb's modes have no timings) or there is no RandR.
//
// Scale stays global (Xft.dpi): X11 has no per-monitor scale, and one
// worked out from the physical size in millimetres would be wrong too
// often (see DECISIONS.md).

const (
	x11DefaultRefresh = 60
	x11MinRefresh     = 20
	x11MaxRefresh     = 500
)

// x11FrameInterval is the time between frames on a monitor with refresh
// rate hz (0 when unknown).
func x11FrameInterval(hz float64) time.Duration {
	if !(hz > 0) { // 0, negative or NaN
		hz = x11DefaultRefresh
	}
	hz = min(max(hz, x11MinRefresh), x11MaxRefresh)
	return time.Duration(math.Round(float64(time.Second) / hz))
}

// initRandR sets up RandR and reads the monitors. The root window's
// StructureNotifyMask is selected by init.
func (b *x11Backend) initRandR() {
	b.rootW, b.rootH = int(b.scr.WidthPx), int(b.scr.HeightPx)
	if rr, err := b.c.NewRandR(); err == nil {
		if rr.SelectInput(b.scr.Root, x11.RRScreenChangeNotifyMask|x11.RRCrtcChangeNotifyMask|x11.RROutputChangeNotifyMask) == nil {
			b.rr = rr
		}
	}
	b.readMonitors()
}

// readMonitors reads the monitor list again, never leaving it empty.
func (b *x11Backend) readMonitors() {
	b.monitors = nil
	if b.rr != nil {
		if ms, err := b.rr.Monitors(); err == nil {
			for _, m := range ms {
				if m.W > 0 && m.H > 0 {
					b.monitors = append(b.monitors, m)
				}
			}
		}
	}
	if len(b.monitors) == 0 {
		b.monitors = []x11.Monitor{{W: uint16(min(b.rootW, math.MaxUint16)), H: uint16(min(b.rootH, math.MaxUint16)), Primary: true}}
	}
}

// monitorEvent handles the events that change the monitors, and reports
// whether ev was one.
func (b *x11Backend) monitorEvent(ev []byte) bool {
	if b.rr != nil && b.rr.IsEvent(ev) {
		b.monDirty = true
		return true
	}
	if x11.Code(ev) == x11.EvConfigureNotify && x11.EventWindow(ev) == b.scr.Root {
		ce := x11.DecodeConfigure(ev)
		b.rootW, b.rootH = int(ce.W), int(ce.H)
		b.monDirty = true
		return true
	}
	return false
}

// updateMonitors runs after a batch of events: it reads the monitors if
// they changed and finds the monitor of each top-level window that moved,
// or of all of them after a monitor change.
func (b *x11Backend) updateMonitors() {
	all := b.monDirty
	if all {
		b.monDirty = false
		b.readMonitors()
		b.app.push(MonitorEvent{})
	}
	for _, ww := range b.windows {
		if ww.pop == nil && (all || ww.geomDirty) {
			ww.findMonitor()
		}
	}
}

// findMonitor reads a top-level window's root position and picks its
// monitor.
func (ww *x11Window) findMonitor() {
	b := ww.b
	ww.geomDirty = false
	if ww.rootFresh {
		ww.rootFresh = false // topMoved read it in this batch
	} else if x, y, err := b.c.TranslateCoordinates(ww.id, b.scr.Root, 0, 0); err == nil {
		ww.rootX, ww.rootY = int(x), int(y)
	}
	r := gfx.Rect{X: float64(ww.rootX), Y: float64(ww.rootY), W: float64(ww.pxW), H: float64(ww.pxH)}
	old := ww.mon
	ww.mon = b.monitors[x11MonitorFor(r, b.monitors)]
	if old.W != 0 && !sameMonitor(old, ww.mon) {
		b.app.push(MonitorEvent{ww.w})
	}
}

// frameInterval is the time between this window's frames.
func (ww *x11Window) frameInterval() time.Duration {
	if p := ww.pop; p != nil {
		return p.top.frameInterval()
	}
	return x11FrameInterval(ww.mon.Refresh)
}

func monitorRect(m x11.Monitor) gfx.Rect {
	return gfx.Rect{X: float64(m.X), Y: float64(m.Y), W: float64(m.W), H: float64(m.H)}
}

// x11MonitorFor returns the index of the monitor that r (root
// coordinates, device pixels) overlaps most, the first one on a tie;
// with no overlap, the one nearest r's centre. ms must not be empty.
func x11MonitorFor(r gfx.Rect, ms []x11.Monitor) int {
	best, bestA := -1, 0.0
	for i, m := range ms {
		mr := monitorRect(m)
		w := min(r.X+r.W, mr.X+mr.W) - max(r.X, mr.X)
		h := min(r.Y+r.H, mr.Y+mr.H) - max(r.Y, mr.Y)
		if w > 0 && h > 0 && w*h > bestA {
			best, bestA = i, w*h
		}
	}
	if best >= 0 {
		return best
	}
	return x11MonitorNear(r.X+r.W/2, r.Y+r.H/2, ms)
}

// x11MonitorNear returns the index of the monitor holding the root point
// (x, y), or the nearest one. ms must not be empty.
func x11MonitorNear(x, y float64, ms []x11.Monitor) int {
	best, bestD := 0, math.Inf(1)
	for i, m := range ms {
		r := monitorRect(m)
		dx := max(r.X-x, 0, x-(r.X+r.W-1))
		dy := max(r.Y-y, 0, y-(r.Y+r.H-1))
		if d := dx*dx + dy*dy; d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// monitorAt returns the monitor holding the root point (x, y), or the
// nearest one, for popup placement.
func (b *x11Backend) monitorAt(x, y int) gfx.Rect {
	return monitorRect(b.monitors[x11MonitorNear(float64(x), float64(y), b.monitors)])
}
