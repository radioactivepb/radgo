package x11

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Selections (the clipboard and the primary selection) after the ICCCM,
// chapter 2: an unmapped window owns them and receives what other
// clients convert. Text is offered as UTF8_STRING, the
// text/plain;charset=utf-8 and text/plain MIME types, TEXT (as
// UTF8_STRING) and STRING (ISO 8859-1), and read as UTF8_STRING, falling
// back to STRING. Transfers larger than a chunk go incrementally (INCR)
// both ways. MULTIPLE is not supported: such requests are refused.

const (
	opSetSelectionOwner = 22
	opGetSelectionOwner = 23
	opConvertSelection  = 24
)

// Selection event codes.
const (
	EvSelectionClear   = 29
	EvSelectionRequest = 30
	EvSelectionNotify  = 31
)

// SetSelectionOwner makes win (0: nobody) the owner of a selection from
// time t on.
func (c *Conn) SetSelectionOwner(win, sel, t uint32) error {
	var e enc
	e.u32(win)
	e.u32(sel)
	e.u32(t)
	_, err := c.send(opSetSelectionOwner, 0, e)
	return err
}

// GetSelectionOwner returns a selection's owner window, or 0.
func (c *Conn) GetSelectionOwner(sel uint32) (uint32, error) {
	var e enc
	e.u32(sel)
	ck, err := c.sendReply(opGetSelectionOwner, 0, e)
	if err != nil {
		return 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return 0, err
	}
	return le.Uint32(r[8:]), nil
}

// ConvertSelection asks the owner of sel to store it as target in prop
// on requestor. It returns the request's sequence number.
func (c *Conn) convertSelection(requestor, sel, target, prop, t uint32) (uint64, error) {
	var e enc
	e.u32(requestor)
	e.u32(sel)
	e.u32(target)
	e.u32(prop)
	e.u32(t)
	return c.send(opConvertSelection, 0, e)
}

// ConvertSelection asks the owner of sel to store it as target in prop
// on requestor at time t, as another client would.
func (c *Conn) ConvertSelection(requestor, sel, target, prop, t uint32) error {
	_, err := c.convertSelection(requestor, sel, target, prop, t)
	return err
}

// changeProperty is ChangeProperty with a mode: 0 Replace, 2 Append. It
// returns the request's sequence number.
func (c *Conn) changeProperty(mode uint8, win, prop, typ uint32, format uint8, data []byte) (uint64, error) {
	var e enc
	e.u32(win)
	e.u32(prop)
	e.u32(typ)
	e.u8(format)
	e.pad(3)
	e.u32(uint32(len(data) / int(format/8)))
	e.bytes(data)
	return c.send(opChangeProperty, mode, e)
}

// getPropertyAt reads up to n bytes of a property from byte offset off
// (a multiple of 4), and returns how many bytes follow.
func (c *Conn) getPropertyAt(win, prop uint32, off, n int) (Property, int, error) {
	var e enc
	e.u32(win)
	e.u32(prop)
	e.u32(0) // AnyPropertyType
	e.u32(uint32(off / 4))
	e.u32(uint32((n + 3) / 4))
	ck, err := c.sendReply(opGetProperty, 0, e)
	if err != nil {
		return Property{}, 0, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return Property{}, 0, err
	}
	p, err := parseProperty(r)
	return p, int(min(le.Uint32(r[12:]), 1<<30)), err
}

// SelectionRequestEvent is a SelectionRequest.
type SelectionRequestEvent struct {
	Time, Owner, Requestor, Selection, Target, Property uint32
}

// DecodeSelectionRequest decodes a SelectionRequest.
func DecodeSelectionRequest(ev []byte) SelectionRequestEvent {
	return SelectionRequestEvent{le.Uint32(ev[4:]), le.Uint32(ev[8:]), le.Uint32(ev[12:]),
		le.Uint32(ev[16:]), le.Uint32(ev[20:]), le.Uint32(ev[24:])}
}

// SelectionNotifyEvent is a SelectionNotify.
type SelectionNotifyEvent struct {
	Time, Requestor, Selection, Target, Property uint32
}

// DecodeSelectionNotify decodes a SelectionNotify.
func DecodeSelectionNotify(ev []byte) SelectionNotifyEvent {
	return SelectionNotifyEvent{le.Uint32(ev[4:]), le.Uint32(ev[8:]), le.Uint32(ev[12:]), le.Uint32(ev[16:]), le.Uint32(ev[20:])}
}

