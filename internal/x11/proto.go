package x11

import (
	"errors"
	"fmt"
)

// Core request opcodes used here.
const (
	opCreateWindow           = 1
	opChangeWindowAttributes = 2
	opDestroyWindow          = 4
	opMapWindow              = 8
	opConfigureWindow        = 12
	opInternAtom             = 16
	opChangeProperty         = 18
	opDeleteProperty         = 19
	opGetProperty            = 20
	opSendEvent              = 25
	opGetInputFocus          = 43
	opOpenFont               = 45
	opCloseFont              = 46
	opCreatePixmap           = 53
	opFreePixmap             = 54
	opCreateGC               = 55
	opFreeGC                 = 60
	opPutImage               = 72
	opCreateCursor           = 93
	opCreateGlyphCursor      = 94
	opFreeCursor             = 95
	opQueryExtension         = 98
	opGetKeyboardMapping     = 101
	opGetKeyboardControl     = 103
	opGetModifierMapping     = 119
)

// Predefined atoms.
const (
	AtomPrimary         = 1
	AtomAtom            = 4
	AtomCardinal        = 6
	AtomResourceManager = 23
	AtomString          = 31
	AtomWindow          = 33
	AtomWMHints         = 35
	AtomWMName          = 39
	AtomWMNormalHints   = 40
	AtomWMSizeHints     = 41
	AtomWMClass         = 67
)

// Event masks.
const (
	KeyPressMask         = 1 << 0
	KeyReleaseMask       = 1 << 1
	ButtonPressMask      = 1 << 2
	ButtonReleaseMask    = 1 << 3
	EnterWindowMask      = 1 << 4
	LeaveWindowMask      = 1 << 5
	PointerMotionMask    = 1 << 6
	KeymapStateMask      = 1 << 14
	ExposureMask         = 1 << 15
	StructureNotifyMask  = 1 << 17
	SubstructureNotify   = 1 << 19
	SubstructureRedirect = 1 << 20
	FocusChangeMask      = 1 << 21
	PropertyChangeMask   = 1 << 22
)

// Window attribute value-mask bits (CreateWindow, ChangeWindowAttributes).
const (
	CWBackPixmap  = 1 << 0
	CWBackPixel   = 1 << 1
	CWBorderPixel = 1 << 3
	CWBitGravity  = 1 << 4
	CWEventMask   = 1 << 11
	CWColormap    = 1 << 13
	CWCursor      = 1 << 14
)

// ConfigureWindow value-mask bits.
const (
	ConfigX      = 1 << 0
	ConfigY      = 1 << 1
	ConfigWidth  = 1 << 2
	ConfigHeight = 1 << 3
)

// Values is a list of (mask bit, value) for requests with a value list;
// they are sent in mask-bit order, as the protocol requires.
type Values []struct{ Bit, Val uint32 }

func (vs Values) encode(e *enc, mask16 bool) {
	var m uint32
	for _, v := range vs {
		m |= v.Bit
	}
	if mask16 {
		e.u16(uint16(m))
		e.u16(0)
	} else {
		e.u32(m)
	}
	for bit := uint32(1); bit != 0; bit <<= 1 {
		for _, v := range vs {
			if v.Bit == bit {
				e.u32(v.Val)
				break
			}
		}
	}
}

// CreateWindow creates an InputOutput window.
func (c *Conn) CreateWindow(id, parent uint32, x, y int16, w, h uint16, depth uint8, visual uint32, vals Values) error {
	var e enc
	e.u32(id)
	e.u32(parent)
	e.i16(x)
	e.i16(y)
	e.u16(w)
	e.u16(h)
	e.u16(0) // border width
	e.u16(1) // InputOutput
	e.u32(visual)
	vals.encode(&e, false)
	_, err := c.send(opCreateWindow, depth, e)
	return err
}

// ChangeWindowAttributes changes window attributes.
func (c *Conn) ChangeWindowAttributes(win uint32, vals Values) error {
	var e enc
	e.u32(win)
	vals.encode(&e, false)
	_, err := c.send(opChangeWindowAttributes, 0, e)
	return err
}

