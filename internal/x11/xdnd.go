package x11

import (
	"errors"
)

// XDND drag and drop, version 5
// (https://www.freedesktop.org/wiki/Specifications/XDND/). The messages
// are format-32 ClientMessages; the data moves through the XdndSelection
// selection, which Selections reads (ConvertAt) and serves (Offer).

// DndVersion is the XDND version this package speaks.
const DndVersion = 5

// Limits on what another client can make the decoders hold.
const (
	// MaxDndTypes is the most types read from a source's XdndTypeList.
	MaxDndTypes = 256
	// MaxAtomName is the longest atom name GetAtomName returns.
	MaxAtomName = 1024
	// maxDndDepth is how deep FindDndTarget looks for an XdndAware
	// window below the root (frame, client, and some slack).
	maxDndDepth = 16
)

const (
	opGetAtomName  = 17
	opQueryPointer = 38
	opQueryKeymap  = 44
)

// DndAtoms are the atoms of the XDND protocol.
type DndAtoms struct {
	Aware, Proxy, Enter, Position, Status, Leave, Drop, Finished,
	Selection, TypeList, ActionCopy, ActionMove uint32
}

// InternDndAtoms interns the XDND atoms.
func (c *Conn) InternDndAtoms() (DndAtoms, error) {
	as, err := c.InternAtoms("XdndAware", "XdndProxy", "XdndEnter", "XdndPosition", "XdndStatus",
		"XdndLeave", "XdndDrop", "XdndFinished", "XdndSelection", "XdndTypeList",
		"XdndActionCopy", "XdndActionMove")
	if err != nil {
		return DndAtoms{}, err
	}
	return DndAtoms{as[0], as[1], as[2], as[3], as[4], as[5], as[6], as[7], as[8], as[9], as[10], as[11]}, nil
}

// DndKind is the kind of an XDND message.
type DndKind uint8

// XDND message kinds. Enter, Position, Leave and Drop go from the source
// to the target; Status and Finished from the target to the source.
const (
	DndNotXdnd DndKind = iota
	DndEnter
	DndPosition
	DndStatus
	DndLeave
	DndDrop
	DndFinished
)

// DndMessage is a decoded XDND ClientMessage.
type DndMessage struct {
	Kind DndKind
	// Window is the event's window field: the target for messages to
	// the target, the source for messages to the source.
	Window uint32
	// From is the sender's window: the source window in Enter,
	// Position, Leave and Drop, the target window in Status and
	// Finished.
	From uint32
	// Version is the source's XDND version (Enter).
	Version uint8
	// MoreTypes says the source has more than three types, listed in
	// its XdndTypeList property (Enter).
	MoreTypes bool
	// Types are up to three types, without the empty ones (Enter).
	Types []uint32
	// RootX and RootY are the pointer's root position (Position).
	RootX, RootY int16
	// Time is the server time (Position, Drop).
	Time uint32
	// Action is the requested action (Position), the action the target
	// would take (Status), or the action it took (Finished).
	Action uint32
	// Accept says the target will take the drop (Status) or took it
	// (Finished, version 5).
	Accept bool
}

// Decode decodes an XDND ClientMessage. It reports false for any other
// event, including a ClientMessage of another type or format.
func (a *DndAtoms) Decode(ev []byte) (DndMessage, bool) {
	if len(ev) < 32 || Code(ev) != EvClientMessage || ev[1] != 32 {
		return DndMessage{}, false
	}
	cm := DecodeClientMessage(ev)
	d := cm.Data
	m := DndMessage{Window: cm.Window, From: d[0]}
	switch cm.Type {
	case 0:
		return DndMessage{}, false
	case a.Enter:
		m.Kind = DndEnter
		m.Version = uint8(d[1] >> 24)
		m.MoreTypes = d[1]&1 != 0
		for _, t := range d[2:5] {
			if t != 0 {
				m.Types = append(m.Types, t)
			}
		}
	case a.Position:
		m.Kind = DndPosition
		m.RootX, m.RootY = int16(d[2]>>16), int16(d[2])
		m.Time, m.Action = d[3], d[4]
	case a.Status:
		m.Kind = DndStatus
		m.Accept = d[1]&1 != 0
		m.Action = d[4]
	case a.Leave:
		m.Kind = DndLeave
	case a.Drop:
		m.Kind = DndDrop
		m.Time = d[2]
	case a.Finished:
		m.Kind = DndFinished
		m.Accept = d[1]&1 != 0
		m.Action = d[2]
	default:
		return DndMessage{}, false
	}
	return m, true
}

