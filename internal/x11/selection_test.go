package x11

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// selServer is a fake X server that knows enough of atoms, properties
// and selections to play another client owning a selection.
type selServer struct {
	mu     sync.Mutex
	atoms  map[string]uint32
	props  map[[2]uint32]Property
	owner  map[uint32]uint32
	reqs   [][]byte // requests received, for the test to inspect
	time   uint32
	answer func(s *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32)
	// chunks are served one by one after INCR, on each delete of prop.
	incrProp uint32
	chunks   [][]byte
	incrType uint32
	// ghost: on each delete of this property the owner announces a new
	// value that is gone again by the time it is read.
	ghost uint32
	// trickle: on each delete of this property the owner writes one more
	// byte after trickleDelay.
	trickle      uint32
	trickleDelay time.Duration
	convTime     uint32 // the time of the last ConvertSelection
	// children maps a window to its child under any point, for
	// TranslateCoordinates (xdnd_test.go).
	children map[uint32]uint32
}

func (f *selServer) atom(name string) uint32 {
	if a, ok := f.atoms[name]; ok {
		return a
	}
	a := uint32(100 + len(f.atoms))
	f.atoms[name] = a
	return a
}

// A interns name from the test's goroutine.
func (f *selServer) A(name string) uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.atom(name)
}

func (f *selServer) setAnswer(a func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32)) {
	f.set(func() { f.answer = a })
}

// set changes the fake's state from the test's goroutine.
func (f *selServer) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

func event(code byte, seq uint16, words ...uint32) []byte {
	ev := make([]byte, 32)
	ev[0] = code
	le.PutUint16(ev[2:], seq)
	for i, w := range words {
		le.PutUint32(ev[4+4*i:], w)
	}
	return ev
}

func propertyNotify(seq uint16, win, atom, t uint32, deleted bool) []byte {
	ev := event(EvPropertyNotify, seq, win, atom, t)
	if deleted {
		ev[16] = 1
	}
	return ev
}

func (f *selServer) serve(req []byte, seq uint16, w io.Writer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, append([]byte(nil), req...))
	r := make([]byte, 32)
	r[0] = 1
	le.PutUint16(r[2:], seq)
	switch req[0] {
	case opInternAtom:
		n := int(le.Uint16(req[4:]))
		le.PutUint32(r[8:], f.atom(string(req[8:8+n])))
		w.Write(r)
	case opGetInputFocus:
		w.Write(r)
	case opGetAtomName:
		a := le.Uint32(req[4:])
		for name, x := range f.atoms {
			if x == a {
				le.PutUint16(r[8:], uint16(len(name)))
				le.PutUint32(r[4:], uint32((len(name)+3)/4))
				r = append(r, name...)
				r = append(r, make([]byte, pad4(len(name)))...)
				break
			}
		}
		w.Write(r)
	case opTranslateCoordinates:
		r[1] = 1 // same screen
		le.PutUint32(r[8:], f.children[le.Uint32(req[8:])])
		w.Write(r)
	case opChangeProperty:
		win, prop, typ, format := le.Uint32(req[4:]), le.Uint32(req[8:]), le.Uint32(req[12:]), req[16]
		n := int(le.Uint32(req[20:])) * int(format/8)
		k := [2]uint32{win, prop}
		p := Property{Type: typ, Format: format, Value: append([]byte(nil), req[24:24+n]...)}
		if req[1] == 2 { // Append
			old := f.props[k]
			p.Value = append(old.Value, p.Value...)
		}
		f.props[k] = p
		f.time += 10
		w.Write(propertyNotify(seq, win, prop, f.time, false))
	case opDeleteProperty:
		win, prop := le.Uint32(req[4:]), le.Uint32(req[8:])
		delete(f.props, [2]uint32{win, prop})
		w.Write(propertyNotify(seq, win, prop, f.time, true))
		if f.incrProp == prop && len(f.chunks) > 0 {
			// The owner writes the next chunk.
			f.props[[2]uint32{win, prop}] = Property{Type: f.incrType, Format: 8, Value: f.chunks[0]}
			f.chunks = f.chunks[1:]
			w.Write(propertyNotify(seq, win, prop, f.time, false))
		}
		if f.ghost == prop {
			w.Write(propertyNotify(seq, win, prop, f.time, false))
		}
		if f.trickle == prop {
			time.Sleep(f.trickleDelay)
			f.props[[2]uint32{win, prop}] = Property{Type: f.atom("UTF8_STRING"), Format: 8, Value: []byte("x")}
			w.Write(propertyNotify(seq, win, prop, f.time, false))
		}
	case opGetProperty:
		win, prop, off, n := le.Uint32(req[4:]), le.Uint32(req[8:]), int(le.Uint32(req[16:]))*4, int(le.Uint32(req[20:]))*4
		p, ok := f.props[[2]uint32{win, prop}]
		if !ok {
			w.Write(r)
			return
		}
		v := p.Value[min(off, len(p.Value)):]
		after := 0
		if len(v) > n {
			after = len(v) - n
			v = v[:n]
		}
		r[1] = p.Format
		le.PutUint32(r[4:], uint32((len(v)+3)/4))
		le.PutUint32(r[8:], p.Type)
		le.PutUint32(r[12:], uint32(after))
		le.PutUint32(r[16:], uint32(len(v)/int(p.Format/8)))
		out := append(r, v...)
		out = append(out, make([]byte, pad4(len(v)))...)
		w.Write(out)
	case opSetSelectionOwner:
		f.owner[le.Uint32(req[8:])] = le.Uint32(req[4:])
	case opGetSelectionOwner:
		le.PutUint32(r[8:], f.owner[le.Uint32(req[4:])])
		w.Write(r)
	case opConvertSelection:
		requestor, sel, target, prop := le.Uint32(req[4:]), le.Uint32(req[8:]), le.Uint32(req[12:]), le.Uint32(req[16:])
		f.convTime = le.Uint32(req[20:])
		if f.answer != nil {
			f.answer(f, w, seq, requestor, sel, target, prop)
		}
	}
}