func (c *Conn) oneID(op byte, id uint32) error {
	var e enc
	e.u32(id)
	_, err := c.send(op, 0, e)
	return err
}

// DestroyWindow destroys a window.
func (c *Conn) DestroyWindow(id uint32) error { return c.oneID(opDestroyWindow, id) }

// MapWindow maps a window.
func (c *Conn) MapWindow(id uint32) error { return c.oneID(opMapWindow, id) }

// FreePixmap frees a pixmap.
func (c *Conn) FreePixmap(id uint32) error { return c.oneID(opFreePixmap, id) }

// FreeGC frees a graphics context.
func (c *Conn) FreeGC(id uint32) error { return c.oneID(opFreeGC, id) }

// FreeCursor frees a cursor.
func (c *Conn) FreeCursor(id uint32) error { return c.oneID(opFreeCursor, id) }

// CloseFont closes a font.
func (c *Conn) CloseFont(id uint32) error { return c.oneID(opCloseFont, id) }

// ConfigureWindow changes a window's geometry.
func (c *Conn) ConfigureWindow(win uint32, vals Values) error {
	var e enc
	e.u32(win)
	vals.encode(&e, true)
	_, err := c.send(opConfigureWindow, 0, e)
	return err
}

// InternAtom returns the atom for name, creating it unless onlyIfExists.
func (c *Conn) InternAtom(name string, onlyIfExists bool) (uint32, error) {
	ck, err := c.internAtom(name, onlyIfExists)
	if err != nil {
		return 0, err
	}
	return c.AtomReply(ck)
}

// AtomCookie is a pending InternAtom.
type AtomCookie cookie

func (c *Conn) internAtom(name string, onlyIfExists bool) (AtomCookie, error) {
	var e enc
	e.u16(uint16(len(name)))
	e.u16(0)
	e.bytes([]byte(name))
	ck, err := c.sendReply(opInternAtom, b2u(onlyIfExists), e)
	return AtomCookie(ck), err
}

// InternAtoms interns several atoms with one round trip.
func (c *Conn) InternAtoms(names ...string) ([]uint32, error) {
	cks := make([]AtomCookie, len(names))
	for i, n := range names {
		ck, err := c.internAtom(n, false)
		if err != nil {
			return nil, err
		}
		cks[i] = ck
	}
	out := make([]uint32, len(names))
	var first error
	for i, ck := range cks {
		a, err := c.AtomReply(ck)
		if err != nil && first == nil {
			first = err
		}
		out[i] = a
	}
	return out, first
}

// AtomReply waits for an InternAtom reply.
func (c *Conn) AtomReply(ck AtomCookie) (uint32, error) {
	r, err := c.reply(cookie(ck))
	if err != nil {
		return 0, err
	}
	return le.Uint32(r[8:]), nil
}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// ChangeProperty replaces a property. format is 8, 16 or 32; data is in
// client (little-endian) byte order.
func (c *Conn) ChangeProperty(win, prop, typ uint32, format uint8, data []byte) error {
	var e enc
	e.u32(win)
	e.u32(prop)
	e.u32(typ)
	e.u8(format)
	e.pad(3)
	e.u32(uint32(len(data) / int(format/8)))
	e.bytes(data)
	_, err := c.send(opChangeProperty, 0, e) // mode Replace
	return err
}

// ChangeProperty32 sets a property of 32-bit values.
func (c *Conn) ChangeProperty32(win, prop, typ uint32, vals ...uint32) error {
	b := make([]byte, 0, 4*len(vals))
	for _, v := range vals {
		b = le.AppendUint32(b, v)
	}
	return c.ChangeProperty(win, prop, typ, 32, b)
}

// DeleteProperty removes a property.
func (c *Conn) DeleteProperty(win, prop uint32) error {
	var e enc
	e.u32(win)
	e.u32(prop)
	_, err := c.send(opDeleteProperty, 0, e)
	return err
}

// Property is a GetProperty reply.
type Property struct {
	Type   uint32
	Format uint8
	Value  []byte
}