func selectionNotify(n SelectionNotifyEvent) [32]byte {
	var ev [32]byte
	ev[0] = EvSelectionNotify
	le.PutUint32(ev[4:], n.Time)
	le.PutUint32(ev[8:], n.Requestor)
	le.PutUint32(ev[12:], n.Selection)
	le.PutUint32(ev[16:], n.Target)
	le.PutUint32(ev[20:], n.Property)
	return ev
}

// ErrNoSelection means nobody owns the selection, or its owner could not
// give it as text.
var ErrNoSelection = errors.New("x11: no text selection")

// MaxSelection bounds the size of a selection read from another client.
const MaxSelection = 64 << 20

// ErrSelectionTooLarge means a selection has more than MaxSelection bytes.
var ErrSelectionTooLarge = errors.New("x11: selection too large")

type selAtoms struct {
	clipboard, targets, timestamp, multiple, utf8, text, mimeUTF8, mimeText, incr, prop, stamp uint32
}

type ownedSel struct {
	text string
	// data is text as bytes, made once by Set and never written to:
	// every answer and every outgoing INCR transfer shares it instead of
	// copying the text per request. latin1 is the STRING form, made on
	// the first request for it.
	data, latin1 []byte
	time         uint32 // when it was acquired
	ok           bool
	// noText means the selection holds only extra (SetData without
	// text): the text targets are not offered.
	noText bool
	// extra holds the other targets of SetData, by target atom.
	extra map[uint32][]byte
}

// offered is a selection this client owns holding data by target, as
// for drag and drop (Offer).
type offered struct {
	sel  uint32
	time uint32
	data map[uint32][]byte
	ok   bool
}

// incrOut is an incremental transfer to another client.
type incrOut struct {
	win, prop, typ uint32
	data           []byte
	off            int
	last           time.Time // last progress
}

// Selections owns and reads the CLIPBOARD and PRIMARY selections. Feed
// it every event with Handle, and call Expire now and then.
type Selections struct {
	c     *Conn
	win   uint32
	atoms selAtoms
	own   [2]ownedSel // CLIPBOARD, PRIMARY
	offer offered     // another selection, served by target (Offer)
	out   []*incrOut
	// watched holds the event masks this client selects on windows it
	// does not own (see Watch).
	watched map[uint32]uint32

	// Chunk is the largest property written at once; larger text goes
	// with INCR.
	Chunk int
	// Timeout is how long a reader waits for each step of the owner's
	// answer, and how long an outgoing INCR transfer may stall.
	Timeout time.Duration
	// Limit bounds the time a whole read (Get) may take, however
	// steadily the owner answers.
	Limit time.Duration

	// Pump, if set, is offered every event that arrives while Set or
	// Get waits for the server or the selection's owner and that is not
	// selection business (Handle takes that). It returns true if it
	// handled the event, which then leaves the queue; the others stay
	// queued, in order, for the caller's next Events. Pump runs on the
	// goroutine that called Set or Get, inside Conn.WaitEvent: it may
	// send requests but must not wait for replies or events, and must
	// not call Set or Get. The window backend uses it to answer
	// _NET_WM_PING and repaint exposed areas while a slow owner keeps
	// the app's goroutine in Get.
	Pump func(ev []byte) bool
}

// NewSelections makes the selection window.
func NewSelections(c *Conn) (*Selections, error) {
	as, err := c.InternAtoms("CLIPBOARD", "TARGETS", "TIMESTAMP", "MULTIPLE", "UTF8_STRING", "TEXT",
		"text/plain;charset=utf-8", "text/plain", "INCR", "_RADUI_SELECTION", "_RADUI_TIMESTAMP")
	if err != nil {
		return nil, err
	}
	id, err := c.NewID()
	if err != nil {
		return nil, err
	}
	if err := c.CreateWindow(id, c.Screen().Root, -10, -10, 1, 1, 0, 0,
		Values{{Bit: CWOverrideRedirect, Val: 1}, {Bit: CWEventMask, Val: PropertyChangeMask}}); err != nil {
		return nil, err
	}
	s := &Selections{c: c, win: id, Timeout: 2 * time.Second, Limit: 10 * time.Second,
		Chunk: min(256<<10, c.MaxRequestBytes()-64)}
	s.atoms = selAtoms{as[0], as[1], as[2], as[3], as[4], as[5], as[6], as[7], as[8], as[9], as[10]}
	return s, nil
}