func newSelServer(t *testing.T) (*selServer, *Selections) {
	f := &selServer{atoms: map[string]uint32{"PRIMARY": AtomPrimary, "ATOM": AtomAtom, "INTEGER": AtomInteger, "STRING": AtomString}, props: map[[2]uint32]Property{}, owner: map[uint32]uint32{}}
	c := fakeServer(t, f.serve)
	s, err := NewSelections(c)
	if err != nil {
		t.Fatal(err)
	}
	s.Timeout = 300 * time.Millisecond
	return f, s
}

// requests returns the requests received since the last call, after a
// round trip.
func (f *selServer) requests(t *testing.T, s *Selections) [][]byte {
	t.Helper()
	if err := s.c.Sync(); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	rs := f.reqs
	f.reqs = nil
	return rs
}

func TestSelectionSetAndServe(t *testing.T) {
	f, s := newSelServer(t)
	text := "héllo ☃"
	if err := s.Set(false, text); err != nil {
		t.Fatal(err)
	}
	clip := f.A("CLIPBOARD")
	var owner uint32
	f.set(func() { owner = f.owner[clip] })
	if owner != s.win {
		t.Fatalf("owner %#x, want %#x", owner, s.win)
	}
	if got, ok := s.Owned(false); !ok || got != text {
		t.Fatalf("Owned = %q %v", got, ok)
	}
	if _, ok := s.Owned(true); ok {
		t.Fatal("primary owned too")
	}
	if got, err := s.Get(false); err != nil || got != text {
		t.Fatalf("Get own clipboard = %q %v", got, err)
	}
	f.requests(t, s)

	const requestor, prop = 0x600001, 0x77
	for _, c := range []struct {
		target   string
		typ      string
		format   uint8
		want     []byte
		refused  bool
		selector string
	}{
		{target: "UTF8_STRING", typ: "UTF8_STRING", format: 8, want: []byte(text)},
		{target: "TEXT", typ: "UTF8_STRING", format: 8, want: []byte(text)},
		{target: "text/plain;charset=utf-8", typ: "text/plain;charset=utf-8", format: 8, want: []byte(text)},
		{target: "STRING", typ: "STRING", format: 8, want: []byte("h\xe9llo ?")},
		{target: "COMPOUND_TEXT", refused: true},
		{target: "UTF8_STRING", selector: "PRIMARY", refused: true}, // not owned
	} {
		sel := clip
		if c.selector == "PRIMARY" {
			sel = AtomPrimary
		}
		target := f.A(c.target)
		ev := event(EvSelectionRequest, 0, 1000, s.win, requestor, sel, target, prop)
		if !s.Handle(ev) {
			t.Fatal("SelectionRequest not handled")
		}
		var changed, notify []byte
		for _, r := range f.requests(t, s) {
			switch r[0] {
			case opChangeProperty:
				changed = r
			case opSendEvent:
				notify = r[12:]
			}
		}
		if notify == nil || notify[0] != EvSelectionNotify || le.Uint32(notify[8:]) != requestor || le.Uint32(notify[16:]) != target {
			t.Fatalf("%s: notify % x", c.target, notify)
		}
		gotProp := le.Uint32(notify[20:])
		if c.refused {
			if gotProp != 0 || changed != nil {
				t.Errorf("%s on %s: not refused", c.target, c.selector)
			}
			continue
		}
		if gotProp != prop || changed == nil {
			t.Fatalf("%s: property %d, change %v", c.target, gotProp, changed != nil)
		}
		n := int(le.Uint32(changed[20:]))
		if le.Uint32(changed[4:]) != requestor || le.Uint32(changed[12:]) != f.A(c.typ) || changed[16] != c.format ||
			!bytes.Equal(changed[24:24+n], c.want) {
			t.Errorf("%s: stored type %d format %d data %q", c.target, le.Uint32(changed[12:]), changed[16], changed[24:24+n])
		}
	}

	// TARGETS lists what can be asked for.
	s.Handle(event(EvSelectionRequest, 0, 1000, s.win, requestor, clip, f.A("TARGETS"), prop))
	var targets []string
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeProperty && le.Uint32(r[12:]) == AtomAtom {
			n := int(le.Uint32(r[20:]))
			for i := 0; i < n; i++ {
				a := le.Uint32(r[24+4*i:])
				f.set(func() {
					for name, x := range f.atoms {
						if x == a {
							targets = append(targets, name)
						}
					}
				})
			}
		}
	}
	if got := strings.Join(targets, " "); !strings.Contains(got, "UTF8_STRING") || !strings.Contains(got, "STRING") || !strings.Contains(got, "TARGETS") {
		t.Errorf("TARGETS = %s", got)
	}

	// A request from before we took the selection is refused.
	s.own[0].time = 5000
	s.Handle(event(EvSelectionRequest, 0, 4000, s.win, requestor, clip, f.A("UTF8_STRING"), prop))
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeProperty {
			t.Error("stale request served")
		}
	}
	// A stale SelectionClear leaves the selection; a current one takes it.
	s.Handle(event(EvSelectionClear, 0, 4999, s.win, clip))
	if _, ok := s.Owned(false); !ok {
		t.Fatal("stale SelectionClear dropped the clipboard")
	}
	s.Handle(event(EvSelectionClear, 0, 5001, s.win, clip))
	if _, ok := s.Owned(false); ok {
		t.Fatal("SelectionClear kept the clipboard")
	}
}