// GetProperty reads up to maxLen bytes of a property of any type. A
// missing property has Type 0.
func (c *Conn) GetProperty(win, prop uint32, maxLen int) (Property, error) {
	var e enc
	e.u32(win)
	e.u32(prop)
	e.u32(0) // AnyPropertyType
	e.u32(0)
	e.u32(uint32((maxLen + 3) / 4))
	ck, err := c.sendReply(opGetProperty, 0, e)
	if err != nil {
		return Property{}, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return Property{}, err
	}
	return parseProperty(r)
}

func parseProperty(r []byte) (Property, error) {
	p := Property{Format: r[1], Type: le.Uint32(r[8:])}
	// Lengths are compared in uint64 so that a server's value can't
	// overflow int on 32-bit.
	n := uint64(le.Uint32(r[16:]))
	switch p.Format {
	case 0, 8:
	case 16, 32:
		n *= uint64(p.Format) / 8
	default:
		return p, fmt.Errorf("x11: GetProperty reply has format %d", p.Format)
	}
	if n > uint64(len(r)-32) {
		return p, errors.New("x11: short GetProperty reply")
	}
	p.Value = r[32 : 32+int(n)]
	return p, nil
}

// Uint32s returns a format-32 property's values.
func (p Property) Uint32s() []uint32 {
	if p.Format != 32 {
		return nil
	}
	out := make([]uint32, len(p.Value)/4)
	for i := range out {
		out[i] = le.Uint32(p.Value[4*i:])
	}
	return out
}

// SendEvent sends a 32-byte event to a window.
func (c *Conn) SendEvent(propagate bool, dest, mask uint32, ev [32]byte) error {
	var e enc
	e.u32(dest)
	e.u32(mask)
	e = append(e, ev[:]...)
	_, err := c.send(opSendEvent, b2u(propagate), e)
	return err
}

// ClientMessage builds a format-32 ClientMessage event.
func ClientMessage(win, typ uint32, data ...uint32) [32]byte {
	var ev [32]byte
	ev[0] = EvClientMessage
	ev[1] = 32
	le.PutUint32(ev[4:], win)
	le.PutUint32(ev[8:], typ)
	for i, d := range data {
		if i < 5 {
			le.PutUint32(ev[12+4*i:], d)
		}
	}
	return ev
}

// CreateGC creates a graphics context with graphics exposures off.
func (c *Conn) CreateGC(id, drawable uint32) error {
	var e enc
	e.u32(id)
	e.u32(drawable)
	Values{{1 << 16, 0}}.encode(&e, false) // graphics-exposures: false
	_, err := c.send(opCreateGC, 0, e)
	return err
}

// PutImage sends a ZPixmap image. data holds h rows of stride bytes.
func (c *Conn) PutImage(drawable, gc uint32, w, h uint16, x, y int16, depth uint8, data []byte) error {
	return c.PutImageFunc(drawable, gc, w, h, x, y, depth, len(data), func(dst []byte) { copy(dst, data) })
}

// PutImageFunc sends a ZPixmap image of n bytes that fill writes
// straight into the output buffer, saving a copy of large images.
func (c *Conn) PutImageFunc(drawable, gc uint32, w, h uint16, x, y int16, depth uint8, n int, fill func(dst []byte)) error {
	var e enc
	e.u32(drawable)
	e.u32(gc)
	e.u16(w)
	e.u16(h)
	e.i16(x)
	e.i16(y)
	e.u8(0) // left pad
	e.u8(depth)
	e.u16(0)
	padded := n + pad4(n)
	hdr, ok := frameHeader(opPutImage, 2, len(e)+padded, c.maxUnits, c.big) // ZPixmap
	if !ok {
		return fmt.Errorf("x11: PutImage of %d bytes is too long", n)
	}
	if c.err != nil {
		return c.err
	}
	if err := c.syncMark(); err != nil {
		return err
	}
	c.out = append(c.out, hdr...)
	c.out = append(c.out, e...)
	start := len(c.out)
	c.out = append(c.out, make([]byte, padded)...)
	fill(c.out[start : start+n])
	_, err := c.sent()
	return err
}