// EnterMsg builds an XdndEnter from src to win. It names the first three
// types and sets the more-types flag when there are more; the source
// then lists them all in its XdndTypeList.
func (a *DndAtoms) EnterMsg(win, src uint32, version uint8, types []uint32) [32]byte {
	flags := uint32(version) << 24
	if len(types) > 3 {
		flags |= 1
	}
	var t [3]uint32
	copy(t[:], types)
	return ClientMessage(win, a.Enter, src, flags, t[0], t[1], t[2])
}

// PositionMsg builds an XdndPosition from src to win.
func (a *DndAtoms) PositionMsg(win, src uint32, rootX, rootY int16, t, action uint32) [32]byte {
	return ClientMessage(win, a.Position, src, 0, uint32(uint16(rootX))<<16|uint32(uint16(rootY)), t, action)
}

// StatusMsg builds an XdndStatus from target to the source win. The
// rectangle is empty and the flags ask for a position on every move.
func (a *DndAtoms) StatusMsg(win, target uint32, accept bool, action uint32) [32]byte {
	flags := uint32(2)
	if accept {
		flags |= 1
	} else {
		action = 0
	}
	return ClientMessage(win, a.Status, target, flags, 0, 0, action)
}

// LeaveMsg builds an XdndLeave from src to win.
func (a *DndAtoms) LeaveMsg(win, src uint32) [32]byte {
	return ClientMessage(win, a.Leave, src)
}

// DropMsg builds an XdndDrop from src to win.
func (a *DndAtoms) DropMsg(win, src, t uint32) [32]byte {
	return ClientMessage(win, a.Drop, src, 0, t)
}

// FinishedMsg builds an XdndFinished from target to the source win.
func (a *DndAtoms) FinishedMsg(win, target uint32, accepted bool, action uint32) [32]byte {
	if !accepted {
		action = 0
	}
	return ClientMessage(win, a.Finished, target, uint32(b2u(accepted)), action)
}

var errDndShort = errors.New("x11: short GetAtomName reply")

// GetAtomName returns an atom's name. Names longer than MaxAtomName are
// refused.
func (c *Conn) GetAtomName(atom uint32) (string, error) {
	var e enc
	e.u32(atom)
	ck, err := c.sendReply(opGetAtomName, 0, e)
	if err != nil {
		return "", err
	}
	r, err := c.reply(ck)
	if err != nil {
		return "", err
	}
	return parseAtomName(r)
}

func parseAtomName(r []byte) (string, error) {
	if len(r) < 32 {
		return "", errDndShort
	}
	n := int(le.Uint16(r[8:]))
	if n > MaxAtomName {
		return "", errors.New("x11: atom name too long")
	}
	if n > len(r)-32 {
		return "", errDndShort
	}
	return string(r[32 : 32+n]), nil
}

// DndTypeList reads a source's XdndTypeList: at most MaxDndTypes atoms,
// without the empty ones.
func (c *Conn) DndTypeList(src uint32, a *DndAtoms) ([]uint32, error) {
	p, err := c.GetProperty(src, a.TypeList, 4*MaxDndTypes)
	if err != nil {
		return nil, err
	}
	return dndTypes(p), nil
}

// dndTypes returns the atoms of an XdndTypeList property, at most
// MaxDndTypes of them.
func dndTypes(p Property) []uint32 {
	if p.Type != AtomAtom {
		return nil
	}
	var out []uint32
	for _, t := range p.Uint32s() {
		if len(out) == MaxDndTypes {
			break
		}
		if t != 0 {
			out = append(out, t)
		}
	}
	return out
}