// TestSelectionIncrOut sends text larger than a chunk incrementally.
func TestSelectionIncrOut(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	text := strings.Repeat("0123456789", 250) // 2500 bytes: chunks 1000, 1000, 500, then 0
	if err := s.Set(false, text); err != nil {
		t.Fatal(err)
	}
	f.requests(t, s)
	const requestor, prop = 0x600001, 0x77
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	var sawSelect, sawIncr, sawNotify bool
	for _, r := range f.requests(t, s) {
		switch r[0] {
		case opChangeWindowAttributes:
			sawSelect = le.Uint32(r[4:]) == requestor && le.Uint32(r[12:]) == PropertyChangeMask
		case opChangeProperty:
			sawIncr = le.Uint32(r[12:]) == f.A("INCR") && le.Uint32(r[24:]) == 2500
		case opSendEvent:
			sawNotify = le.Uint32(r[12+20:]) == prop
		}
	}
	if !sawSelect || !sawIncr || !sawNotify {
		t.Fatalf("INCR start: select %v incr %v notify %v", sawSelect, sawIncr, sawNotify)
	}
	// Our own NewValue notifications for the requestor's property are
	// taken, as is anything about it while the transfer runs.
	if !s.Handle(propertyNotify(0, requestor, prop, 0, false)) {
		t.Error("NewValue on the transfer not taken")
	}
	if s.Handle(propertyNotify(0, requestor, prop+1, 0, true)) {
		t.Error("other property taken")
	}
	var got []byte
	for _, want := range []int{1000, 1000, 500, 0} {
		if !s.Handle(propertyNotify(0, requestor, prop, 0, true)) {
			t.Fatal("delete not handled")
		}
		var chunk []byte
		for _, r := range f.requests(t, s) {
			if r[0] == opChangeProperty {
				n := int(le.Uint32(r[20:]))
				if le.Uint32(r[12:]) != utf {
					t.Fatalf("chunk type %d", le.Uint32(r[12:]))
				}
				chunk = r[24 : 24+n]
			}
		}
		if len(chunk) != want {
			t.Fatalf("chunk of %d bytes, want %d", len(chunk), want)
		}
		got = append(got, chunk...)
	}
	if string(got) != text {
		t.Fatal("chunks do not add up to the text")
	}
	if len(s.out) != 0 {
		t.Fatal("transfer still open")
	}
	// The transfer is over: later deletes are not ours.
	if s.Handle(propertyNotify(0, requestor, prop, 0, true)) {
		t.Error("delete after the end taken")
	}

	// A requestor that stops reading is dropped after the stall time.
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	if len(s.out) != 1 {
		t.Fatal("second transfer not started")
	}
	if n := s.Expire(time.Now()); n != 1 {
		t.Fatal("fresh transfer expired")
	}
	if n := s.Expire(time.Now().Add(10 * s.Timeout)); n != 0 {
		t.Fatal("stalled transfer kept")
	}
}

// answerWith makes the fake owner store data as typ, or refuse when typ
// is 0, for the targets in accept.
func answerWith(accept map[string]bool, typ string, data []byte) func(*selServer, io.Writer, uint16, uint32, uint32, uint32, uint32) {
	return func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		ok := false
		for name := range accept {
			if f.atom(name) == target {
				ok = true
			}
		}
		if !ok {
			w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, 0))
			return
		}
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom(typ), Format: 8, Value: data}
		w.Write(propertyNotify(seq, requestor, prop, 0, false))
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, prop))
	}
}

