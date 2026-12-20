package x11

import "errors"

// Pointer requests for pointer lock: WarpPointer and QueryPointer in a
// window's coordinates.

const opWarpPointer = 41

// WarpPointer moves the pointer to x, y in win and returns the request's
// sequence number: events with an older one (Conn.EventSeq) were made
// before the move.
func (c *Conn) WarpPointer(win uint32, x, y int16) (uint64, error) {
	var e enc
	e.u32(0) // src_window None
	e.u32(win)
	e.pad(8) // src_x, src_y, src_width, src_height
	e.i16(x)
	e.i16(y)
	return c.send(opWarpPointer, 0, e)
}

// QueryPointerIn returns the pointer's position in win; ok is false when
// the pointer is on another screen.
func (c *Conn) QueryPointerIn(win uint32) (x, y int16, ok bool, err error) {
	var e enc
	e.u32(win)
	ck, err := c.sendReply(opQueryPointer, 0, e)
	if err != nil {
		return 0, 0, false, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, 0, false, err
	}
	if len(r) < 26 {
		return 0, 0, false, errors.New("x11: short QueryPointer reply")
	}
	return int16(le.Uint16(r[20:])), int16(le.Uint16(r[22:])), r[1] != 0, nil
}