// Window returns the window that owns and receives selections.
func (s *Selections) Window() uint32 { return s.win }

// maxOutgoing bounds the outgoing INCR transfers running at once. They
// share the owned text, but each keeps the text of the selection it was
// asked for alive (an older copy after a new Set) and costs the
// requestor's event mask, until it ends or Expire drops it.
const maxOutgoing = 16

// Watch records that this client selects mask on win, a window it does
// not own (such as a root window, for Xft.dpi). An INCR transfer to win
// then adds PropertyChangeMask to mask while it runs and puts mask back
// when it ends, instead of replacing the mask and clearing it.
//
// Call Watch again whenever the client changes its mask on win, and
// call it from the goroutine that calls Handle. A transfer running on
// win at that moment gets PropertyChangeMask added back at once if mask
// lacks it, and its end restores the new mask, not the old one.
func (s *Selections) Watch(win, mask uint32) {
	if s.watched == nil {
		s.watched = map[uint32]uint32{}
	}
	s.watched[win] = mask
	if s.sending(win) {
		s.listen(win)
	}
}

// sending reports whether an outgoing transfer to win is running.
func (s *Selections) sending(win uint32) bool {
	for _, x := range s.out {
		if x.win == win {
			return true
		}
	}
	return false
}

// isRoot reports whether win is a root window of the server.
func (s *Selections) isRoot(win uint32) bool {
	for _, sc := range s.c.Setup.Screens {
		if sc.Root == win {
			return true
		}
	}
	return false
}

// listen selects PropertyChangeMask on the requestor of a transfer, on
// top of any mask the rest of the client relies on. serve calls it only
// for the first transfer to a window; later ones share that mask.
func (s *Selections) listen(win uint32) {
	if win == s.win {
		return
	}
	m, ok := s.watched[win]
	if ok && m&PropertyChangeMask != 0 {
		return // already selected; leave the mask alone
	}
	s.c.ChangeWindowAttributes(win, Values{{Bit: CWEventMask, Val: m | PropertyChangeMask}})
}

// unlisten undoes listen once no transfer to win is left.
func (s *Selections) unlisten(win uint32) {
	if win == s.win {
		return
	}
	m, ok := s.watched[win]
	if ok && m&PropertyChangeMask != 0 {
		return
	}
	s.c.ChangeWindowAttributes(win, Values{{Bit: CWEventMask, Val: m}})
}

func (s *Selections) atom(primary bool) (uint32, int) {
	if primary {
		return AtomPrimary, 1
	}
	return s.atoms.clipboard, 0
}

// Set makes this client the owner of the clipboard (or the primary
// selection) holding text.
func (s *Selections) Set(primary bool, text string) error {
	return s.SetData(primary, text, true, nil)
}

// SetData makes this client the owner of the clipboard (or the primary
// selection) holding extra by target atom, and text (in its usual
// targets) when hasText. TARGETS lists them all. The maps and slices
// are kept, not copied: the caller must not change them.
func (s *Selections) SetData(primary bool, text string, hasText bool, extra map[uint32][]byte) error {
	sel, i := s.atom(primary)
	t, err := s.serverTime()
	if err != nil {
		return err
	}
	if err := s.c.SetSelectionOwner(s.win, sel, t); err != nil {
		return err
	}
	owner, err := s.c.GetSelectionOwner(sel)
	if err != nil {
		return err
	}
	if owner != s.win {
		return errors.New("x11: could not take the selection")
	}
	s.own[i] = ownedSel{text: text, data: []byte(text), time: t, ok: true, noText: !hasText, extra: extra}
	return nil
}

// Targets lists the targets of the clipboard (or the primary selection)
// as atoms: this client's own, or what its owner answers to TARGETS.
// It reads as Get does, and returns ErrNoSelection when nobody owns
// the selection or the owner gives no list.
func (s *Selections) Targets(primary bool) ([]uint32, error) {
	sel, i := s.atom(primary)
	if o := &s.own[i]; o.ok {
		return s.ownTargets(o), nil
	}
	typ, data, err := s.ConvertAt(sel, s.atoms.targets, 0)
	if err != nil {
		return nil, err
	}
	if typ != AtomAtom && typ != s.atoms.targets {
		return nil, ErrNoSelection
	}
	out := make([]uint32, 0, len(data)/4)
	for j := 0; j+4 <= len(data); j += 4 {
		out = append(out, le.Uint32(data[j:]))
	}
	return out, nil
}