func TestSelectionGet(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 }) // another client

	f.set(func() { f.answer = answerWith(map[string]bool{"UTF8_STRING": true}, "UTF8_STRING", []byte("grüße")) })
	if got, err := s.Get(false); err != nil || got != "grüße" {
		t.Fatalf("UTF8_STRING: %q %v", got, err)
	}
	// An owner that only knows STRING gets asked for it next.
	f.set(func() { f.answer = answerWith(map[string]bool{"STRING": true}, "STRING", []byte("gr\xfc\xdfe")) })
	if got, err := s.Get(true); err != nil || got != "grüße" {
		t.Fatalf("STRING fallback: %q %v", got, err)
	}
	// No owner, or no text.
	f.set(func() { f.answer = answerWith(nil, "", nil) })
	if _, err := s.Get(false); !errors.Is(err, ErrNoSelection) {
		t.Fatalf("refused: %v", err)
	}
	// An owner that never answers.
	f.set(func() { f.answer = nil })
	start := time.Now()
	if _, err := s.Get(false); !errors.Is(err, ErrTimeout) {
		t.Fatalf("silent owner: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("timeout took %v", d)
	}
	// Events that came meanwhile stay queued for the app.
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		w.Write(event(EvExpose, seq, 0x400009))
		answerWith(map[string]bool{"UTF8_STRING": true}, "UTF8_STRING", []byte("x"))(f, w, seq, requestor, sel, target, prop)
	})
	s.c.Events()
	if got, err := s.Get(false); err != nil || got != "x" {
		t.Fatalf("Get = %q %v", got, err)
	}
	found := false
	for _, ev := range s.c.Events() {
		if Code(ev) == EvExpose {
			found = true
		}
	}
	if !found {
		t.Error("Expose during Get was lost")
	}
}

func TestSelectionIncrIn(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	want := strings.Repeat("abcdefghij", 1000)
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: le.AppendUint32(nil, uint32(len(want)))}
		f.incrProp, f.incrType = prop, f.atom("UTF8_STRING")
		f.chunks = [][]byte{[]byte(want[:4000]), []byte(want[4000:8000]), []byte(want[8000:]), nil}
		w.Write(propertyNotify(seq, requestor, prop, 0, false)) // the INCR value: must not be taken for a chunk
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, prop))
	})
	got, err := s.Get(false)
	if err != nil || got != want {
		t.Fatalf("INCR read: %d bytes, %v", len(got), err)
	}
	// An owner that stops halfway times out.
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: le.AppendUint32(nil, 100)}
		f.incrProp, f.incrType = prop, f.atom("UTF8_STRING")
		f.chunks = [][]byte{[]byte("part")}
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, prop))
	})
	if _, err := s.Get(false); !errors.Is(err, ErrTimeout) {
		t.Fatalf("stalled INCR: %v", err)
	}
}

// TestSelectionIncrQueue: the deletes of the pieces read do not stay in
// the event queue, where each later piece would look at all of them again.
func TestSelectionIncrQueue(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: le.AppendUint32(nil, 200)}
		f.incrProp, f.incrType = prop, f.atom("UTF8_STRING")
		f.chunks = nil
		for range 200 {
			f.chunks = append(f.chunks, []byte("x"))
		}
		f.chunks = append(f.chunks, nil)
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, prop))
	})
	if got, err := s.Get(false); err != nil || got != strings.Repeat("x", 200) {
		t.Fatalf("INCR read: %d bytes, %v", len(got), err)
	}
	if n := len(s.c.events); n > 5 {
		t.Errorf("%d events left in the queue", n)
	}
}

// TestSelectionLargeProperty reads a property longer than one
// GetProperty.
func TestSelectionLargeProperty(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	want := strings.Repeat("z", 5<<20+3)
	f.set(func() { f.answer = answerWith(map[string]bool{"UTF8_STRING": true}, "UTF8_STRING", []byte(want)) })
	if got, err := s.Get(false); err != nil || got != want {
		t.Fatalf("large read: %d bytes, %v", len(got), err)
	}
}

// TestSelectionRefusesOwnWindows: another client may name any window as
// the requestor. Serving one of ours would set, and later clear, our
// event mask on it, cutting the window off from input.
func TestSelectionRefusesOwnWindows(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("x", 2500)); err != nil {
		t.Fatal(err)
	}
	f.requests(t, s)
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	const prop = 0x77
	own := s.c.Setup.ResourceIDBase | 5 // a top-level of this client
	for _, text := range []string{strings.Repeat("x", 2500), "short"} {
		s.own[0].text = text
		s.Handle(event(EvSelectionRequest, 0, 0, s.win, own, clip, utf, prop))
		var notified bool
		for _, r := range f.requests(t, s) {
			switch r[0] {
			case opChangeWindowAttributes, opChangeProperty:
				t.Errorf("%d bytes: request %d on our own window %#x", len(text), r[0], le.Uint32(r[4:]))
			case opSendEvent:
				notified = true
				if p := le.Uint32(r[12+20:]); p != 0 {
					t.Errorf("%d bytes: notify property %d, want None", len(text), p)
				}
			}
		}
		if !notified {
			t.Errorf("%d bytes: no SelectionNotify", len(text))
		}
	}
	if len(s.out) != 0 {
		t.Fatal("transfer started to our own window")
	}
	// Our selection window is the one exception: our own reader uses it.
	s.own[0].text = strings.Repeat("x", 2500)
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, s.win, clip, utf, prop))
	if len(s.out) != 1 {
		t.Fatal("request on the selection window refused")
	}
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeWindowAttributes {
			t.Error("event mask of the selection window changed")
		}
	}
}

