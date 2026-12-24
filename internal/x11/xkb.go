package x11

import "errors"

// The XKEYBOARD extension: detectable auto-repeat, the keyboard map with
// its key types, and the events for changes to it.

// XKB's minor opcodes and constants.
const (
	xkbUseExtension   = 0
	xkbSelectEvents   = 1
	xkbGetMap         = 8
	xkbPerClientFlags = 21

	xkbUseCoreKbd = 0x100

	// Event types, the second byte of an XKB event.
	xkbNewKeyboardNotify = 0
	xkbMapNotify         = 1

	// Parts of the map, as in XkbGetMap.
	xkbKeyTypes    = 1 << 0
	xkbKeySyms     = 1 << 1
	xkbModifierMap = 1 << 2
	xkbVirtualMods = 1 << 6
)

// useXKB starts XKEYBOARD for this client, once, and reports whether the
// server has it.
func (c *Conn) useXKB() (Extension, bool) {
	x, err := c.QueryExtension("XKEYBOARD")
	if err != nil || !x.Present {
		return x, false
	}
	if c.xkb == 0 {
		c.xkb = -1
		var e enc
		e.u16(1) // wanted major
		e.u16(0) // wanted minor
		ck, err := c.sendReply(x.MajorOpcode, xkbUseExtension, e)
		if err == nil {
			if r, err := c.reply(ck); err == nil && r[1] != 0 {
				c.xkb = 1
			}
		}
	}
	return x, c.xkb == 1
}

// EnableDetectableAutoRepeat asks XKB to send repeated key presses
// without the fake releases in between. It reports whether the server
// agreed.
func (c *Conn) EnableDetectableAutoRepeat() bool {
	x, ok := c.useXKB()
	if !ok {
		return false
	}
	var e enc
	e.u16(xkbUseCoreKbd)
	e.u16(0)
	e.u32(1) // change: DetectableAutoRepeat
	e.u32(1) // value
	e.u32(0)
	e.u32(0)
	e.u32(0)
	ck, err := c.sendReply(x.MajorOpcode, xkbPerClientFlags, e)
	if err != nil {
		return false
	}
	r, err := c.reply(ck)
	if err != nil {
		return false
	}
	return le.Uint32(r[12:])&1 != 0 // value
}

// SelectXKBMapEvents asks for the events of a changed keyboard map
// (IsXKBMapEvent). A client that uses XKB gets no core MappingNotify for
// a new layout (setxkbmap), so without these it would not hear of one.
// Without XKB it does nothing.
func (c *Conn) SelectXKBMapEvents() error {
	x, ok := c.useXKB()
	if !ok {
		return nil
	}
	const which = 1<<xkbNewKeyboardNotify | 1<<xkbMapNotify
	const parts = xkbKeyTypes | xkbKeySyms | xkbModifierMap | xkbVirtualMods
	var e enc
	e.u16(xkbUseCoreKbd)
	e.u16(which)                     // affectWhich
	e.u16(0)                         // clear
	e.u16(1 << xkbNewKeyboardNotify) // selectAll
	e.u16(parts)                     // affectMap
	e.u16(parts)                     // map
	_, err := c.send(x.MajorOpcode, xkbSelectEvents, e)
	return err
}

// IsXKBMapEvent reports whether ev says that the keyboard map changed or
// is another one.
func (c *Conn) IsXKBMapEvent(ev []byte) bool {
	x, ok := c.exts["XKEYBOARD"]
	return ok && x.Present && Code(ev) == x.FirstEvent &&
		(ev[1] == xkbNewKeyboardNotify || ev[1] == xkbMapNotify)
}

// XKBMap is the part of XKB's keyboard map needed to look keys up.
type XKBMap struct {
	Types []XKBType
	Keys  [256]XKBKey // by keycode
}

// XKBType is a key type: how the modifiers choose a shift level.
type XKBType struct {
	Mods    uint8 // the real modifiers the type looks at
	Entries []XKBEntry
}

