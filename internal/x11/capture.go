package x11

import (
	"errors"
	"fmt"
)

// Requests for reading pixels back from the server: window geometry and
// attributes, and GetImage with its reply checked. Package
// radlib/sys/screenshot uses them.

const (
	opGetWindowAttributes = 3
	opGetGeometry         = 14
)

// Core error codes that callers of the requests below tell apart.
const (
	ErrCodeWindow   = 3 // BadWindow: no such window
	ErrCodeMatch    = 8 // BadMatch: for GetImage, a window not viewable or a rectangle off it
	ErrCodeDrawable = 9 // BadDrawable: no such window or pixmap
)

// Geometry is a drawable's GetGeometry reply. X and Y are the window's
// position in its parent, outside its border; W and H are inside it.
type Geometry struct {
	Root   uint32
	Depth  uint8
	X, Y   int16
	W, H   uint16
	Border uint16
}

// GetGeometry returns a window's or pixmap's geometry.
func (c *Conn) GetGeometry(drawable uint32) (Geometry, error) {
	var e enc
	e.u32(drawable)
	ck, err := c.sendReply(opGetGeometry, 0, e)
	if err != nil {
		return Geometry{}, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return Geometry{}, err
	}
	return Geometry{
		Depth:  r[1],
		Root:   le.Uint32(r[8:]),
		X:      int16(le.Uint16(r[12:])),
		Y:      int16(le.Uint16(r[14:])),
		W:      le.Uint16(r[16:]),
		H:      le.Uint16(r[18:]),
		Border: le.Uint16(r[20:]),
	}, nil
}

// Map states in WindowAttributes.
const (
	IsUnmapped   = 0
	IsUnviewable = 1 // mapped, but an ancestor is not
	IsViewable   = 2
)

// WindowAttributes is the part of a GetWindowAttributes reply this
// package reads.
type WindowAttributes struct {
	Visual           uint32
	Class            uint16 // 1 InputOutput, 2 InputOnly
	MapState         uint8
	OverrideRedirect bool
}

// GetWindowAttributes returns a window's attributes. A pixmap or a
// missing window gives an *Error with code ErrCodeWindow.
func (c *Conn) GetWindowAttributes(win uint32) (WindowAttributes, error) {
	var e enc
	e.u32(win)
	ck, err := c.sendReply(opGetWindowAttributes, 0, e)
	if err != nil {
		return WindowAttributes{}, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return WindowAttributes{}, err
	}
	// The reply is 44 bytes; a short one reads as zeros past 32.
	var b [44]byte
	copy(b[:], r)
	return WindowAttributes{
		Visual:           le.Uint32(b[8:]),
		Class:            le.Uint16(b[12:]),
		MapState:         b[26],
		OverrideRedirect: b[27] != 0,
	}, nil
}

// ZImage is a GetImage reply in ZPixmap format.
type ZImage struct {
	Depth  uint8
	Visual uint32 // the window's visual, or 0 for a pixmap
	// Data holds H rows of Stride bytes each, in the server's image byte
	// order (Setup.ImageByteOrder) and the pixmap format for Depth.
	Data   []byte
	Stride int
}

// ImageStride returns the bytes in one ZPixmap row of w pixels at depth,
// from the server's pixmap formats, and the bits per pixel. ok is false
// when the server lists no format for depth or the format breaks the
// protocol's rules (bits per pixel 1, 4, 8, 16, 24 or 32 and at least
// depth; scanline pad 8, 16 or 32).
func (c *Conn) ImageStride(depth uint8, w int) (stride, bpp int, ok bool) {
	for _, f := range c.Setup.Formats {
		if f.Depth != depth {
			continue
		}
		bpp, pad := int(f.BitsPerPixel), int(f.ScanlinePad)
		// The protocol allows only these values; a server that sends
		// others would make callers index past the rows.
		switch bpp {
		case 1, 4, 8, 16, 24, 32:
		default:
			return 0, 0, false
		}
		if bpp < int(depth) || (pad != 8 && pad != 16 && pad != 32) || w < 0 {
			return 0, 0, false
		}
		bits := w * bpp
		bits = (bits + pad - 1) / pad * pad
		return bits / 8, bpp, true
	}
	return 0, 0, false
}

// GetImageZ reads the w by h rectangle at x, y of a drawable with every
// plane, in ZPixmap format. The reply must hold h rows of the stride
// ImageStride gives for its depth; a shorter one is an error, so Data
// always holds exactly h*Stride bytes. Keep w*h small enough that the
// reply stays under the connection's 64 MiB packet limit: read a large
// area in strips.
//
// A window that is not viewable, or a rectangle that reaches outside
// it or outside the screen, gives an *Error with code ErrCodeMatch; a
// missing drawable, ErrCodeDrawable.
func (c *Conn) GetImageZ(drawable uint32, x, y int16, w, h uint16) (ZImage, error) {
	var e enc
	e.u32(drawable)
	e.i16(x)
	e.i16(y)
	e.u16(w)
	e.u16(h)
	e.u32(0xffffffff)
	ck, err := c.sendReply(opGetImage, 2, e)
	if err != nil {
		return ZImage{}, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return ZImage{}, err
	}
	img := ZImage{Depth: r[1], Visual: le.Uint32(r[8:])}
	stride, _, ok := c.ImageStride(img.Depth, int(w))
	if !ok {
		return ZImage{}, fmt.Errorf("x11: GetImage reply has depth %d, which has no pixmap format", img.Depth)
	}
	// In uint64 so a 32-bit int cannot overflow.
	need := uint64(stride) * uint64(h)
	if need > uint64(len(r)-32) {
		return ZImage{}, errors.New("x11: short GetImage reply")
	}
	img.Stride = stride
	img.Data = r[32 : 32+int(need)]
	return img, nil
}
