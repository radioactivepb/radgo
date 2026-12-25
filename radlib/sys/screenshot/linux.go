//go:build unix && !darwin

package screenshot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// stripBytes bounds one GetImage reply, so no single reply is huge.
const stripBytes = 16 << 20

type session int

const (
	noSession session = iota
	waylandSession
	x11Session
)

func currentSession() session {
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "":
		return waylandSession
	case os.Getenv("DISPLAY") != "":
		return x11Session
	}
	return noSession
}

func screen(ctx context.Context, o *Options) (*Shot, error) {
	switch currentSession() {
	case waylandSession:
		return portalShot(ctx, o, false)
	case x11Session:
		return withX11(ctx, func(c *x11.Conn) (*Shot, error) {
			s := c.Screen()
			return x11Area(ctx, c, image.Rect(0, 0, int(s.WidthPx), int(s.HeightPx)), o)
		})
	}
	return nil, ErrUnavailable
}

func area(ctx context.Context, r image.Rectangle, o *Options) (*Shot, error) {
	switch currentSession() {
	case waylandSession:
		return nil, ErrUnsupported
	case x11Session:
		return withX11(ctx, func(c *x11.Conn) (*Shot, error) { return x11Area(ctx, c, r, o) })
	}
	return nil, ErrUnavailable
}

func window(ctx context.Context, id uintptr, o *Options) (*Shot, error) {
	switch currentSession() {
	case waylandSession:
		return nil, ErrUnsupported
	case x11Session:
		if id == 0 || uint64(id) > 0xffffffff {
			return nil, ErrNoWindow
		}
		return withX11(ctx, func(c *x11.Conn) (*Shot, error) { return x11Window(ctx, c, uint32(id), o) })
	}
	return nil, ErrUnavailable
}

func pick(ctx context.Context, o *Options) (*Shot, error) {
	switch currentSession() {
	case waylandSession:
		return portalShot(ctx, o, true)
	case x11Session:
		shot, err := portalShot(ctx, o, true)
		if errors.Is(err, ErrUnavailable) {
			return nil, ErrUnsupported
		}
		return shot, err
	}
	return nil, ErrUnavailable
}

func monitors(ctx context.Context) ([]Monitor, error) {
	switch currentSession() {
	case waylandSession:
		return nil, ErrUnsupported
	case x11Session:
		var ms []Monitor
		_, err := withX11(ctx, func(c *x11.Conn) (*Shot, error) {
			var err error
			ms, err = x11Monitors(c)
			return nil, err
		})
		return ms, err
	}
	return nil, ErrUnavailable
}

func hasPermission() bool     { return true }
func requestPermission() bool { return true }

// onGNOME reports whether the session is GNOME's.
func onGNOME() bool {
	return slices.Contains(strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":"), "GNOME")
}

// portalShot takes a screenshot through the portal and decodes the file
// it wrote.
func portalShot(ctx context.Context, o *Options, interactive bool) (*Shot, error) {
	p, err := portal.Open(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer p.Close()
	path, err := p.Screenshot(ctx, &portal.ScreenshotOptions{Parent: o.parent(), Interactive: interactive})
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, portal.ErrCancelled):
		return nil, ErrCancelled
	case errors.Is(err, portal.ErrFailed) && !interactive:
		return nil, fmt.Errorf("%w: %w", ErrPermission, err)
	case errors.Is(err, portal.ErrFailed) && onGNOME():
		// GNOME answers a picker the user closed like a failure.
		return nil, fmt.Errorf("%w: %w", ErrCancelled, err)
	case errors.Is(err, portal.ErrUnavailable):
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	default:
		return nil, fmt.Errorf("screenshot: %w", err)
	}
	img, err := decodeFile(ctx, path, o.maxPixels())
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img, File: path}, nil
}

// stripRows returns the rows of one GetImage strip; tests change it.
var stripRows = func(stride int) int { return max(stripBytes/stride, 1) }

// withX11 dials the X server, runs f and closes the connection. When
// ctx ends the socket is closed, so a request waiting on the server
// returns, and the result is ctx's error.
func withX11(ctx context.Context, f func(c *x11.Conn) (*Shot, error)) (*Shot, error) {
	type dialed struct {
		c   *x11.Conn
		err error
	}
	ch := make(chan dialed, 1)
	go func() {
		c, err := x11.DialDisplay(os.Getenv("DISPLAY"))
		ch <- dialed{c, err}
	}()
	var c *x11.Conn
	select {
	case d := <-ch:
		if d.err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, d.err)
		}
		c = d.c
	case <-ctx.Done():
		go func() {
			if d := <-ch; d.c != nil {
				d.c.Close()
			}
		}()
		return nil, ctx.Err()
	}
	stop := context.AfterFunc(ctx, c.Abort)
	defer stop()
	defer c.Close()
	shot, err := f(c)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return shot, err
}

// x11Area captures r of the root window, clipped to the screen.
func x11Area(ctx context.Context, c *x11.Conn, r image.Rectangle, o *Options) (*Shot, error) {
	s := c.Screen()
	r = r.Intersect(image.Rect(0, 0, int(s.WidthPx), int(s.HeightPx)))
	if r.Empty() {
		return nil, ErrNoArea
	}
	v, ok := s.FindVisual(s.RootVisual)
	if !ok {
		return nil, fmt.Errorf("%w: root visual %#x not in the setup", ErrUnsupported, s.RootVisual)
	}
	img, err := x11Read(ctx, c, s.Root, v, s.RootDepth, r, o.maxPixels())
	if err != nil {
		return nil, err
	}
	return &Shot{Image: img, Bounds: r, Scale: 1}, nil
}