// Read reads the clipboard (or the primary selection) as target: this
// client's own data, or its owner's answer, as ConvertAt reads it (up
// to MaxSelection bytes).
func (s *Selections) Read(primary bool, target uint32) ([]byte, error) {
	sel, i := s.atom(primary)
	if o := &s.own[i]; o.ok {
		if _, _, d, ok := s.convertOwned(o, target); ok && target != s.atoms.targets && target != s.atoms.timestamp {
			return d, nil
		}
		return nil, ErrNoSelection
	}
	_, data, err := s.ConvertAt(sel, target, 0)
	return data, err
}

// Owner returns the window that owns the clipboard (or the primary
// selection), or 0.
func (s *Selections) Owner(primary bool) (uint32, error) {
	sel, _ := s.atom(primary)
	return s.c.GetSelectionOwner(sel)
}

// Owned returns the text of a selection this client owns.
func (s *Selections) Owned(primary bool) (string, bool) {
	_, i := s.atom(primary)
	return s.own[i].text, s.own[i].ok && !s.own[i].noText
}

// serverTime gets a current server time stamp from a PropertyNotify, as
// the ICCCM suggests, by appending nothing to a property.
func (s *Selections) serverTime() (uint32, error) {
	return s.serverTimeBy(time.Now().Add(s.Timeout))
}

func (s *Selections) serverTimeBy(deadline time.Time) (uint32, error) {
	seq, err := s.c.changeProperty(2, s.win, s.atoms.stamp, AtomInteger, 8, nil)
	if err != nil {
		return 0, err
	}
	var t uint32
	err = s.waitUntil(deadline, func(ev []byte) bool {
		if Code(ev) != EvPropertyNotify || s.c.EventSeq(ev) < seq {
			return false
		}
		pe := DecodeProperty(ev)
		if pe.Window != s.win || pe.Atom != s.atoms.stamp {
			return false
		}
		t = pe.Time
		return true
	})
	return t, err
}

// waitUntil waits until deadline for an event match accepts. Meanwhile
// it serves other clients' selection requests, so two clients reading
// each other's selections do not stall, and offers every other event
// to Pump.
func (s *Selections) waitUntil(deadline time.Time, match func(ev []byte) bool) error {
	return s.c.WaitEvent(deadline, func(ev []byte) (take, stop bool) {
		if match(ev) {
			return true, true
		}
		if s.Handle(ev) {
			return true, false
		}
		if Code(ev) == EvPropertyNotify {
			// Our own delete of a piece just read. Left in the queue,
			// each would be looked at again for every later piece.
			if pe := DecodeProperty(ev); pe.Window == s.win && pe.Deleted {
				return true, false
			}
		}
		return s.Pump != nil && s.Pump(ev), false
	})
}

// readClock is the deadline of one Get: Timeout after the last step
// the server or the owner answered, and never past Limit from the
// start, whatever the number of targets tried and INCR chunks read.
type readClock struct {
	timeout time.Duration
	last    time.Time // the start, or the last answer that counted
	end     time.Time // start + Limit
}

func (r *readClock) deadline() time.Time { return minTime(r.last.Add(r.timeout), r.end) }

// progress pushes the deadline out after an answer.
func (r *readClock) progress() { r.last = time.Now() }

// ConvertAt reads selection sel as target, as of server time t (0 takes
// the current server time), and returns the data's type and bytes, by
// the same rules as Get: up to MaxSelection bytes, within Limit of the
// start and Timeout of the last answer. It returns ErrNoSelection when
// the owner refuses and ErrTimeout when it does not answer.
func (s *Selections) ConvertAt(sel, target, t uint32) (uint32, []byte, error) {
	now := time.Now()
	clock := &readClock{timeout: s.Timeout, last: now, end: now.Add(s.Limit)}
	if t == 0 {
		var err error
		if t, err = s.serverTimeBy(clock.deadline()); err != nil {
			return 0, nil, err
		}
		clock.progress()
	}
	return s.convert(clock, sel, target, t)
}