// XKBEntry gives the level of one combination of a type's modifiers.
// Combinations without an entry are level 0.
type XKBEntry struct {
	Mods     uint8
	Level    uint8 // 0-based
	Preserve uint8 // of Mods, those this entry does not use up
}

// XKBKey is a keycode's symbols.
type XKBKey struct {
	Types     [4]uint8 // index into XKBMap.Types for each group
	GroupInfo uint8    // number of groups, and what a group past it means
	Width     int      // symbols per group
	Syms      []uint32 // Width symbols for each group
}

// Groups is the number of layout groups the key has, 0 for none.
func (k *XKBKey) Groups() int { return int(k.GroupInfo & 0x0f) }

// GetXKBMap reads the key types and symbols of the core keyboard.
func (c *Conn) GetXKBMap() (*XKBMap, error) {
	x, ok := c.useXKB()
	if !ok {
		return nil, errors.New("x11: no XKEYBOARD extension")
	}
	var e enc
	e.u16(xkbUseCoreKbd)
	e.u16(xkbKeyTypes | xkbKeySyms) // full: all of these
	e.u16(0)                        // partial
	e.pad(8)                        // ranges of types, syms, actions, behaviours
	e.u16(0)                        // virtual modifiers
	e.pad(6)                        // ranges of explicit, modmap, vmodmap
	e.u16(0)
	ck, err := c.sendReply(x.MajorOpcode, xkbGetMap, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	return DecodeXKBMap(r)
}

// DecodeXKBMap decodes the reply to XkbGetMap for all key types and
// symbols. Every count in it is checked against the reply's length.
func DecodeXKBMap(r []byte) (*XKBMap, error) {
	short := errors.New("x11: short XkbGetMap reply")
	if len(r) < 40 {
		return nil, short
	}
	const want = xkbKeyTypes | xkbKeySyms
	// present, firstType, nTypes, firstKeySym, nKeySyms
	present, firstType, nTypes := le.Uint16(r[12:]), r[14], int(r[15])
	first, n := int(r[17]), int(r[20])
	// Other parts would follow these two, and are not read.
	if present&want != want || firstType != 0 || first+n > 256 {
		return nil, errors.New("x11: XkbGetMap reply is not the types and symbols asked for")
	}
	p := 40
	take := func(n int) ([]byte, bool) {
		if n > len(r)-p {
			return nil, false
		}
		b := r[p : p+n]
		p += n
		return b, true
	}
	m := &XKBMap{Types: make([]XKBType, nTypes)}
	for i := range m.Types {
		h, ok := take(8)
		if !ok {
			return nil, short
		}
		t := &m.Types[i]
		t.Mods = h[0]
		entries, ok := take(8 * int(h[5]))
		if !ok {
			return nil, short
		}
		var preserve []byte
		if h[6] != 0 {
			if preserve, ok = take(4 * int(h[5])); !ok {
				return nil, short
			}
		}
		for j := range int(h[5]) {
			w := entries[8*j:]
			if w[0] == 0 {
				continue // not active: its virtual modifiers are unbound
			}
			en := XKBEntry{Mods: w[1], Level: w[2]}
			if preserve != nil {
				en.Preserve = preserve[4*j]
			}
			t.Entries = append(t.Entries, en)
		}
	}
	for kc := first; kc < first+n; kc++ {
		h, ok := take(8)
		if !ok {
			return nil, short
		}
		k := &m.Keys[kc]
		copy(k.Types[:], h[:4])
		k.GroupInfo, k.Width = h[4], int(h[5])
		if k.Groups() > len(k.Types) {
			return nil, errors.New("x11: XkbGetMap reply has a key with more than four groups")
		}
		for _, t := range k.Types[:k.Groups()] {
			if int(t) >= nTypes {
				return nil, errors.New("x11: XkbGetMap reply names a key type it does not have")
			}
		}
		syms, ok := take(4 * int(le.Uint16(h[6:])))
		if !ok {
			return nil, short
		}
		k.Syms = make([]uint32, len(syms)/4)
		for i := range k.Syms {
			k.Syms[i] = le.Uint32(syms[4*i:])
		}
	}
	return m, nil
}