// TestSelectionIncrRetry: a requestor that gave up on an INCR transfer
// and asks again with the same window and property gets a fresh one.
func TestSelectionIncrRetry(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("y", 2500)); err != nil {
		t.Fatal(err)
	}
	const requestor, prop = 0x600001, 0x77
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	s.Handle(propertyNotify(0, requestor, prop, 0, true)) // first chunk sent
	f.requests(t, s)
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	var incr bool
	var notify uint32
	for _, r := range f.requests(t, s) {
		switch r[0] {
		case opChangeProperty:
			incr = le.Uint32(r[12:]) == f.A("INCR")
		case opSendEvent:
			notify = le.Uint32(r[12+20:])
		}
	}
	if !incr || notify != prop {
		t.Fatalf("retry: INCR %v, notify property %d", incr, notify)
	}
	if len(s.out) != 1 || s.out[0].off != 0 {
		t.Fatalf("retry: %d transfers, the new one at %d", len(s.out), s.out[0].off)
	}
}

// TestSelectionIncrAbandonedSmall: a small request (TARGETS) on the
// window and property of an abandoned INCR transfer ends that transfer,
// so deleting the TARGETS answer gets no stale chunk written onto it.
func TestSelectionIncrAbandonedSmall(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("y", 2500)); err != nil {
		t.Fatal(err)
	}
	const requestor, prop = 0x600001, 0x77
	clip, utf, targets := f.A("CLIPBOARD"), f.A("UTF8_STRING"), f.A("TARGETS")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	s.Handle(propertyNotify(0, requestor, prop, 0, true)) // first chunk sent, then abandoned
	f.requests(t, s)
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, targets, prop))
	var answer uint32
	var unselected bool
	for _, r := range f.requests(t, s) {
		switch r[0] {
		case opChangeProperty:
			answer = le.Uint32(r[12:])
		case opChangeWindowAttributes:
			unselected = le.Uint32(r[4:]) == requestor && le.Uint32(r[12:]) == 0
		}
	}
	if answer != AtomAtom {
		t.Fatalf("TARGETS answered with type %d", answer)
	}
	if len(s.out) != 0 || !unselected {
		t.Errorf("old transfer still open: %d transfers, events unselected %v", len(s.out), unselected)
	}
	// The requestor reads and deletes the TARGETS answer.
	if s.Handle(propertyNotify(0, requestor, prop, 0, true)) {
		t.Error("delete of the TARGETS answer taken as a transfer step")
	}
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeProperty {
			t.Fatalf("stale chunk of %d bytes written", le.Uint32(r[20:]))
		}
	}
}

// TestSelectionIncrGhost: an owner that announces a new value after every
// delete but leaves none must not keep Get waiting.
func TestSelectionIncrGhost(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: []byte{0, 0, 1, 0}}
		f.ghost = prop
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, prop))
	})
	incrBounded(t, s, 2*s.Timeout+time.Second)
}

// TestSelectionIncrTrickle: an owner sending one byte per step, each in
// time, is cut off at Limit.
func TestSelectionIncrTrickle(t *testing.T) {
	f, s := newSelServer(t)
	s.Limit = 3 * s.Timeout
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: []byte{0, 0, 1, 0}}
		f.trickle = prop
		f.trickleDelay = s.Timeout / 3
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, prop))
	})
	incrBounded(t, s, s.Timeout+s.Limit+time.Second)
}

func incrBounded(t *testing.T, s *Selections, bound time.Duration) {
	t.Helper()
	done := make(chan error, 1)
	start := time.Now()
	go func() { _, err := s.Get(false); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, ErrTimeout) {
			t.Errorf("Get: %v, want ErrTimeout", err)
		}
		if d := time.Since(start); d > bound {
			t.Errorf("Get took %v, bound %v", d, bound)
		}
	case <-time.After(20 * s.Timeout):
		t.Fatalf("Get still blocked after %v", time.Since(start))
	}
}