// Get returns the text of the clipboard (or the primary selection),
// whoever owns it. It returns ErrNoSelection when nobody does or the
// owner refuses to give text, and ErrTimeout when the owner does not
// answer.
//
// Get waits on the caller's goroutine, serving selection requests and
// offering other events to Pump. It returns within Limit of its start,
// and within Timeout of the last answer from the server or the owner
// (the time stamp, the answer to a conversion, an INCR chunk that adds
// data), so an owner that never answers costs Timeout.
func (s *Selections) Get(primary bool) (string, error) {
	sel, i := s.atom(primary)
	if s.own[i].ok {
		if s.own[i].noText {
			return "", ErrNoSelection
		}
		return s.own[i].text, nil
	}
	now := time.Now()
	clock := &readClock{timeout: s.Timeout, last: now, end: now.Add(s.Limit)}
	// One time stamp serves every target: an answer is matched on the
	// target too.
	t, err := s.serverTimeBy(clock.deadline())
	if err != nil {
		return "", err
	}
	clock.progress()
	for _, target := range []uint32{s.atoms.utf8, AtomString} {
		typ, data, err := s.convert(clock, sel, target, t)
		if errors.Is(err, ErrNoSelection) {
			continue
		}
		if err != nil {
			return "", err
		}
		if text, ok := s.decode(typ, data); ok {
			return text, nil
		}
	}
	return "", ErrNoSelection
}

// decode turns property data of type typ into text. Invalid UTF-8 from
// another client becomes U+FFFD.
func (s *Selections) decode(typ uint32, data []byte) (string, bool) {
	switch typ {
	case s.atoms.utf8, s.atoms.mimeUTF8, s.atoms.mimeText, s.atoms.text:
		return strings.ToValidUTF8(string(data), "\uFFFD"), true
	case AtomString:
		return fromLatin1(data), true
	}
	return "", false
}

func fromLatin1(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		out = utf8.AppendRune(out, rune(c))
	}
	return string(out)
}

func toLatin1(s string) []byte {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xff {
			r = '?'
		}
		b = append(b, byte(r))
	}
	return b
}

// convert has sel's owner store it as target on our window and reads it,
// incrementally if the owner wants, by clock's deadline.
//
// The request carries the real time stamp t, and only the answer to it
// is taken: same selection, target and time (owners that answer with
// CurrentTime are let through), and the property asked for or None. A
// late answer to an earlier request that timed out is left alone.
func (s *Selections) convert(clock *readClock, sel, target, t uint32) (uint32, []byte, error) {
	c, prop := s.c, s.atoms.prop
	seq, err := c.convertSelection(s.win, sel, target, prop, t)
	if err != nil {
		return 0, nil, err
	}
	var n SelectionNotifyEvent
	err = s.waitUntil(clock.deadline(), func(ev []byte) bool {
		if Code(ev) != EvSelectionNotify || c.EventSeq(ev) < seq {
			return false
		}
		n = DecodeSelectionNotify(ev)
		return n.Requestor == s.win && n.Selection == sel && n.Target == target &&
			(n.Time == t || n.Time == 0) && (n.Property == 0 || n.Property == prop)
	})
	if err != nil {
		return 0, nil, err
	}
	clock.progress()
	if n.Property == 0 {
		return 0, nil, ErrNoSelection
	}
	p, delSeq, err := s.take(n.Property)
	if err != nil {
		return 0, nil, err
	}
	if p.Type != s.atoms.incr {
		return p.Type, p.Value, nil
	}
	// INCR: deleting the property asked for the first chunk; each chunk
	// comes as a new value, and an empty one ends the transfer.
	//
	// This runs on the UI thread, so the transfer is under the Get's
	// clock: Timeout from the last chunk that added data, and never past
	// Limit from the start of the Get. A new value that is gone again
	// when read, or that adds nothing, does not push the deadline out.
	var data []byte
	typ := uint32(0)
	for {
		err := s.waitUntil(clock.deadline(), func(ev []byte) bool {
			if Code(ev) != EvPropertyNotify || c.EventSeq(ev) < delSeq {
				return false
			}
			pe := DecodeProperty(ev)
			return pe.Window == s.win && pe.Atom == n.Property && !pe.Deleted
		})
		if err != nil {
			s.deleteProperty(n.Property) // a chunk may have come since: don't leave it
			return 0, nil, err
		}
		p, delSeq, err = s.take(n.Property)
		if err != nil {
			return 0, nil, err
		}
		if p.Type == 0 {
			continue // already deleted again; wait for the next value
		}
		if len(p.Value) == 0 {
			return typ, data, nil
		}
		if len(data)+len(p.Value) > MaxSelection {
			return 0, nil, ErrSelectionTooLarge
		}
		typ = p.Type
		data = append(data, p.Value...)
		clock.progress()
	}
}

