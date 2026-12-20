package x11

import "errors"

// RENDER, as far as ARGB cursors need it (the X Rendering Extension
// protocol, version 0.5 and later): QueryVersion, QueryPictFormats,
// CreatePicture, FreePicture and CreateCursor.

const (
	renderQueryVersion     = 0
	renderQueryPictFormats = 1
	renderCreatePicture    = 4
	renderFreePicture      = 7
	renderCreateCursor     = 27
)

// ErrNoRenderCursor is NewRender's error when the server lacks RENDER
// 0.5 (ARGB cursors) or an ARGB32 picture format.
var ErrNoRenderCursor = errors.New("x11: no RENDER 0.5 with an ARGB32 format")

// Render is the RENDER extension, with the ARGB32 picture format found.
type Render struct {
	c      *Conn
	ext    Extension
	argb32 uint32 // PICTFORMAT
}

// NewRender announces RENDER 0.11 support and returns the extension if
// the server has 0.5 or later and an ARGB32 format (depth 32, alpha in
// the top byte, then red, green and blue).
func (c *Conn) NewRender() (*Render, error) {
	x, err := c.QueryExtension("RENDER")
	if err != nil {
		return nil, err
	}
	if !x.Present {
		return nil, ErrNoRenderCursor
	}
	var e enc
	e.u32(0)
	e.u32(11)
	ck, err := c.sendReply(x.MajorOpcode, renderQueryVersion, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	if len(r) < 16 {
		return nil, errors.New("x11: short RENDER QueryVersion reply")
	}
	if maj, mnr := le.Uint32(r[8:]), le.Uint32(r[12:]); maj == 0 && mnr < 5 {
		return nil, ErrNoRenderCursor
	}
	ck, err = c.sendReply(x.MajorOpcode, renderQueryPictFormats, nil)
	if err != nil {
		return nil, err
	}
	if r, err = c.reply(ck); err != nil {
		return nil, err
	}
	f, ok := findARGB32(r)
	if !ok {
		return nil, ErrNoRenderCursor
	}
	return &Render{c: c, ext: x, argb32: f}, nil
}

// findARGB32 finds the ARGB32 format in a QueryPictFormats reply.
func findARGB32(r []byte) (uint32, bool) {
	if len(r) < 32 {
		return 0, false
	}
	n := int(le.Uint32(r[8:]))
	const size = 28 // PICTFORMINFO
	for i, off := 0, 32; i < n && off+size <= len(r); i, off = i+1, off+size {
		f := r[off : off+size]
		const direct = 1
		if f[4] != direct || f[5] != 32 {
			continue
		}
		red, rm := le.Uint16(f[8:]), le.Uint16(f[10:])
		green, gm := le.Uint16(f[12:]), le.Uint16(f[14:])
		blue, bm := le.Uint16(f[16:]), le.Uint16(f[18:])
		alpha, am := le.Uint16(f[20:]), le.Uint16(f[22:])
		if red == 16 && green == 8 && blue == 0 && alpha == 24 && rm == 0xff && gm == 0xff && bm == 0xff && am == 0xff {
			return le.Uint32(f), true
		}
	}
	return 0, false
}

// CreateARGBCursor makes cursor id from a w by h image of premultiplied
// pixels, 4 bytes each in the server's ARGB32 order (B, G, R, A on this
// little-endian connection), rows packed, with the hot spot at hx, hy.
// The pixmap, graphics context and picture it goes through are freed
// before it returns.
func (rd *Render) CreateARGBCursor(id uint32, w, h int, pix []byte, hx, hy int) error {
	c := rd.c
	if w <= 0 || h <= 0 || w > 0x7fff || h > 0x7fff || len(pix) < 4*w*h {
		return errors.New("x11: bad cursor image")
	}
	pm, err := c.NewID()
	if err != nil {
		return err
	}
	gc, err := c.NewID()
	if err != nil {
		return err
	}
	pic, err := c.NewID()
	if err != nil {
		return err
	}
	if err := c.CreatePixmap(pm, c.Screen().Root, 32, uint16(w), uint16(h)); err != nil {
		return err
	}
	defer c.FreePixmap(pm)
	if err := c.CreateGC(gc, pm); err != nil {
		return err
	}
	defer c.FreeGC(gc)
	rows := max(1, c.PutImageRows(w))
	for y := 0; y < h; y += rows {
		n := min(rows, h-y)
		if err := c.PutImage(pm, gc, uint16(w), uint16(n), 0, int16(y), 32, pix[4*w*y:4*w*(y+n)]); err != nil {
			return err
		}
	}
	var e enc
	e.u32(pic)
	e.u32(pm)
	e.u32(rd.argb32)
	e.u32(0) // no attributes
	if _, err := c.send(rd.ext.MajorOpcode, renderCreatePicture, e); err != nil {
		return err
	}
	e = e[:0]
	e.u32(id)
	e.u32(pic)
	e.u16(uint16(hx))
	e.u16(uint16(hy))
	_, err = c.send(rd.ext.MajorOpcode, renderCreateCursor, e)
	e = e[:0]
	e.u32(pic)
	c.send(rd.ext.MajorOpcode, renderFreePicture, e)
	return err
}