// TestSelectionNotifyMatch: only the answer to this request is taken; a
// late answer to an earlier one, or one naming another target or
// property, is left alone.
func TestSelectionNotifyMatch(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		if f.convTime == 0 {
			return // the request must carry a real time
		}
		other := f.atom("OTHER")
		f.props[[2]uint32{requestor, other}] = Property{Type: f.atom("UTF8_STRING"), Format: 8, Value: []byte("stale")}
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("UTF8_STRING"), Format: 8, Value: []byte("fresh")}
		w.Write(event(EvSelectionNotify, seq, f.convTime-1, requestor, sel, target, prop)) // an earlier request's
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, f.atom("STRING"), prop))
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, other))
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, prop))
	})
	if got, err := s.Get(false); err != nil || got != "fresh" {
		t.Fatalf("Get = %q %v", got, err)
	}

	// An owner that answers with CurrentTime (0), against the ICCCM, is
	// still heard; the answer must match on target and property.
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("UTF8_STRING"), Format: 8, Value: []byte("time 0")}
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, f.atom("STRING"), prop))
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, f.atom("OTHER")))
		w.Write(event(EvSelectionNotify, seq, 0, requestor, sel, target, prop))
	})
	if got, err := s.Get(false); err != nil || got != "time 0" {
		t.Fatalf("Get with a time-0 answer = %q %v", got, err)
	}
}

func TestSelectionInvalidUTF8(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.set(func() { f.answer = answerWith(map[string]bool{"UTF8_STRING": true}, "UTF8_STRING", []byte("a\xffb")) })
	if got, err := s.Get(false); err != nil || got != "a\uFFFDb" {
		t.Fatalf("Get = %q %v", got, err)
	}
}

// masks returns the event masks set by ChangeWindowAttributes requests
// in rs, as window, mask pairs.
func masks(rs [][]byte) [][2]uint32 {
	var out [][2]uint32
	for _, r := range rs {
		if r[0] == opChangeWindowAttributes && le.Uint32(r[8:])&CWEventMask != 0 {
			out = append(out, [2]uint32{le.Uint32(r[4:]), le.Uint32(r[12:])})
		}
	}
	return out
}

// TestSelectionRefusesRoot: a request naming a root window as requestor
// is refused, so the mask the backend set there for Xft.dpi stays (#69).
func TestSelectionRefusesRoot(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	root := s.c.Screen().Root
	s.Watch(root, PropertyChangeMask)
	clip, utf, targets := f.A("CLIPBOARD"), f.A("UTF8_STRING"), f.A("TARGETS")
	const prop = 0x77
	for _, text := range []string{strings.Repeat("x", 2500), "short"} {
		if err := s.Set(false, text); err != nil {
			t.Fatal(err)
		}
		f.requests(t, s)
		for _, target := range []uint32{utf, targets} {
			s.Handle(event(EvSelectionRequest, 0, 0, s.win, root, clip, target, prop))
			s.Handle(propertyNotify(0, root, prop, 0, true))
		}
		for _, r := range f.requests(t, s) {
			switch r[0] {
			case opChangeWindowAttributes, opChangeProperty:
				t.Errorf("%d bytes: request %d on the root window", len(text), r[0])
			case opSendEvent:
				if p := le.Uint32(r[12+20:]); p != 0 {
					t.Errorf("%d bytes: notify property %d, want None", len(text), p)
				}
			}
		}
		if len(s.out) != 0 {
			t.Fatalf("%d bytes: transfer started to the root window", len(text))
		}
	}
}

// TestSelectionWatchedMask: a transfer to a window whose mask the rest
// of the client relies on never sets that mask to 0. With
// PropertyChangeMask already in it the mask is not touched; without, it
// gains PropertyChangeMask and gets its own mask back at the end.
func TestSelectionWatchedMask(t *testing.T) {
	const prop = 0x77
	for _, tc := range []struct {
		name       string
		mask       uint32
		start, end [][2]uint32
	}{
		{"property change", PropertyChangeMask | StructureNotifyMask, nil, nil},
		{"other events", StructureNotifyMask, [][2]uint32{{0x600001, StructureNotifyMask | PropertyChangeMask}}, [][2]uint32{{0x600001, StructureNotifyMask}}},
		{"not watched", 0, [][2]uint32{{0x600001, PropertyChangeMask}}, [][2]uint32{{0x600001, 0}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := newSelServer(t)
			s.Chunk = 1000
			const win = 0x600001
			if tc.mask != 0 {
				s.Watch(win, tc.mask)
			}
			if err := s.Set(false, strings.Repeat("x", 2500)); err != nil {
				t.Fatal(err)
			}
			f.requests(t, s)
			clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
			s.Handle(event(EvSelectionRequest, 0, 0, s.win, win, clip, utf, prop))
			if got := masks(f.requests(t, s)); !slices.Equal(got, tc.start) {
				t.Errorf("start: masks %x, want %x", got, tc.start)
			}
			for range 4 { // three chunks and the empty end
				s.Handle(propertyNotify(0, win, prop, 0, true))
			}
			if len(s.out) != 0 {
				t.Fatal("transfer still running")
			}
			if got := masks(f.requests(t, s)); !slices.Equal(got, tc.end) {
				t.Errorf("end: masks %x, want %x", got, tc.end)
			}
		})
	}
}

