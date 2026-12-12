package x11

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

var testDndAtoms = DndAtoms{Aware: 200, Proxy: 201, Enter: 202, Position: 203, Status: 204, Leave: 205,
	Drop: 206, Finished: 207, Selection: 208, TypeList: 209, ActionCopy: 210, ActionMove: 211}

func TestDndMessages(t *testing.T) {
	a := &testDndAtoms
	dec := func(ev [32]byte) DndMessage {
		t.Helper()
		m, ok := a.Decode(ev[:])
		if !ok {
			t.Fatalf("% x not decoded", ev)
		}
		return m
	}
	m := dec(a.EnterMsg(1, 2, 5, []uint32{10, 11, 12, 13}))
	if m.Kind != DndEnter || m.Window != 1 || m.From != 2 || m.Version != 5 || !m.MoreTypes || !slices.Equal(m.Types, []uint32{10, 11, 12}) {
		t.Errorf("enter %+v", m)
	}
	m = dec(a.EnterMsg(1, 2, 3, []uint32{10}))
	if m.Version != 3 || m.MoreTypes || !slices.Equal(m.Types, []uint32{10}) {
		t.Errorf("short enter %+v", m)
	}
	m = dec(a.PositionMsg(1, 2, -5, 1080, 99, a.ActionMove))
	if m.Kind != DndPosition || m.RootX != -5 || m.RootY != 1080 || m.Time != 99 || m.Action != a.ActionMove {
		t.Errorf("position %+v", m)
	}
	ev := a.StatusMsg(2, 1, true, a.ActionCopy)
	if m = dec(ev); m.Kind != DndStatus || m.Window != 2 || m.From != 1 || !m.Accept || m.Action != a.ActionCopy {
		t.Errorf("status %+v", m)
	}
	if le.Uint32(ev[16:])&2 == 0 {
		t.Error("status does not ask for every position")
	}
	if m = dec(a.StatusMsg(2, 1, false, a.ActionCopy)); m.Accept || m.Action != 0 {
		t.Errorf("refusing status %+v", m)
	}
	if m = dec(a.LeaveMsg(1, 2)); m.Kind != DndLeave || m.From != 2 {
		t.Errorf("leave %+v", m)
	}
	if m = dec(a.DropMsg(1, 2, 77)); m.Kind != DndDrop || m.Time != 77 {
		t.Errorf("drop %+v", m)
	}
	if m = dec(a.FinishedMsg(2, 1, true, a.ActionMove)); m.Kind != DndFinished || !m.Accept || m.Action != a.ActionMove {
		t.Errorf("finished %+v", m)
	}
	if m = dec(a.FinishedMsg(2, 1, false, a.ActionMove)); m.Accept || m.Action != 0 {
		t.Errorf("refused finished %+v", m)
	}

	// Not XDND: another type, format 8, another event, short.
	other := ClientMessage(1, 999, 2)
	fmt8 := a.DropMsg(1, 2, 3)
	fmt8[1] = 8
	notCM := a.DropMsg(1, 2, 3)
	notCM[0] = EvPropertyNotify
	for _, ev := range [][]byte{other[:], fmt8[:], notCM[:], fmt8[:31], nil} {
		if m, ok := a.Decode(ev); ok {
			t.Errorf("% x decoded as %+v", ev, m)
		}
	}
	// A zero atom (not yet interned) never matches.
	var zero DndAtoms
	untyped := ClientMessage(1, 0, 2)
	if _, ok := zero.Decode(untyped[:]); ok {
		t.Error("type 0 decoded")
	}
	// The SendEvent bit is ignored.
	sent := a.LeaveMsg(1, 2)
	sent[0] |= 0x80
	if m := dec(sent); m.Kind != DndLeave {
		t.Errorf("sent leave %+v", m)
	}
}

func atomNameReply(n int, name string) []byte {
	r := make([]byte, 32, 32+len(name))
	r[0] = 1
	le.PutUint16(r[8:], uint16(n))
	return append(r, name...)
}