// PutImageRows is the most rows of width w (bpp 32) that fit in one
// PutImage request.
func (c *Conn) PutImageRows(w int) int {
	room := c.MaxRequestBytes() - 24 - 8
	if w <= 0 {
		return 0
	}
	return room / (4 * w)
}

// CreatePixmap creates a pixmap.
func (c *Conn) CreatePixmap(id, drawable uint32, depth uint8, w, h uint16) error {
	var e enc
	e.u32(id)
	e.u32(drawable)
	e.u16(w)
	e.u16(h)
	_, err := c.send(opCreatePixmap, depth, e)
	return err
}

// OpenFont opens a core font (used here only for "cursor"), and waits to
// learn whether the server has it.
func (c *Conn) OpenFont(id uint32, name string) error {
	var e enc
	e.u32(id)
	e.u16(uint16(len(name)))
	e.u16(0)
	e.bytes([]byte(name))
	return c.checked(c.send(opOpenFont, 0, e))
}

// CreateGlyphCursor makes a cursor from the cursor font: black glyph ch,
// white outline glyph ch+1.
func (c *Conn) CreateGlyphCursor(id, font uint32, ch uint16) error {
	var e enc
	e.u32(id)
	e.u32(font)
	e.u32(font)
	e.u16(ch)
	e.u16(ch + 1)
	e.u16(0)
	e.u16(0)
	e.u16(0)
	e.u16(0xffff)
	e.u16(0xffff)
	e.u16(0xffff)
	_, err := c.send(opCreateGlyphCursor, 0, e)
	return err
}

// CreateCursor makes a cursor from depth-1 pixmaps.
func (c *Conn) CreateCursor(id, source, mask uint32) error {
	var e enc
	e.u32(id)
	e.u32(source)
	e.u32(mask)
	e.pad(12) // fore and back colours: black
	e.u16(0)
	e.u16(0)
	_, err := c.send(opCreateCursor, 0, e)
	return err
}

// QueryExtension asks for an extension, remembering the answer.
func (c *Conn) QueryExtension(name string) (Extension, error) {
	if x, ok := c.exts[name]; ok {
		return x, nil
	}
	var e enc
	e.u16(uint16(len(name)))
	e.u16(0)
	e.bytes([]byte(name))
	ck, err := c.sendReply(opQueryExtension, 0, e)
	if err != nil {
		return Extension{}, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return Extension{}, err
	}
	x := Extension{Present: r[8] != 0, MajorOpcode: r[9], FirstEvent: r[10], FirstError: r[11]}
	c.exts[name] = x
	return x, nil
}

// EnableBigRequests turns on BIG-REQUESTS when the server has it, raising
// the maximum request length.
func (c *Conn) EnableBigRequests() error {
	x, err := c.QueryExtension("BIG-REQUESTS")
	if err != nil || !x.Present {
		return err
	}
	ck, err := c.sendReply(x.MajorOpcode, 0, nil)
	if err != nil {
		return err
	}
	r, err := c.reply(ck)
	if err != nil {
		return err
	}
	if m := le.Uint32(r[8:]); m > c.maxUnits {
		c.maxUnits, c.big = m, true
	}
	return nil
}

// KeyboardMapping is the core keyboard mapping.
type KeyboardMapping struct {
	MinKeycode uint8
	PerCode    int      // keysyms per keycode
	Syms       []uint32 // PerCode entries for each keycode from MinKeycode
}

