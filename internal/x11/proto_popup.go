package x11

// Requests and extensions for popup windows: placement (coordinates and
// monitors), grabs, and input shapes.

const (
	opTranslateCoordinates = 40
	opGrabPointer          = 26
	opUngrabPointer        = 27
	opGrabKeyboard         = 31
	opUngrabKeyboard       = 32
)

// CWOverrideRedirect is the window attribute that keeps the window
// manager from managing a window (popups).
const CWOverrideRedirect = 1 << 9

// ConfigureWindow value-mask bit for the stacking order.
const ConfigStackMode = 1 << 6

// More predefined atoms.
const (
	AtomInteger        = 19
	AtomWMTransientFor = 68
)

// TranslateCoordinates returns where (x, y) in window src lies in window
// dst.
func (c *Conn) TranslateCoordinates(src, dst uint32, x, y int16) (int16, int16, error) {
	var e enc
	e.u32(src)
	e.u32(dst)
	e.i16(x)
	e.i16(y)
	ck, err := c.sendReply(opTranslateCoordinates, 0, e)
	if err != nil {
		return 0, 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, 0, err
	}
	return int16(le.Uint16(r[12:])), int16(le.Uint16(r[14:])), nil
}

// Grab statuses.
const (
	GrabSuccess        = 0
	GrabAlreadyGrabbed = 1
	GrabInvalidTime    = 2
	GrabNotViewable    = 3
	GrabFrozen         = 4
)

// GrabPointer actively grabs the pointer for win, asynchronously, with
// owner events: events for the client's own windows are reported to them
// as usual, all others to win. It returns the grab status.
func (c *Conn) GrabPointer(win uint32, mask uint16) (uint8, error) {
	var e enc
	e.u32(win)
	e.u16(mask)
	e.u8(1) // pointer mode Asynchronous
	e.u8(1) // keyboard mode Asynchronous
	e.u32(0)
	e.u32(0)
	e.u32(0) // CurrentTime
	ck, err := c.sendReply(opGrabPointer, 1, e)
	if err != nil {
		return 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, err
	}
	return r[1], nil
}

// GrabKeyboard actively grabs the keyboard for win with owner events.
func (c *Conn) GrabKeyboard(win uint32) (uint8, error) {
	var e enc
	e.u32(win)
	e.u32(0) // CurrentTime
	e.u8(1)
	e.u8(1)
	e.pad(2)
	ck, err := c.sendReply(opGrabKeyboard, 1, e)
	if err != nil {
		return 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, err
	}
	return r[1], nil
}

// UngrabPointer releases a pointer grab.
func (c *Conn) UngrabPointer() error { return c.oneID(opUngrabPointer, 0) }

// UngrabKeyboard releases a keyboard grab.
func (c *Conn) UngrabKeyboard() error { return c.oneID(opUngrabKeyboard, 0) }

// ClearInputShape makes win's input region empty with the SHAPE
// extension (1.1 or later), so pointer input falls through it. It
// reports whether the server could do it.
//
// The version is asked once per connection; a failed query is asked
// again next time.
func (c *Conn) ClearInputShape(win uint32) bool {
	x, err := c.QueryExtension("SHAPE")
	if err != nil || !x.Present || c.shapeInput < 0 {
		return false
	}
	if c.shapeInput == 0 {
		ck, err := c.sendReply(x.MajorOpcode, 0, nil) // ShapeQueryVersion
		if err != nil {
			return false
		}
		r, err := c.reply(ck)
		if err != nil {
			return false
		}
		c.shapeInput = 1
		if major, minor := le.Uint16(r[8:]), le.Uint16(r[10:]); major < 1 || (major == 1 && minor < 1) {
			c.shapeInput = -1
			return false
		}
	}
	var e enc
	e.u8(0) // ShapeSet
	e.u8(2) // ShapeInput
	e.u8(0) // Unsorted
	e.u8(0)
	e.u32(win)
	e.i16(0)
	e.i16(0)
	_, err = c.send(x.MajorOpcode, 1, e) // ShapeRectangles, no rectangles
	return err == nil
}

// FindVisualDepth returns a TrueColor visual of the given depth with the
// usual 8-bit masks, and whether there is one.
func (s *Screen) FindVisualDepth(depth uint8) (Visual, bool) {
	for _, v := range s.Visuals {
		if v.Class == 4 && v.Depth == depth && v.RedMask == 0xff0000 && v.GreenMask == 0xff00 && v.BlueMask == 0xff {
			return v, true
		}
	}
	return Visual{}, false
}

const opUnmapWindow = 10

// UnmapWindow unmaps a window.
func (c *Conn) UnmapWindow(id uint32) error { return c.oneID(opUnmapWindow, id) }