func TestDndLimits(t *testing.T) {
	if s, err := parseAtomName(atomNameReply(13, "text/uri-list")); err != nil || s != "text/uri-list" {
		t.Errorf("name %q %v", s, err)
	}
	for _, r := range [][]byte{
		atomNameReply(14, "text/uri-list"),                               // longer than the reply
		atomNameReply(65535, "x"),                                        // far longer
		atomNameReply(MaxAtomName+1, strings.Repeat("x", MaxAtomName+1)), // over the limit
		atomNameReply(1, "x")[:20],                                       // short header
	} {
		if s, err := parseAtomName(r); err == nil {
			t.Errorf("reply of %d bytes gave %q", len(r), s)
		}
	}
	if s, err := parseAtomName(atomNameReply(MaxAtomName, strings.Repeat("y", MaxAtomName))); err != nil || len(s) != MaxAtomName {
		t.Errorf("name at the limit: %d bytes, %v", len(s), err)
	}

	list := func(typ uint32, format uint8, atoms ...uint32) Property {
		p := Property{Type: typ, Format: format}
		for _, a := range atoms {
			p.Value = le.AppendUint32(p.Value, a)
		}
		return p
	}
	if got := dndTypes(list(AtomAtom, 32, 5, 0, 6)); !slices.Equal(got, []uint32{5, 6}) {
		t.Errorf("types %v", got)
	}
	if got := dndTypes(list(AtomString, 32, 5)); got != nil {
		t.Errorf("STRING list gave %v", got)
	}
	if got := dndTypes(list(AtomAtom, 8, 5)); got != nil {
		t.Errorf("format 8 list gave %v", got)
	}
	many := make([]uint32, 65535)
	for i := range many {
		many[i] = uint32(i + 1)
	}
	if got := dndTypes(list(AtomAtom, 32, many...)); len(got) != MaxDndTypes {
		t.Errorf("%d types kept of 65535, want %d", len(got), MaxDndTypes)
	}

	if v, ok := awareVersion(list(AtomAtom, 32, 5)); !ok || v != 5 {
		t.Errorf("aware %d %v", v, ok)
	}
	if v, ok := awareVersion(list(AtomAtom, 32, 1<<20)); !ok || v != 255 {
		t.Errorf("huge version %d %v", v, ok)
	}
	for _, p := range []Property{{}, list(AtomCardinal, 32, 5), list(AtomAtom, 32)} {
		if _, ok := awareVersion(p); ok {
			t.Errorf("%+v taken as XdndAware", p)
		}
	}
}

// FuzzDndDecode feeds arbitrary bytes to the XDND decoders: they must not
// panic and must keep to their limits.
func FuzzDndDecode(f *testing.F) {
	a := &testDndAtoms
	ev := a.EnterMsg(1, 2, 5, []uint32{1, 2, 3, 4})
	f.Add(ev[:], atomNameReply(3, "abc"))
	f.Add([]byte{EvClientMessage, 32}, []byte{1})
	f.Fuzz(func(t *testing.T, ev, r []byte) {
		if len(ev) >= 12 {
			le.PutUint32(ev[8:], 202+uint32(ev[8])%8) // an XDND type, mostly
		}
		if m, ok := a.Decode(ev); ok && len(m.Types) > 3 {
			t.Fatalf("%d types", len(m.Types))
		}
		if s, err := parseAtomName(r); err == nil && (len(s) > MaxAtomName || len(s) > len(r)) {
			t.Fatalf("name of %d bytes from %d", len(s), len(r))
		}
		if got := dndTypes(Property{Type: AtomAtom, Format: 32, Value: r}); len(got) > MaxDndTypes || len(got) > len(r)/4 {
			t.Fatalf("%d types from %d bytes", len(got), len(r))
		}
		awareVersion(Property{Type: AtomAtom, Format: 32, Value: r})
		windowValue(Property{Type: AtomWindow, Format: 32, Value: r})
	})
}