// TestSelectionRefusedEndsTransfer: a refused request (unsupported
// target) on the window and property of a running transfer ends it, so
// a later delete there gets no stale chunk (#69 N2).
func TestSelectionRefusedEndsTransfer(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("y", 2500)); err != nil {
		t.Fatal(err)
	}
	const requestor, prop = 0x600001, 0x77
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, prop))
	s.Handle(propertyNotify(0, requestor, prop, 0, true)) // first chunk sent
	f.requests(t, s)
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, f.A("image/png"), prop))
	if len(s.out) != 0 {
		t.Fatalf("%d transfers after the refused request", len(s.out))
	}
	if got := masks(f.requests(t, s)); !slices.Equal(got, [][2]uint32{{requestor, 0}}) {
		t.Errorf("masks %x, want the requestor's cleared", got)
	}
	if s.Handle(propertyNotify(0, requestor, prop, 0, true)) {
		t.Error("delete taken as a transfer step")
	}
	for _, r := range f.requests(t, s) {
		if r[0] == opChangeProperty {
			t.Fatalf("stale chunk of %d bytes written", le.Uint32(r[20:]))
		}
	}
}

// TestSelectionOutgoingCap: at most maxOutgoing INCR transfers run at
// once; a new one ends the one that has gone longest without progress
// (#69 N3).
func TestSelectionOutgoingCap(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("y", 2500)); err != nil {
		t.Fatal(err)
	}
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	const requestor = 0x600001
	for i := range maxOutgoing {
		s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, uint32(0x100+i)))
	}
	// Every transfer but the first makes progress, so the first is the
	// most stalled.
	for i := 1; i < maxOutgoing; i++ {
		s.Handle(propertyNotify(0, requestor, uint32(0x100+i), 0, true))
	}
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, requestor, clip, utf, 0x200))
	if len(s.out) != maxOutgoing {
		t.Fatalf("%d transfers, want %d", len(s.out), maxOutgoing)
	}
	if s.outgoing(requestor, 0x100) != nil {
		t.Error("the most stalled transfer is still running")
	}
	if s.outgoing(requestor, 0x200) == nil {
		t.Error("the new transfer did not start")
	}
	for _, m := range masks(f.requests(t, s)) {
		if m[1] == 0 {
			t.Error("requestor mask cleared while its other transfers run")
		}
	}
}

// TestSelectionCapFairness: a burst of requests from one window ends
// only that window's transfers, never another app's paste that is
// making progress (#69 review 6067 S1). The burst window's mask is set
// once, not once per transfer (N2).
func TestSelectionCapFairness(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	text := strings.Repeat("0123456789", 1000) // ten chunks
	if err := s.Set(false, text); err != nil {
		t.Fatal(err)
	}
	f.requests(t, s)
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	const legit, flood, prop = 0x600001, 0x700001, 0x77
	var got []byte
	step := func() {
		t.Helper()
		if !s.Handle(propertyNotify(0, legit, prop, 0, true)) {
			t.Fatal("the legitimate transfer was ended")
		}
		for _, r := range f.requests(t, s) {
			if r[0] == opChangeProperty && le.Uint32(r[4:]) == legit {
				got = append(got, r[24:24+le.Uint32(r[20:])]...)
			}
		}
	}
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, legit, clip, utf, prop))
	f.requests(t, s) // the INCR marker
	for range 5 {
		step()
	}
	for i := range 2 * maxOutgoing {
		s.Handle(event(EvSelectionRequest, 0, 0, s.win, flood, clip, utf, uint32(0x100+i)))
	}
	if len(s.out) != maxOutgoing {
		t.Fatalf("%d transfers, want %d", len(s.out), maxOutgoing)
	}
	if s.outgoing(flood, 0x100+2*maxOutgoing-1) == nil {
		t.Error("the newest request did not start")
	}
	if got := masks(f.requests(t, s)); !slices.Equal(got, [][2]uint32{{flood, PropertyChangeMask}}) {
		t.Errorf("burst masks %x, want one for the flooding window", got)
	}
	for len(got) < len(text) {
		step()
	}
	step() // the empty end
	if string(got) != text {
		t.Fatalf("pasted %d bytes, want %d", len(got), len(text))
	}
}

// TestSelectionWatchAgain: a Watch call during a transfer with a mask
// that lacks PropertyChangeMask adds it back, and the end of the
// transfer restores the new mask (#69 review 6067 N1).
func TestSelectionWatchAgain(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	const win, prop = 0x600001, 0x77
	s.Watch(win, StructureNotifyMask)
	if err := s.Set(false, strings.Repeat("x", 2500)); err != nil {
		t.Fatal(err)
	}
	clip, utf := f.A("CLIPBOARD"), f.A("UTF8_STRING")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, win, clip, utf, prop))
	f.requests(t, s)
	s.Watch(win, ExposureMask)
	if got, want := masks(f.requests(t, s)), [][2]uint32{{win, ExposureMask | PropertyChangeMask}}; !slices.Equal(got, want) {
		t.Errorf("watch: masks %x, want %x", got, want)
	}
	for range 4 {
		s.Handle(propertyNotify(0, win, prop, 0, true))
	}
	if got, want := masks(f.requests(t, s)), [][2]uint32{{win, ExposureMask}}; !slices.Equal(got, want) {
		t.Errorf("end: masks %x, want %x", got, want)
	}
}