// DndAware reports whether win takes XDND drops, the version it speaks,
// and the window XDND messages for it go to: its XdndProxy when that
// proxy names itself as the spec asks, else win. As GDK and Qt do,
// XdndAware and the version are read from the proxy when there is one,
// so a window that only has an XdndProxy is a target too.
func (c *Conn) DndAware(win uint32, a *DndAtoms) (version uint8, dest uint32, ok bool, err error) {
	dest = win
	px, err := c.GetProperty(win, a.Proxy, 4)
	if err != nil {
		return 0, 0, false, err
	}
	if proxy, ok := windowValue(px); ok && proxy != 0 && proxy != win {
		// A proxy left behind by a dead client would swallow the
		// messages, so it must name itself.
		if self, err := c.GetProperty(proxy, a.Proxy, 4); err == nil {
			if v, ok := windowValue(self); ok && v == proxy {
				dest = proxy
			}
		}
	}
	p, err := c.GetProperty(dest, a.Aware, 4)
	if err != nil {
		if dest == win {
			return 0, 0, false, err
		}
		return 0, 0, false, nil // the proxy went away meanwhile
	}
	version, ok = awareVersion(p)
	if !ok {
		return 0, 0, false, nil
	}
	return version, dest, true, nil
}

func awareVersion(p Property) (uint8, bool) {
	if p.Type != AtomAtom || p.Format != 32 || len(p.Value) < 4 {
		return 0, false
	}
	return uint8(min(le.Uint32(p.Value), 255)), true
}

func windowValue(p Property) (uint32, bool) {
	if p.Type != AtomWindow || p.Format != 32 || len(p.Value) < 4 {
		return 0, false
	}
	return le.Uint32(p.Value), true
}

// QueryPointer returns the core pointer's root position and the state of
// its buttons and modifiers (the same bits as InputEvent.State).
func (c *Conn) QueryPointer(win uint32) (rootX, rootY int16, state uint16, err error) {
	var e enc
	e.u32(win)
	ck, err := c.sendReply(opQueryPointer, 0, e)
	if err != nil {
		return 0, 0, 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, 0, 0, err
	}
	if len(r) < 26 {
		return 0, 0, 0, errors.New("x11: short QueryPointer reply")
	}
	return int16(le.Uint16(r[16:])), int16(le.Uint16(r[18:])), le.Uint16(r[24:]), nil
}

// QueryKeymap returns which keys are down: bit kc%8 of byte kc/8 is
// set for key code kc.
func (c *Conn) QueryKeymap() ([32]byte, error) {
	var keys [32]byte
	ck, err := c.sendReply(opQueryKeymap, 0, nil)
	if err != nil {
		return keys, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return keys, err
	}
	if len(r) < 40 {
		return keys, errors.New("x11: short QueryKeymap reply")
	}
	copy(keys[:], r[8:40])
	return keys, nil
}

// TranslateChild is TranslateCoordinates that also returns the child of
// dst that holds the point, or 0.
func (c *Conn) TranslateChild(src, dst uint32, x, y int16) (int16, int16, uint32, error) {
	var e enc
	e.u32(src)
	e.u32(dst)
	e.i16(x)
	e.i16(y)
	ck, err := c.sendReply(opTranslateCoordinates, 0, e)
	if err != nil {
		return 0, 0, 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, 0, 0, err
	}
	return int16(le.Uint16(r[12:])), int16(le.Uint16(r[14:])), le.Uint32(r[8:]), nil
}

// DndTarget is a window that takes XDND drops.
type DndTarget struct {
	Window  uint32 // the XdndAware window
	Dest    uint32 // where messages for it go (Window or its proxy)
	Version uint8
}

// FindDndTarget finds the XdndAware window under the root position
// (x, y): the topmost child of the root there, or, below a window
// manager's frame, the first XdndAware window on the way down. It
// returns a zero DndTarget when there is none.
func (c *Conn) FindDndTarget(x, y int16, a *DndAtoms) (DndTarget, error) {
	root := c.Screen().Root
	win := root
	for range maxDndDepth {
		_, _, child, err := c.TranslateChild(root, win, x, y)
		if err != nil || child == 0 {
			return DndTarget{}, gone(err)
		}
		v, dest, ok, err := c.DndAware(child, a)
		if err != nil {
			return DndTarget{}, gone(err)
		}
		if ok {
			return DndTarget{child, dest, v}, nil
		}
		win = child
	}
	return DndTarget{}, nil
}

// gone turns an X error (a window that went away while it was looked at)
// into no error; a connection error stays.
func gone(err error) error {
	var xe *Error
	if errors.As(err, &xe) {
		return nil
	}
	return err
}