// timeBefore reports whether server time a is earlier than b. Server
// time is a 32-bit millisecond counter that wraps every 49.7 days, so
// times are compared as the X protocol says: a is earlier when it is
// less than 2^31 ms behind b, modulo the wrap.
func timeBefore(a, b uint32) bool { return int32(a-b) < 0 }

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (s *Selections) deleteProperty(prop uint32) {
	var e enc
	e.u32(s.win)
	e.u32(prop)
	s.c.send(opDeleteProperty, 0, e)
	s.c.Flush()
}

// take reads a property of our window whole and deletes it. It returns
// the sequence number of the delete.
func (s *Selections) take(prop uint32) (Property, uint64, error) {
	var out Property
	for off := 0; ; {
		p, after, err := s.c.getPropertyAt(s.win, prop, off, 4<<20)
		if err != nil {
			return out, 0, err
		}
		if off == 0 {
			out.Type, out.Format = p.Type, p.Format
		}
		out.Value = append(out.Value, p.Value...)
		if after == 0 || len(p.Value) == 0 {
			break
		}
		if len(out.Value)+after > MaxSelection {
			return out, 0, ErrSelectionTooLarge
		}
		off += len(p.Value)
	}
	var e enc
	e.u32(s.win)
	e.u32(prop)
	seq, err := s.c.send(opDeleteProperty, 0, e)
	if err == nil {
		err = s.c.Flush()
	}
	return out, seq, err
}

// Handle handles selection events: requests from other clients, the
// loss of a selection, and progress of incremental transfers to other
// clients. It reports whether ev was one of those.
func (s *Selections) Handle(ev []byte) bool {
	switch Code(ev) {
	case EvSelectionRequest:
		s.serve(DecodeSelectionRequest(ev))
		return true
	case EvSelectionClear:
		owner, sel, t := le.Uint32(ev[8:]), le.Uint32(ev[12:]), le.Uint32(ev[4:])
		if owner != s.win {
			return true
		}
		for i, a := range []uint32{s.atoms.clipboard, AtomPrimary} {
			// A clear from before we took the selection again is stale.
			if a == sel && s.own[i].ok && !timeBefore(t, s.own[i].time) {
				s.own[i] = ownedSel{}
			}
		}
		if s.offer.ok && s.offer.sel == sel && !timeBefore(t, s.offer.time) {
			s.offer = offered{}
		}
		return true
	case EvPropertyNotify:
		pe := DecodeProperty(ev)
		if !pe.Deleted {
			return s.outgoing(pe.Window, pe.Atom) != nil
		}
		x := s.outgoing(pe.Window, pe.Atom)
		if x == nil {
			return false
		}
		s.sendChunk(x)
		return true
	}
	return false
}

func (s *Selections) outgoing(win, prop uint32) *incrOut {
	for _, x := range s.out {
		if x.win == win && x.prop == prop {
			return x
		}
	}
	return nil
}

// sendChunk writes the next chunk of an incremental transfer, after the
// requestor deleted the last one.
func (s *Selections) sendChunk(x *incrOut) {
	n := min(len(x.data)-x.off, s.Chunk)
	s.c.ChangeProperty(x.win, x.prop, x.typ, 8, x.data[x.off:x.off+n])
	x.off += n
	x.last = time.Now()
	if n == 0 {
		s.drop(x) // the requestor deletes the empty chunk; nothing more to do
	}
}

// remove takes an outgoing transfer off the list.
func (s *Selections) remove(x *incrOut) {
	for i, y := range s.out {
		if y == x {
			s.out = append(s.out[:i], s.out[i+1:]...)
			return
		}
	}
}

// drop ends an outgoing transfer, and stops listening to the requestor
// window once no transfer to it is left.
func (s *Selections) drop(x *incrOut) {
	s.remove(x)
	if !s.sending(x.win) {
		s.unlisten(x.win)
	}
}