// TestDndTargetLookup finds XdndAware windows through a fake server:
// below a frame, through a proxy that names itself, not through a stale
// one, and gives up after maxDndDepth levels.
func TestDndTargetLookup(t *testing.T) {
	f, s := newSelServer(t)
	c := s.c
	as, err := c.InternDndAtoms()
	if err != nil {
		t.Fatal(err)
	}
	root := c.Screen().Root
	const frame, client, proxy, stale = 0x500001, 0x500002, 0x500003, 0x500004
	aware := func(win uint32, v uint32) {
		f.set(func() {
			f.props[[2]uint32{win, as.Aware}] = Property{Type: AtomAtom, Format: 32, Value: le.AppendUint32(nil, v)}
		})
	}
	f.set(func() { f.children = map[uint32]uint32{root: frame, frame: client} })
	aware(client, 4)
	got, err := c.FindDndTarget(10, 10, &as)
	if err != nil || got != (DndTarget{client, client, 4}) {
		t.Fatalf("below a frame: %+v %v", got, err)
	}
	// A proxy that names itself gets the messages.
	win := func(v uint32) Property { return Property{Type: AtomWindow, Format: 32, Value: le.AppendUint32(nil, v)} }
	f.set(func() {
		f.props[[2]uint32{client, as.Proxy}] = win(proxy)
		f.props[[2]uint32{proxy, as.Proxy}] = win(proxy)
	})
	// XdndAware and the version are read from the proxy (#47 comment
	// 6411 N1), as GDK and Qt do: a proxy that is not aware is no target.
	if got, _ := c.FindDndTarget(10, 10, &as); got.Window != 0 {
		t.Errorf("proxy without XdndAware: %+v", got)
	}
	aware(proxy, 5)
	if got, _ := c.FindDndTarget(10, 10, &as); got != (DndTarget{client, proxy, 5}) {
		t.Errorf("proxy: %+v", got)
	}
	// A window with a proxy and no XdndAware of its own is a target.
	f.set(func() { delete(f.props, [2]uint32{client, as.Aware}) })
	if got, _ := c.FindDndTarget(10, 10, &as); got != (DndTarget{client, proxy, 5}) {
		t.Errorf("proxy, client not aware: %+v", got)
	}
	aware(client, 4)
	f.set(func() { f.props[[2]uint32{client, as.Proxy}] = win(stale) })
	if got, _ := c.FindDndTarget(10, 10, &as); got != (DndTarget{client, client, 4}) {
		t.Errorf("stale proxy: %+v", got)
	}
	// Nothing under the point.
	f.set(func() { f.children = map[uint32]uint32{} })
	if got, err := c.FindDndTarget(10, 10, &as); err != nil || got.Window != 0 {
		t.Errorf("nothing: %+v %v", got, err)
	}
	// A deep tree of windows that are not aware stops at maxDndDepth.
	f.set(func() {
		f.children = map[uint32]uint32{root: 0x700000}
		for i := uint32(0x700000); i < 0x700000+1000; i++ {
			f.children[i] = i + 1
		}
	})
	f.requests(t, s)
	if got, err := c.FindDndTarget(10, 10, &as); err != nil || got.Window != 0 {
		t.Errorf("deep tree: %+v %v", got, err)
	}
	n := 0
	for _, r := range f.requests(t, s) {
		if r[0] == opTranslateCoordinates {
			n++
		}
	}
	if n != maxDndDepth {
		t.Errorf("%d TranslateCoordinates for a deep tree, want %d", n, maxDndDepth)
	}
}

// TestDndTypeListAndNames reads a long XdndTypeList (only MaxDndTypes
// are asked for) and atom names through a fake server.
func TestDndTypeListAndNames(t *testing.T) {
	f, s := newSelServer(t)
	c := s.c
	as, _ := c.InternDndAtoms()
	const src = 0x600001
	var v []byte
	for i := range 1000 {
		v = le.AppendUint32(v, uint32(i+1))
	}
	f.set(func() { f.props[[2]uint32{src, as.TypeList}] = Property{Type: AtomAtom, Format: 32, Value: v} })
	types, err := c.DndTypeList(src, &as)
	if err != nil || len(types) != MaxDndTypes || types[0] != 1 {
		t.Fatalf("%d types, %v", len(types), err)
	}
	uri := f.A("text/uri-list")
	if n, err := c.GetAtomName(uri); err != nil || n != "text/uri-list" {
		t.Errorf("GetAtomName = %q %v", n, err)
	}
}