// x11Window captures a mapped window, the part of it on the screen.
func x11Window(ctx context.Context, c *x11.Conn, win uint32, o *Options) (*Shot, error) {
	s := c.Screen()
	a, err := c.GetWindowAttributes(win)
	if err != nil {
		return nil, noWindow(err)
	}
	if a.MapState != x11.IsViewable || a.Class != 1 {
		return nil, ErrNoWindow
	}
	g, err := c.GetGeometry(win)
	if err != nil {
		return nil, noWindow(err)
	}
	x, y, err := c.TranslateCoordinates(win, s.Root, 0, 0)
	if err != nil {
		return nil, noWindow(err)
	}
	// GetImage needs the rectangle on the screen: keep that part.
	onRoot := image.Rect(int(x), int(y), int(x)+int(g.W), int(y)+int(g.H))
	vis := onRoot.Intersect(image.Rect(0, 0, int(s.WidthPx), int(s.HeightPx)))
	if vis.Empty() {
		return nil, ErrNoWindow
	}
	v, ok := s.FindVisual(a.Visual)
	if !ok {
		return nil, fmt.Errorf("%w: window visual %#x not in the setup", ErrUnsupported, a.Visual)
	}
	img, err := x11Read(ctx, c, win, v, g.Depth, vis.Sub(onRoot.Min), o.maxPixels())
	if err != nil {
		return nil, noWindow(err)
	}
	return &Shot{Image: img, Bounds: vis, Scale: 1}, nil
}

// noWindow turns the X errors for a missing or unmapped window into
// ErrNoWindow.
func noWindow(err error) error {
	var xe *x11.Error
	if errors.As(err, &xe) {
		switch xe.Code {
		case x11.ErrCodeWindow, x11.ErrCodeDrawable, x11.ErrCodeMatch:
			return fmt.Errorf("%w: %w", ErrNoWindow, err)
		}
	}
	return err
}

// x11Read reads r of drawable d in strips and decodes it.
func x11Read(ctx context.Context, c *x11.Conn, d uint32, v x11.Visual, depth uint8, r image.Rectangle, maxPx int) (*image.RGBA, error) {
	if v.Class != 4 && v.Class != 5 { // TrueColor, DirectColor
		return nil, fmt.Errorf("%w: visual class %d", ErrUnsupported, v.Class)
	}
	w, h := r.Dx(), r.Dy()
	stride, bpp, ok := c.ImageStride(depth, w)
	if !ok {
		return nil, fmt.Errorf("%w: no pixmap format for depth %d", ErrUnsupported, depth)
	}
	f, err := newZFormat(bpp, c.Setup.ImageByteOrder == 1, v.RedMask, v.GreenMask, v.BlueMask)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnsupported, err)
	}
	img, err := newRGBA(w, h, maxPx)
	if err != nil {
		return nil, err
	}
	rows := stripRows(stride)
	for y := 0; y < h; y += rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := min(rows, h-y)
		z, err := c.GetImageZ(d, int16(r.Min.X), int16(r.Min.Y+y), uint16(w), uint16(n))
		if err != nil {
			return nil, err
		}
		if z.Depth != depth {
			return nil, fmt.Errorf("screenshot: GetImage reply has depth %d, want %d", z.Depth, depth)
		}
		f.decode(img, 0, y, z.Data, z.Stride, w, n)
	}
	return img, nil
}

// x11Monitors lists RandR's monitors, or the whole screen as one
// monitor when the server has no RandR 1.2.
func x11Monitors(c *x11.Conn) ([]Monitor, error) {
	s := c.Screen()
	whole := []Monitor{{Bounds: image.Rect(0, 0, int(s.WidthPx), int(s.HeightPx)), Scale: 1, Primary: true}}
	rr, err := c.NewRandR()
	if errors.Is(err, x11.ErrNoRandR) {
		return whole, nil
	}
	if err != nil {
		return nil, err
	}
	xms, err := rr.Monitors()
	if err != nil {
		return nil, err
	}
	if len(xms) == 0 {
		return whole, nil
	}
	ms := make([]Monitor, 0, len(xms))
	for _, m := range xms {
		var name string
		if m.Name != 0 {
			name, _ = c.GetAtomName(m.Name)
		}
		ms = append(ms, Monitor{
			Name:    name,
			Bounds:  image.Rect(int(m.X), int(m.Y), int(m.X)+int(m.W), int(m.Y)+int(m.H)),
			Scale:   1,
			Primary: m.Primary,
		})
	}
	markPrimary(ms)
	return ms, nil
}

// markPrimary makes the monitor at 0,0 (else the first) primary when
// the server names none, as Xvfb does.
func markPrimary(ms []Monitor) {
	for _, m := range ms {
		if m.Primary {
			return
		}
	}
	for i, m := range ms {
		if image.Pt(0, 0).In(m.Bounds) {
			ms[i].Primary = true
			return
		}
	}
	if len(ms) > 0 {
		ms[0].Primary = true
	}
}