// endOn ends the outgoing transfer on win and prop, if one is running.
func (s *Selections) endOn(win, prop uint32) {
	if x := s.outgoing(win, prop); x != nil {
		s.drop(x)
	}
}

// Expire drops outgoing transfers that have stalled for five times
// Timeout, as when
// the requestor quit. It returns how many are still going.
func (s *Selections) Expire(now time.Time) int {
	for i := 0; i < len(s.out); {
		if x := s.out[i]; now.Sub(x.last) > 5*s.Timeout {
			s.drop(x)
			continue
		}
		i++
	}
	return len(s.out)
}

// targets lists what an owned text selection can be converted to.
func (s *Selections) targets() []uint32 {
	a := &s.atoms
	return []uint32{a.targets, a.timestamp, a.utf8, a.mimeUTF8, a.mimeText, a.text, AtomString}
}

// ownTargets lists what o can be converted to: TARGETS and TIMESTAMP,
// the text targets when o has text, then its extra targets in atom
// order.
func (s *Selections) ownTargets(o *ownedSel) []uint32 {
	ts := s.targets()
	if o.noText {
		ts = ts[:2]
	}
	for _, t := range slices.Sorted(maps.Keys(o.extra)) {
		if !slices.Contains(ts, t) {
			ts = append(ts, t)
		}
	}
	return ts
}

// convertOwned returns the property type, format and data for the owned
// text converted to target, or false if it can't be. Text answers share
// o's bytes; the caller must not write to them.
func (s *Selections) convertOwned(o *ownedSel, target uint32) (typ uint32, format uint8, data []byte, ok bool) {
	a := &s.atoms
	switch target {
	case a.targets:
		var b []byte
		for _, t := range s.ownTargets(o) {
			b = le.AppendUint32(b, t)
		}
		return AtomAtom, 32, b, true
	case a.timestamp:
		return AtomInteger, 32, le.AppendUint32(nil, o.time), true
	}
	if d, ok := o.extra[target]; ok {
		return target, 8, d, true
	}
	if o.noText {
		return 0, 0, nil, false
	}
	switch target {
	case a.utf8, a.text:
		return a.utf8, 8, o.data, true
	case a.mimeUTF8, a.mimeText:
		return target, 8, o.data, true
	case AtomString:
		if o.latin1 == nil {
			o.latin1 = toLatin1(o.text)
		}
		return AtomString, 8, o.latin1, true
	}
	return 0, 0, nil, false
}

// Offer makes this client the owner of selection sel, taken at server
// time t, holding data by target atom, as XdndSelection does for a drag.
// It answers TARGETS and TIMESTAMP too. It does not apply to CLIPBOARD
// or PRIMARY, which Set owns. One selection is offered at a time; a new
// Offer replaces the last.
func (s *Selections) Offer(sel, t uint32, data map[uint32][]byte) error {
	if sel == s.atoms.clipboard || sel == AtomPrimary {
		return errors.New("x11: Offer of the clipboard or primary selection")
	}
	s.offer = offered{}
	if err := s.c.SetSelectionOwner(s.win, sel, t); err != nil {
		return err
	}
	owner, err := s.c.GetSelectionOwner(sel)
	if err != nil {
		return err
	}
	if owner != s.win {
		return errors.New("x11: could not take the selection")
	}
	s.offer = offered{sel, t, data, true}
	return nil
}

// Withdraw stops serving the selection Offer took. The client stays its
// owner, but requests are refused.
func (s *Selections) Withdraw() { s.offer = offered{} }

// convertOffer is convertOwned for the offered selection.
func (s *Selections) convertOffer(target uint32) (typ uint32, format uint8, data []byte, ok bool) {
	a := &s.atoms
	switch target {
	case a.targets:
		b := le.AppendUint32(nil, a.targets)
		b = le.AppendUint32(b, a.timestamp)
		for _, t := range slices.Sorted(maps.Keys(s.offer.data)) {
			if t != a.targets && t != a.timestamp {
				b = le.AppendUint32(b, t)
			}
		}
		return AtomAtom, 32, b, true
	case a.timestamp:
		return AtomInteger, 32, le.AppendUint32(nil, s.offer.time), true
	}
	if d, ok := s.offer.data[target]; ok {
		return target, 8, d, true
	}
	return 0, 0, nil, false
}

