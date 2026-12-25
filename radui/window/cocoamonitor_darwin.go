//go:build darwin

package window

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"unsafe"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Window size, icon and the monitor list on macOS.
//
// SetSize is -[NSWindow setContentSize:] (points, which are logical
// units); a zoomed or fullscreen window keeps its size. macOS has no
// per-window icon: SetIcon sets the application's Dock icon
// (-[NSApplication setApplicationIconImage:]) from the largest image,
// passed to NSImage as PNG; with no images the bundle's icon comes back.
// Monitors are +[NSScreen screens], the first being the primary (the one
// with the menu bar, whose bottom-left corner is the origin of AppKit's
// global coordinates); frames are flipped to a top-left origin at the
// primary screen's top-left corner. Names come from localizedName (macOS
// 10.15 and later) and refresh rates from maximumFramesPerSecond (macOS
// 12 and later). NSApplicationDidChangeScreenParametersNotification is
// observed with the actions array (addObject:, as the close button is),
// so the notification object lands there and pollState turns it into a
// MonitorEvent; a window whose screen frame changes sends one with the
// window from sync.

// observeScreens makes screen changes append their notification to
// b.actions.
func (b *cocoaBackend) observeScreens() {
	name := darwin.Global("NSApplicationDidChangeScreenParametersNotification")
	if name == 0 {
		return
	}
	nc := darwin.Class("NSNotificationCenter").Send("defaultCenter")
	nc.Send("addObserver:selector:name:object:", b.actions, darwin.Sel("addObject:"), name, darwin.ID(0))
	b.screenNote = name
}

// isScreenNote reports whether an object of the actions array is the
// screen-change notification.
func (b *cocoaBackend) isScreenNote(sender darwin.ID) bool {
	if b.screenNote == 0 || !sender.SendBool("isKindOfClass:", darwin.Class("NSNotification")) {
		return false
	}
	return sender.Send("name").SendBool("isEqualToString:", b.screenNote)
}

func (b *cocoaBackend) monitorList() []Monitor {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	screens := darwin.Class("NSScreen").Send("screens")
	n := int(screens.SendUint("count"))
	if n == 0 {
		return nil
	}
	primaryH := screens.Send("objectAtIndex:", 0).SendRect("frame").Size.H
	ms := make([]Monitor, 0, n)
	for i := range n {
		m := describeScreen(screens.Send("objectAtIndex:", i), primaryH)
		m.Primary = i == 0
		ms = append(ms, m)
	}
	return ms
}

// describeScreen makes a Monitor of an NSScreen; primaryH is the
// primary screen's height, for flipping.
func describeScreen(scr darwin.ID, primaryH float64) Monitor {
	flip := func(r darwin.Rect) gfx.Rect {
		return gfx.Rect{X: r.Origin.X, Y: primaryH - (r.Origin.Y + r.Size.H), W: r.Size.W, H: r.Size.H}
	}
	m := Monitor{
		Bounds:   flip(scr.SendRect("frame")),
		WorkArea: flip(scr.SendRect("visibleFrame")),
		Scale:    scr.SendFloat("backingScaleFactor"),
	}
	if m.Scale <= 0 {
		m.Scale = 1
	}
	if scr.SendBool("respondsToSelector:", darwin.Sel("localizedName")) {
		if s := scr.Send("localizedName"); s != 0 {
			m.Name = s.GoString()
		}
	}
	if scr.SendBool("respondsToSelector:", darwin.Sel("maximumFramesPerSecond")) {
		if fps := scr.SendUint("maximumFramesPerSecond"); fps > 0 && fps < math.MaxInt32 {
			m.RefreshHz = float64(fps)
		}
	}
	return m
}

// subpixel is none: macOS has no subpixel antialiasing.
func (cw *cocoaWindow) subpixel() Subpixel { return SubpixelNone }

func (cw *cocoaWindow) monitor() (Monitor, bool) {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	scr := cw.win.Send("screen")
	if scr == 0 {
		return Monitor{}, false
	}
	screens := darwin.Class("NSScreen").Send("screens")
	if screens.SendUint("count") == 0 {
		return Monitor{}, false
	}
	first := screens.Send("objectAtIndex:", 0)
	m := describeScreen(scr, first.SendRect("frame").Size.H)
	m.Primary = scr == first
	return m, true
}

// checkScreen sends a MonitorEvent when the window's screen changed.
func (cw *cocoaWindow) checkScreen() {
	if cw.parent != nil {
		return
	}
	var fr darwin.Rect
	if scr := cw.win.Send("screen"); scr != 0 {
		fr = scr.SendRect("frame")
	}
	if fr != cw.screenFrame {
		first := !cw.screenSeen
		cw.screenFrame, cw.screenSeen = fr, true
		cw.readInterval()
		if !first {
			cw.b.app.push(MonitorEvent{cw.w})
		}
	}
}

func (cw *cocoaWindow) fullOrZoomed() bool {
	return cw.win.SendUint("styleMask")&styleFullScreen != 0 || cw.zoomed()
}

// zoomed reports whether the window counts as maximized. AppKit calls a
// window zoomed when it has the size zooming would give it, which for a
// window with a largest size in both directions is that size, however it
// got there (#599): such a window is at its limit, not maximized.
func (cw *cocoaWindow) zoomed() bool {
	if !cw.win.SendBool("isZoomed") {
		return false
	}
	maxW, maxH := cw.w.maxW, cw.w.maxH
	if maxW <= 0 || maxH <= 0 {
		return true
	}
	s := cw.view.SendRect("bounds").Size
	return s.W < float64(maxW) || s.H < float64(maxH)
}

func (cw *cocoaWindow) setSize(width, height int) error {
	defer darwin.PoolPop(darwin.PoolPush())
	if cw.asSheet { // never full screen; AppKit may call it zoomed, having no resize border
		cw.resizeSheet(width, height) // cocoaownedsheet_darwin.go
		return nil
	}
	if cw.parent != nil || cw.fullOrZoomed() {
		return nil
	}
	cw.win.Send("setContentSize:", darwin.Size{W: float64(width), H: float64(height)})
	cw.sync()
	return nil
}

func (cw *cocoaWindow) setSizeLimits(minW, minH, maxW, maxH int) error {
	defer darwin.PoolPop(darwin.PoolPush())
	cw.win.Send("setContentMinSize:", darwin.Size{W: float64(max(minW, 1)), H: float64(max(minH, 1))})
	mw, mh := float64(maxW), float64(maxH)
	if mw <= 0 {
		mw = math.MaxFloat32
	}
	if mh <= 0 {
		mh = math.MaxFloat32
	}
	cw.win.Send("setContentMaxSize:", darwin.Size{W: mw, H: mh})
	return nil
}

func (cw *cocoaWindow) setIcon(icons []*image.NRGBA) error {
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	var img darwin.ID
	if len(icons) > 0 {
		var buf bytes.Buffer
		if err := png.Encode(&buf, icons[0]); err != nil {
			return err
		}
		bs := buf.Bytes()
		data := darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&bs[0]), len(bs))
		img = darwin.Class("NSImage").Send("alloc").Send("initWithData:", data)
		if img == 0 {
			return errUnsupportedHere("this icon image is")
		}
		defer img.Release()
	}
	cw.b.nsapp.Send("setApplicationIconImage:", img)
	return nil
}
