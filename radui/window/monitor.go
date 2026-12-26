package window

import (
	"errors"
	"fmt"
	"image"
	"image/draw"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Monitor describes one display attached to the desktop.
//
// Bounds and WorkArea are in the desktop's coordinates, in logical
// units: the compositor's logical space on Wayland (xdg-output; with
// only wl_output, the mode size divided by the output's scale, placed at
// wl_output's position), points with the origin at the top left of the
// primary screen on macOS, and device pixels divided by Scale on Windows
// and X11. Where monitors have different scales, positions from two
// monitors therefore line up only on Wayland and macOS. Wayland apps
// cannot place windows, so positions there are for display only; a
// compositor that does not say where an output is reports 0, 0.
type Monitor struct {
	// Name is the platform's name for the monitor, such as "DP-1" on
	// Wayland and X11 or the display's model name on macOS and
	// Windows, which may be generic ("Generic PnP Monitor") and falls
	// back to the GDI device name, such as \\.\DISPLAY1. It may be empty.
	Name string
	// Bounds is the whole monitor.
	Bounds gfx.Rect
	// WorkArea is the part of Bounds not covered by panels, docks and
	// task bars. It equals Bounds where the platform does not say
	// (Wayland, which has no such notion for ordinary windows).
	WorkArea gfx.Rect
	// Scale is the monitor's device pixels per logical unit, as
	// Window.Scale would be on it. X11 has one scale for all monitors
	// (Xft.dpi).
	Scale float64
	// RefreshHz is the refresh rate, or 0 when unknown.
	RefreshHz float64
	// Primary marks the main monitor: the one with the menu bar on
	// macOS, the primary display on Windows and X11 (RandR). Wayland has
	// no primary output; the first one listed is marked.
	Primary bool
}

// MonitorEvent reports a change of monitors. With a nil Window the list
// changed (a monitor was added, removed, moved, rescaled or changed mode;
// call App.Monitors again). With a Window, that window is now mostly on
// another monitor (Window.Monitor).
type MonitorEvent struct {
	Window *Window
}

// Target returns the window that changed monitor, or nil.
func (e MonitorEvent) Target() *Window { return e.Window }

// errUnsupportedHere makes an error that matches errors.ErrUnsupported
// (and ErrUnsupported's errors.Is) for a call the platform can't do.
func errUnsupportedHere(what string) error {
	return unsupportedError("window: " + what + " not supported")
}

// ErrIconUnsupported is SetIcon's error where the desktop has no way for
// an app to set a window's icon at run time: Wayland compositors without
// xdg-toplevel-icon-v1 (they take the icon from the .desktop file that
// matches Options.AppID). It matches errors.ErrUnsupported under
// errors.Is.
var ErrIconUnsupported error = errUnsupportedHere("window icons are")

var (
	errWindowClosed = errors.New("window: window is closed")
	errPopup        = errors.New("window: not a top-level window")
)

// Limits on SetIcon's images: at most maxIconImages images, each at most
// maxIconSide pixels on a side.
const (
	maxIconImages = 16
	maxIconSide   = 1024
)

// Monitors returns the monitors attached to the desktop, the primary one
// first. It fails with the app's error (App.Err), ErrUnsupported where
// there is no backend, or after Close. A MonitorEvent with no window
// reports that the list changed.
func (a *App) Monitors() ([]Monitor, error) {
	if a.err != nil {
		return nil, a.err
	}
	if a.be == nil {
		return nil, ErrUnsupported
	}
	if a.closed {
		return nil, errAppClosed
	}
	ms := a.be.monitorList()
	primaryFirst(ms)
	return ms, nil
}

// primaryFirst moves the first primary monitor to the front, keeping the
// order of the others, and marks the first monitor primary when none is.
func primaryFirst(ms []Monitor) {
	for i, m := range ms {
		if m.Primary {
			copy(ms[1:i+1], ms[:i])
			ms[0] = m
			return
		}
	}
	if len(ms) > 0 {
		ms[0].Primary = true
	}
}

// Monitor returns the monitor the window is mostly on (a popup's is its
// top-level's). ok is false when the window is closed, not yet shown on
// any monitor, or the platform does not say (Wayland before the
// compositor has sent wl_surface.enter).
func (w *Window) Monitor() (m Monitor, ok bool) {
	if w.closed {
		return Monitor{}, false
	}
	for w.parent != nil {
		w = w.parent
	}
	return w.be.monitor()
}

// SetSize asks for the window's content to be width by height logical
// units, clamped to its size limits (Options and SetMinSize/SetMaxSize),
// to at least 1 and to at most 16384 (see Options for Wayland's
// smaller device-pixel limit). It is a request: while the window is maximized,
// fullscreen or tiled the window manager keeps the size it chose (on
// Wayland the request is dropped then, as xdg-shell requires), and it
// may refuse at any time. A ResizeEvent reports the size the window got.
// For a layer surface (Options.Layer) 0 fills the screen between two
// anchored edges, as in Options.
//
// It fails for a closed window or a popup (use Reposition), and where
// there is no backend.
func (w *Window) SetSize(width, height int) error {
	if err := w.topLevelCall(); err != nil {
		return err
	}
	width, height = min(width, maxWindowSide), min(height, maxWindowSide)
	if w.layer != nil {
		width, height = w.layer.size(width, height, 1, 1)
	} else {
		width, height = clampSize(width, w.minW, w.maxW), clampSize(height, w.minH, w.maxH)
	}
	return w.be.setSize(width, height)
}

func clampSize(v, lo, hi int) int {
	if hi > 0 {
		v = min(v, hi)
	}
	return max(v, lo, 1)
}

// SetMinSize sets the smallest content size the user can resize the
// window to, in logical units; 0 means no limit in that direction. It
// replaces Options.MinWidth and MinHeight, and is capped at 16384 as
// they are. A window smaller than the new
// limit is not resized by this call on every platform; call SetSize too.
// Errors are as for SetSize.
func (w *Window) SetMinSize(width, height int) error {
	if err := w.topLevelCall(); err != nil {
		return err
	}
	if w.layer != nil {
		return nil // the app or the screen gives it its size
	}
	w.minW, w.minH = min(max(width, 0), maxWindowSide), min(max(height, 0), maxWindowSide)
	return w.be.setSizeLimits(w.minW, w.minH, w.maxW, w.maxH)
}

// SetMaxSize sets the largest content size the user can resize the
// window to, in logical units; 0 means no limit in that direction. It
// replaces Options.MaxWidth and MaxHeight, and is capped at 16384 as
// they are. Errors are as for SetSize.
func (w *Window) SetMaxSize(width, height int) error {
	if err := w.topLevelCall(); err != nil {
		return err
	}
	if w.layer != nil {
		return nil // the app or the screen gives it its size
	}
	w.maxW, w.maxH = min(max(width, 0), maxWindowSide), min(max(height, 0), maxWindowSide)
	return w.be.setSizeLimits(w.minW, w.minH, w.maxW, w.maxH)
}

// SetIcon sets the window's icon from one or more images of different
// sizes (for example 16, 32, 48 and 256 pixels square); the platform
// picks the size it needs and scales. Non-square images are centred on
// a transparent square. With no images the platform's default icon
// comes back.
//
// Per platform: Wayland needs the compositor's xdg-toplevel-icon-v1 and
// otherwise returns ErrIconUnsupported (the compositor then shows the
// icon of the .desktop file matching Options.AppID); X11 sets
// _NET_WM_ICON; Windows sets the window's small and big icons; macOS has
// no per-window icon and sets the application's Dock icon instead, for
// all of the app's windows (the largest image is used).
//
// It fails with an error for more than 16 images, an image over 1024
// pixels on a side or an empty one, a closed window or a popup, and
// where there is no backend.
func (w *Window) SetIcon(images ...image.Image) error {
	if err := w.topLevelCall(); err != nil {
		return err
	}
	icons, err := iconImages(images)
	if err != nil {
		return err
	}
	return w.be.setIcon(icons)
}

// topLevelCall checks that w can take a top-level-only call.
func (w *Window) topLevelCall() error {
	switch {
	case w.closed:
		return errWindowClosed
	case w.parent != nil:
		return errPopup
	case w.be == nil:
		return ErrUnsupported
	}
	return nil
}

// iconImages checks images and converts each to a square, non-
// premultiplied RGBA image (image.NRGBA), largest first.
func iconImages(images []image.Image) ([]*image.NRGBA, error) {
	if len(images) > maxIconImages {
		return nil, fmt.Errorf("window: %d icon images, at most %d", len(images), maxIconImages)
	}
	out := make([]*image.NRGBA, 0, len(images))
	for _, img := range images {
		if img == nil {
			return nil, errors.New("window: nil icon image")
		}
		b := img.Bounds()
		if b.Empty() {
			return nil, errors.New("window: empty icon image")
		}
		if b.Dx() > maxIconSide || b.Dy() > maxIconSide {
			return nil, fmt.Errorf("window: icon image %dx%d, at most %d on a side", b.Dx(), b.Dy(), maxIconSide)
		}
		side := max(b.Dx(), b.Dy())
		sq := image.NewNRGBA(image.Rect(0, 0, side, side))
		off := image.Pt((side-b.Dx())/2, (side-b.Dy())/2)
		draw.Draw(sq, image.Rectangle{Min: off, Max: off.Add(b.Size())}, img, b.Min, draw.Src)
		out = append(out, sq)
	}
	// Largest first; stable for equal sizes, so the app's order breaks ties.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Rect.Dx() > out[j-1].Rect.Dx(); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// premultiplied returns img's pixels premultiplied by alpha, as an
// image.RGBA (the layout gfx and wl_shm use).
func premultiplied(img *image.NRGBA) *image.RGBA {
	out := image.NewRGBA(img.Rect)
	draw.Draw(out, out.Rect, img, img.Rect.Min, draw.Src)
	return out
}