// GetKeyboardMapping reads the keysyms of every keycode.
func (c *Conn) GetKeyboardMapping() (*KeyboardMapping, error) {
	lo, hi := c.Setup.MinKeycode, c.Setup.MaxKeycode
	var e enc
	e.u8(lo)
	e.u8(hi - lo + 1)
	e.u16(0)
	ck, err := c.sendReply(opGetKeyboardMapping, 0, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	km := &KeyboardMapping{MinKeycode: lo, PerCode: int(r[1])}
	n := uint64(le.Uint32(r[4:]))
	if n > uint64(len(r)-32)/4 {
		return nil, errors.New("x11: short GetKeyboardMapping reply")
	}
	km.Syms = make([]uint32, n)
	for i := range km.Syms {
		km.Syms[i] = le.Uint32(r[32+4*i:])
	}
	return km, nil
}

// KeyboardControl is the part of the core keyboard control state that
// the backend's tests read.
type KeyboardControl struct {
	GlobalAutoRepeat bool
	AutoRepeats      [32]byte // bit kc%8 of byte kc/8: key code kc repeats
}

// Repeats reports whether the server auto-repeats key code kc.
func (k KeyboardControl) Repeats(kc uint8) bool {
	return k.GlobalAutoRepeat && k.AutoRepeats[kc/8]&(1<<(kc%8)) != 0
}

// GetKeyboardControl reads the keyboard's auto-repeat settings.
func (c *Conn) GetKeyboardControl() (KeyboardControl, error) {
	var k KeyboardControl
	ck, err := c.sendReply(opGetKeyboardControl, 0, nil)
	if err != nil {
		return k, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return k, err
	}
	if len(r) < 52 {
		return k, errors.New("x11: short GetKeyboardControl reply")
	}
	k.GlobalAutoRepeat = r[1] == 1
	copy(k.AutoRepeats[:], r[20:52])
	return k, nil
}

// GetModifierMapping returns, for each of the eight modifiers (Shift,
// Lock, Control, Mod1..Mod5), the keycodes that set it.
func (c *Conn) GetModifierMapping() ([8][]uint8, error) {
	var out [8][]uint8
	ck, err := c.sendReply(opGetModifierMapping, 0, nil)
	if err != nil {
		return out, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return out, err
	}
	n := int(r[1])
	if 32+8*n > len(r) {
		return out, errors.New("x11: short GetModifierMapping reply")
	}
	for m := range 8 {
		for _, kc := range r[32+m*n : 32+(m+1)*n] {
			if kc != 0 {
				out[m] = append(out[m], kc)
			}
		}
	}
	return out, nil
}

// EnableDetectableAutoRepeat asks XKB to send repeated key presses
// without the fake releases in between. It reports whether the server
// agreed.
func (c *Conn) EnableDetectableAutoRepeat() bool {
	x, err := c.QueryExtension("XKEYBOARD")
	if err != nil || !x.Present {
		return false
	}
	var e enc
	e.u16(1)                                    // wanted major
	e.u16(0)                                    // wanted minor
	ck, err := c.sendReply(x.MajorOpcode, 0, e) // XkbUseExtension
	if err != nil {
		return false
	}
	if r, err := c.reply(ck); err != nil || r[1] == 0 {
		return false
	}
	e = e[:0]
	e.u16(0x100) // XkbUseCoreKbd
	e.u16(0)
	e.u32(1) // change: DetectableAutoRepeat
	e.u32(1) // value
	e.u32(0)
	e.u32(0)
	e.u32(0)
	ck, err = c.sendReply(x.MajorOpcode, 21, e) // XkbPerClientFlags
	if err != nil {
		return false
	}
	r, err := c.reply(ck)
	if err != nil {
		return false
	}
	return le.Uint32(r[12:])&1 != 0 // value
}

// --- MIT-SHM ---

// Shm is the MIT-SHM extension, when it can pass file descriptors.
type Shm struct {
	c   *Conn
	ext Extension
}

// CompletionCode returns the code of MIT-SHM's completion event.
func (s *Shm) CompletionCode() uint8 { return s.ext.FirstEvent }

// NewShm returns MIT-SHM if the server has version 1.2 or later (for
// AttachFd) and the connection is a unix socket; nil otherwise.
func (c *Conn) NewShm() *Shm {
	if !c.IsUnix() {
		return nil
	}
	x, err := c.QueryExtension("MIT-SHM")
	if err != nil || !x.Present {
		return nil
	}
	ck, err := c.sendReply(x.MajorOpcode, 0, nil)
	if err != nil {
		return nil
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil
	}
	major, minor := le.Uint16(r[8:]), le.Uint16(r[10:])
	if major < 1 || (major == 1 && minor < 2) {
		return nil
	}
	return &Shm{c: c, ext: x}
}

// AttachFd attaches the shared memory in fd as segment seg, and waits to
// learn whether the server could map it.
func (s *Shm) AttachFd(seg uint32, fd int) error {
	var e enc
	e.u32(seg)
	e.u8(1) // read only
	e.pad(3)
	return s.c.checked(s.c.sendFD(s.ext.MajorOpcode, 6, e, fd))
}

// Detach detaches a segment.
func (s *Shm) Detach(seg uint32) error {
	var e enc
	e.u32(seg)
	_, err := s.c.send(s.ext.MajorOpcode, 2, e)
	return err
}

// PutImage copies a rectangle of a 32-bpp ZPixmap image of totalW by
// totalH pixels at offset in segment seg to the drawable. With
// sendEvent the server sends a completion event once it has read the
// memory; the event's sequence number (Conn.EventSeq) is the returned
// sequence number of the request.
func (s *Shm) PutImage(drawable, gc uint32, totalW, totalH, srcX, srcY, w, h uint16, dstX, dstY int16, depth uint8, seg, offset uint32, sendEvent bool) (uint64, error) {
	var e enc
	e.u32(drawable)
	e.u32(gc)
	e.u16(totalW)
	e.u16(totalH)
	e.u16(srcX)
	e.u16(srcY)
	e.u16(w)
	e.u16(h)
	e.i16(dstX)
	e.i16(dstY)
	e.u8(depth)
	e.u8(2) // ZPixmap
	e.u8(b2u(sendEvent))
	e.u8(0)
	e.u32(seg)
	e.u32(offset)
	return s.c.send(s.ext.MajorOpcode, 3, e)
}

// AtomWMClientMachine is the predefined WM_CLIENT_MACHINE atom.
const AtomWMClientMachine = 36

const opCreateColormap = 78

// CreateColormap creates a colormap for a visual (AllocNone).
func (c *Conn) CreateColormap(id, window, visual uint32) error {
	var e enc
	e.u32(id)
	e.u32(window)
	e.u32(visual)
	_, err := c.send(opCreateColormap, 0, e)
	return err
}

// GetImage, SetInputFocus and FakeInput below are test helpers: only
// window's e2e tests (another package, so they can't live in a _test
// file here) use them, to read pixels back and to play the user.

const (
	opSetInputFocus = 42
	opGetImage      = 73
)

// GetImage reads a rectangle of a drawable as a ZPixmap. Test helper.
func (c *Conn) GetImage(drawable uint32, x, y int16, w, h uint16) ([]byte, error) {
	var e enc
	e.u32(drawable)
	e.i16(x)
	e.i16(y)
	e.u16(w)
	e.u16(h)
	e.u32(0xffffffff)
	ck, err := c.sendReply(opGetImage, 2, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	return r[32:], nil
}

// SetInputFocus gives a window the keyboard focus (revert to parent).
// Test helper.
func (c *Conn) SetInputFocus(win uint32) error {
	var e enc
	e.u32(win)
	e.u32(0) // CurrentTime
	_, err := c.send(opSetInputFocus, 2, e)
	return err
}

// FakeInput sends a synthetic device event with the XTEST extension:
// typ is an event code (KeyPress, KeyRelease, ButtonPress,
// ButtonRelease, MotionNotify); for motion, x and y are root coordinates.
// Test helper.
func (c *Conn) FakeInput(typ, detail uint8, x, y int16) error {
	ext, err := c.QueryExtension("XTEST")
	if err != nil {
		return err
	}
	if !ext.Present {
		return errors.New("x11: no XTEST extension")
	}
	var e enc
	e.u8(typ)
	e.u8(detail)
	e.u16(0)
	e.u32(0) // CurrentTime
	e.u32(c.Screen().Root)
	e.pad(8)
	e.i16(x)
	e.i16(y)
	e.pad(8) // 7 bytes of padding and the device id
	_, err = c.send(ext.MajorOpcode, 2, e)
	return err
}
