package screenshot

import (
	"context"
	"errors"
	"image"
	"strconv"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// Shot is one screenshot.
type Shot struct {
	// Image holds the pixels in device pixels, opaque (alpha 255). Its
	// Rect starts at 0,0.
	Image *image.RGBA
	// Bounds is the captured area in desktop coordinates. It is empty
	// when the backend cannot tell (the portal, Pick).
	Bounds image.Rectangle
	// Scale is image pixels per desktop unit, or 0 when unknown.
	Scale float64
	// File is the path of the image file the desktop's portal wrote, or
	// "". The package never deletes it: it belongs to the desktop, and
	// some desktops save into the Pictures folder. Remove it if the
	// program should not leave it behind.
	File string
}

// Options configure a capture. Nil means all defaults.
type Options struct {
	// Parent names the program's window to the portal, so its dialog is
	// placed over it: "wayland:<handle>" or "x11:<hex XID>", as radui's
	// Window.PortalHandle returns. Empty means none. Linux and the BSDs
	// only.
	Parent string
	// MaxPixels limits the image's width times height. Zero or less
	// means DefaultMaxPixels (2^25, 128 MiB as RGBA, in a 32-bit
	// program). A larger capture returns ErrTooLarge before
	// the pixels are allocated (for the portal's file, before decoding).
	// For an image file, which takes memory to decode and then to
	// convert, each pixel counts twice (three times with 16 bits a
	// channel), so the work stays within about one RGBA image of
	// MaxPixels pixels. The file itself (at most 256 MiB) comes on top.
	MaxPixels int
}

// DefaultMaxPixels is 2^27 pixels (512 MiB as RGBA), enough for three
// 8K monitors.
const DefaultMaxPixels = 1 << 27

// Monitor is one display.
type Monitor struct {
	// Name is the system's name for it: "DP-1" on X11, "\\.\DISPLAY1"
	// on Windows, the CGDirectDisplayID in decimal on macOS. It may be
	// empty.
	Name string
	// Bounds is the monitor's area in desktop coordinates.
	Bounds image.Rectangle
	// Scale is the display's scale factor: device pixels per point on
	// macOS (2 on a Retina display, as Shot.Scale), the user's display
	// scale on Windows (1.5 at 150%, while Bounds and Shot.Scale are
	// already in physical pixels), 1 on X11.
	Scale float64
	// Primary is true for the main monitor.
	Primary bool
}

// Errors. Other errors (a lost X connection, a broken image file) are
// returned as they are.
var (
	// ErrUnsupported is returned for a capture the platform or session
	// cannot do (Area on Wayland, Pick on Windows). It matches
	// errors.ErrUnsupported.
	ErrUnsupported = errs.Unsupported("screenshot: not supported here")
	// ErrUnavailable is returned when there is no display to capture:
	// no X11 or Wayland session, or no Screenshot portal on Wayland.
	ErrUnavailable = errors.New("screenshot: no display or portal")
	// ErrPermission is returned when the system refuses: macOS without
	// the screen recording permission, or a portal that refuses a
	// capture without a dialog.
	ErrPermission = errors.New("screenshot: permission denied")
	// ErrCancelled is returned when the user closes the dialog.
	ErrCancelled = errors.New("screenshot: cancelled")
	// ErrNoWindow is returned when Window's id names no visible window,
	// a minimized one included.
	ErrNoWindow = errors.New("screenshot: no such visible window")
	// ErrTooLarge is returned when the image would have more than
	// Options.MaxPixels pixels.
	ErrTooLarge = errors.New("screenshot: image too large")
	// ErrNoArea is returned when Area's rectangle is empty or lies
	// outside the desktop.
	ErrNoArea = errors.New("screenshot: area empty or outside the desktop")
)

// Screen captures the whole desktop, every monitor, as one image. On
// Wayland it goes through the portal, which may ask the user the first
// time.
func Screen(ctx context.Context, o *Options) (*Shot, error) {
	return screen(ctx, o)
}

// Area captures r, in desktop coordinates, clipped to the desktop. Parts
// of r that no monitor shows are black. ErrNoArea if nothing is left
// after clipping; ErrUnsupported on Wayland.
func Area(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	r = r.Canon()
	if r.Empty() {
		return nil, ErrNoArea
	}
	return area(ctx, r, o)
}

// Window captures one top-level window: an HWND on Windows, a
// CGWindowID on macOS, an XID on X11. ErrNoWindow if id names no
// visible window; ErrUnsupported on Wayland.
func Window(ctx context.Context, id uintptr, o *Options) (*Shot, error) {
	return window(ctx, id, o)
}

// Pick lets the user choose the screen, a window or an area with the
// desktop's own tool and returns what they chose. ErrCancelled if they
// cancel (on GNOME, whose portal does not tell a closed picker from a
// failed capture, a failure is ErrCancelled too, and matches
// portal.ErrFailed); ErrUnsupported on Windows and on X11 without a portal;
// ErrPermission on macOS without the Screen Recording permission, which
// its own picker needs too when a program starts it.
func Pick(ctx context.Context, o *Options) (*Shot, error) {
	return pick(ctx, o)
}

// Monitors lists the displays. ErrUnsupported on Wayland.
func Monitors(ctx context.Context) ([]Monitor, error) {
	return monitors(ctx)
}

// HasPermission reports whether the program may capture other programs'
// windows. Only macOS asks (Screen Recording in Privacy & Security);
// elsewhere it is true, and a Wayland portal asks at capture time.
func HasPermission() bool { return hasPermission() }

// RequestPermission shows macOS's permission prompt, once per program;
// later calls only report. The answer usually takes effect after the
// program restarts. Elsewhere it returns true.
func RequestPermission() bool { return requestPermission() }

// defaultMax32 is the default limit in a 32-bit program, whose address
// space holds no 512 MiB image next to anything else.
const defaultMax32 = 1 << 25

func (o *Options) maxPixels() int {
	if o == nil || o.MaxPixels <= 0 {
		if strconv.IntSize == 32 {
			return defaultMax32
		}
		return DefaultMaxPixels
	}
	return o.MaxPixels
}

func (o *Options) parent() string {
	if o == nil {
		return ""
	}
	return o.Parent
}