// serve answers another client's SelectionRequest.
func (s *Selections) serve(r SelectionRequestEvent) {
	prop := r.Property
	if prop == 0 { // an obsolete client: use the target as the property
		prop = r.Target
	}
	n := SelectionNotifyEvent{Time: r.Time, Requestor: r.Requestor, Selection: r.Selection, Target: r.Target}
	defer func() { s.c.SendEvent(false, r.Requestor, 0, selectionNotify(n)) }()
	o := &ownedSel{}
	switch r.Selection {
	case s.atoms.clipboard:
		o = &s.own[0]
	case AtomPrimary:
		o = &s.own[1]
	}
	conv := func(target uint32) (uint32, uint8, []byte, bool) { return s.convertOwned(o, target) }
	if !o.ok && s.offer.ok && r.Selection == s.offer.sel {
		o = &ownedSel{time: s.offer.time, ok: true}
		conv = s.convertOffer
	}
	// The requestor id comes from the other client. Serving it may write
	// a property and, for INCR, set and later clear our event mask on
	// it; on a window of this client that would replace the window's
	// own mask (keys, pointer, exposure) and then switch it off. Our own
	// reader uses s.win; any other window of ours is refused. So is a
	// root window: we watch it for Xft.dpi, and no real client reads a
	// selection into it.
	if r.Requestor != s.win && (r.Requestor&^s.c.Setup.ResourceMask == s.c.Setup.ResourceIDBase || s.isRoot(r.Requestor)) {
		return
	}
	if !o.ok || r.Owner != s.win || (r.Time != 0 && timeBefore(r.Time, o.time)) {
		s.endOn(r.Requestor, prop)
		return // refused: Property stays None
	}
	typ, format, data, ok := conv(r.Target)
	if !ok {
		// A new request on the property means the requestor gave up on
		// any transfer there, as below.
		s.endOn(r.Requestor, prop)
		return
	}
	incr := len(data) > s.Chunk && format == 8
	// listening: our mask on the requestor already has PropertyChangeMask
	// in it, from a transfer to it that is still running or that the new
	// one replaces.
	listening := s.sending(r.Requestor)
	if x := s.outgoing(r.Requestor, prop); x != nil {
		// One transfer per window and property: a new request means the
		// requestor gave up on the old one, so it ends, whatever the
		// new answer's size. Left running, its next chunk would land on
		// the new answer's property once the requestor deletes that.
		if incr {
			s.remove(x) // the new transfer keeps the same mask
		} else {
			s.drop(x)
		}
	}
	if incr {
		if len(s.out) >= maxOutgoing {
			if old := s.victim(); old != nil {
				s.drop(old)
				if old.win == r.Requestor && !s.sending(r.Requestor) {
					listening = false // drop put the old mask back
				}
			}
		}
		if !listening {
			s.listen(r.Requestor)
		}
		s.c.ChangeProperty32(r.Requestor, prop, s.atoms.incr, uint32(min(len(data), 1<<31-1)))
		s.out = append(s.out, &incrOut{win: r.Requestor, prop: prop, typ: typ, data: data, last: time.Now()})
	} else {
		s.c.ChangeProperty(r.Requestor, prop, typ, format, data)
	}
	n.Property = prop
}

// victim picks the outgoing transfer to end when a new one would pass
// maxOutgoing: among the transfers to the requestor window that has the
// most of them, the one that has gone longest without progress. A
// client flooding requests from one window thus ends only its own
// transfers, not another app's paste that is making progress, while a
// stalled transfer is still the first to go among equals. Refusing the
// new request instead would let stalled requestors block every paste
// until Expire.
//
// This does not stop a client that spreads its requests over 16 or more
// windows, or names other clients' windows: X11 lets any client do that
// (or simply take the selection), so it is not defended here.
func (s *Selections) victim() *incrOut {
	count := map[uint32]int{}
	for _, x := range s.out {
		count[x.win]++
	}
	var old *incrOut
	for _, x := range s.out {
		if old == nil || count[x.win] > count[old.win] ||
			(count[x.win] == count[old.win] && x.last.Before(old.last)) {
			old = x
		}
	}
	return old
}

// Close destroys the selection window, which gives up the selections.
func (s *Selections) Close() {
	s.c.DestroyWindow(s.win)
	s.out = nil
	s.offer = offered{}
}