// TestSelectionGetOneDeadline: an owner that answers each step just in
// time (a refusal of UTF8_STRING, then INCR for STRING, then a byte
// per step) is cut off at Limit from the start of Get, not at Timeout
// per target plus Limit from the start of the INCR transfer (#60 item
// 6).
func TestSelectionGetOneDeadline(t *testing.T) {
	f, s := newSelServer(t)
	s.Limit = 2 * s.Timeout
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	delay := s.Timeout * 3 / 4
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		time.Sleep(delay)
		if target != AtomString {
			w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, 0))
			return
		}
		f.props[[2]uint32{requestor, prop}] = Property{Type: f.atom("INCR"), Format: 32, Value: []byte{0, 0, 1, 0}}
		f.trickle = prop
		f.trickleDelay = s.Timeout / 3
		w.Write(event(EvSelectionNotify, seq, f.convTime, requestor, sel, target, prop))
	})
	incrBounded(t, s, s.Limit+s.Timeout/2)
}

// TestSelectionPump: while Get waits for an owner that never answers,
// events other than selection business go to Pump; those it takes leave
// the queue, the others stay for the app, in order.
func TestSelectionPump(t *testing.T) {
	f, s := newSelServer(t)
	f.set(func() { f.owner[f.atom("CLIPBOARD")] = 0x700001 })
	f.setAnswer(func(f *selServer, w io.Writer, seq uint16, requestor, sel, target, prop uint32) {
		w.Write(event(EvKeyPress, seq))
		w.Write(event(EvExpose, seq, 0x400009))
		w.Write(event(EvSelectionClear, seq, 0, 0x123, f.atom("CLIPBOARD"))) // Handle's
		w.Write(event(EvButtonPress, seq))
	})
	var pumped []uint8
	s.Pump = func(ev []byte) bool {
		pumped = append(pumped, Code(ev))
		return Code(ev) == EvExpose
	}
	start := time.Now()
	if _, err := s.Get(false); !errors.Is(err, ErrTimeout) {
		t.Fatalf("Get: %v, want ErrTimeout", err)
	}
	if d := time.Since(start); d > s.Timeout+s.Timeout/2 {
		t.Errorf("Get took %v with Timeout %v", d, s.Timeout)
	}
	if !slices.Contains(pumped, EvExpose) || slices.Contains(pumped, EvSelectionClear) {
		t.Errorf("pumped %v: want the Expose, and not the SelectionClear", pumped)
	}
	var left []uint8
	for _, ev := range s.c.Events() {
		left = append(left, Code(ev))
	}
	if !slices.Equal(left, []uint8{EvKeyPress, EvButtonPress}) {
		t.Errorf("left queued %v, want KeyPress, ButtonPress", left)
	}
}

// TestSelectionSharedText: answers and INCR transfers share the owned
// text's bytes instead of copying it for each request (#60 item 5).
func TestSelectionSharedText(t *testing.T) {
	f, s := newSelServer(t)
	s.Chunk = 1000
	if err := s.Set(false, strings.Repeat("ü", 1500)); err != nil {
		t.Fatal(err)
	}
	clip, utf, mime := f.A("CLIPBOARD"), f.A("UTF8_STRING"), f.A("text/plain;charset=utf-8")
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, 0x600001, clip, utf, 0x77))
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, 0x600002, clip, mime, 0x77))
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, 0x600003, clip, AtomString, 0x77))
	s.Handle(event(EvSelectionRequest, 0, 0, s.win, 0x600004, clip, AtomString, 0x77))
	if len(s.out) != 4 {
		t.Fatalf("%d transfers, want 4", len(s.out))
	}
	own := &s.own[0]
	if &s.out[0].data[0] != &own.data[0] || &s.out[1].data[0] != &own.data[0] {
		t.Error("UTF-8 transfers copied the text")
	}
	if &s.out[2].data[0] != &s.out[3].data[0] || &s.out[2].data[0] != &own.latin1[0] {
		t.Error("STRING transfers did not share one Latin-1 copy")
	}
	if string(s.out[2].data) != strings.Repeat("\xfc", 1500) {
		t.Error("wrong Latin-1 text")
	}
	// A new Set leaves running transfers with the old text.
	if err := s.Set(false, "new"); err != nil {
		t.Fatal(err)
	}
	if string(s.out[0].data) != strings.Repeat("ü", 1500) {
		t.Error("running transfer changed by Set")
	}
	f.requests(t, s)
}