// TestSelectionOffer serves an offered selection (XdndSelection) by
// target, TARGETS and TIMESTAMP included, incrementally when large, and
// stops on Withdraw and on SelectionClear.
func TestSelectionOffer(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	xsel, uri, png, utf := f.A("XdndSelection"), f.A("text/uri-list"), f.A("image/png"), f.A("UTF8_STRING")
	big := bytes.Repeat([]byte("p"), 2500)
	if err := s.Offer(f.A("CLIPBOARD"), 100, nil); err == nil {
		t.Error("Offer of CLIPBOARD")
	}
	if err := s.Offer(xsel, 100, map[uint32][]byte{uri: []byte("file:///a\r\n"), png: big}); err != nil {
		t.Fatal(err)
	}
	f.requests(t, s)
	const requestor, prop = 0x600001, 0x77
	ask := func(target, time uint32) (notify, changed []byte) {
		t.Helper()
		s.Handle(event(EvSelectionRequest, 0, time, s.win, requestor, xsel, target, prop))
		for _, r := range f.requests(t, s) {
			switch r[0] {
			case opChangeProperty:
				changed = r
			case opSendEvent:
				notify = r[12:]
			}
		}
		if notify == nil {
			t.Fatal("no SelectionNotify")
		}
		return notify, changed
	}
	n, ch := ask(uri, 200)
	if le.Uint32(n[20:]) != prop || le.Uint32(ch[12:]) != uri || string(ch[24:24+int(le.Uint32(ch[20:]))]) != "file:///a\r\n" {
		t.Errorf("uri-list: notify % x change % x", n, ch)
	}
	_, ch = ask(f.A("TARGETS"), 0)
	var got []uint32
	for i := 0; i < int(le.Uint32(ch[20:])); i++ {
		got = append(got, le.Uint32(ch[24+4*i:]))
	}
	if !slices.Contains(got, uri) || !slices.Contains(got, png) || !slices.Contains(got, f.A("TIMESTAMP")) || slices.Contains(got, utf) {
		t.Errorf("TARGETS = %v", got)
	}
	if _, ch = ask(f.A("TIMESTAMP"), 0); le.Uint32(ch[24:]) != 100 {
		t.Errorf("TIMESTAMP % x", ch)
	}
	if _, ch = ask(png, 0); le.Uint32(ch[12:]) != f.A("INCR") {
		t.Errorf("large data not INCR: % x", ch[:24])
	}
	for _, c := range []struct {
		what         string
		target, time uint32
	}{{"a target not offered", utf, 0}, {"a request from before the offer", uri, 99}} {
		if n, ch := ask(c.target, c.time); le.Uint32(n[20:]) != 0 || ch != nil {
			t.Errorf("%s served", c.what)
		}
	}
	// The clipboard is not the offered selection.
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, f.A("CLIPBOARD"), uri, prop))
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeProperty && le.Uint32(r[8:]) == prop && le.Uint32(r[12:]) == uri {
			t.Error("CLIPBOARD served the offered data")
		}
	}
	s.Withdraw()
	if n, _ := ask(uri, 0); le.Uint32(n[20:]) != 0 {
		t.Error("served after Withdraw")
	}
	s.Offer(xsel, 300, map[uint32][]byte{uri: []byte("x")})
	s.Handle(event(EvSelectionClear, 0, 299, s.win, xsel)) // stale
	if n, _ := ask(uri, 0); le.Uint32(n[20:]) != prop {
		t.Error("a stale SelectionClear ended the offer")
	}
	s.Handle(event(EvSelectionClear, 0, 301, s.win, xsel))
	if n, _ := ask(uri, 0); le.Uint32(n[20:]) != 0 {
		t.Error("served after SelectionClear")
	}
}

// TestSelectionConvertAt asks with the time given, as XDND asks with the
// drop's time, and reads the data whatever its type.
func TestSelectionConvertAt(t *testing.T) {
	f, s := newSelServer(t)
	xsel, png := f.A("XdndSelection"), f.A("image/png")
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: target, Format: 8, Value: []byte{0x89, 'P', 'N', 'G'}}
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, prop))
	})
	typ, data, err := s.ConvertAt(xsel, png, 4242)
	if err != nil || typ != png || !bytes.Equal(data, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("ConvertAt = %d %q %v", typ, data, err)
	}
	var tm uint32
	f.set(func() { tm = f.convTime })
	if tm != 4242 {
		t.Errorf("asked at %d, want 4242", tm)
	}
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, 0))
	})
	if _, _, err := s.ConvertAt(xsel, png, 1); !errors.Is(err, ErrNoSelection) {
		t.Errorf("refused: %v", err)
	}
}

func TestDecodeKeymap(t *testing.T) {
	ev := make([]byte, 32)
	ev[0] = EvKeymapNotify
	ev[9/8] |= 1 << (9 % 8) // key code 9
	ev[255/8] |= 1 << (255 % 8)
	var want [32]byte
	want[1], want[31] = 0x02, 0x80
	if keys := DecodeKeymap(ev); keys != want {
		t.Errorf("keys % x, want % x", keys, want)
	}
}

func TestGetKeyboardControl(t *testing.T) {
	for _, global := range []bool{true, false} {
		c := fakeServer(t, func(req []byte, seq uint16, w io.Writer) {
			if req[0] != opGetKeyboardControl {
				return
			}
			r := make([]byte, 52)
			r[0] = 1
			if global {
				r[1] = 1
			}
			le.PutUint16(r[2:], seq)
			le.PutUint32(r[4:], 5)
			r[20+9/8] |= 1 << (9 % 8) // key code 9 repeats
			w.Write(r)
		})
		k, err := c.GetKeyboardControl()
		if err != nil {
			t.Fatal(err)
		}
		if k.GlobalAutoRepeat != global || k.Repeats(9) != global || k.Repeats(10) {
			t.Errorf("global %v: %+v, Repeats(9) %v, Repeats(10) %v", global, k, k.Repeats(9), k.Repeats(10))
		}
	}
}
