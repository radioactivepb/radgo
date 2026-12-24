//go:build linux

package window

import (
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/internal/x11/x11test"
)

// Key types of the test map, as xkeyboard-config has them. 0x80 is
// LevelThree (AltGr), 0x10 Num Lock, 8 Alt.
const (
	xkbOne = iota
	xkbAlphabetic
	xkbKeypad
	xkbMixedKeypad
	xkbFour
	xkbCtrlAlt
)

// testXKBMap is a part of fr(oss), with keys for the group rules.
func testXKBMap() *x11.XKBMap {
	// e is an entry: these modifiers choose this level.
	e := func(mods, level uint8) x11.XKBEntry { return x11.XKBEntry{Mods: mods, Level: level} }
	type es = []x11.XKBEntry
	m := &x11.XKBMap{Types: []x11.XKBType{
		xkbOne:        {},
		xkbAlphabetic: {Mods: 3, Entries: es{e(1, 1), e(2, 1)}},
		xkbKeypad:     {Mods: 0x11, Entries: es{e(0x10, 1)}},
		xkbMixedKeypad: {Mods: 0x91, Entries: es{
			e(1, 1), e(0x10, 1), e(0x80, 2), e(0x81, 3), e(0x90, 2), e(0x91, 3)}},
		xkbFour: {Mods: 0x81, Entries: es{e(1, 1), e(0x80, 2), e(0x81, 3)}},
		xkbCtrlAlt: {Mods: 0x8d, Entries: es{
			{Mods: 1, Level: 1, Preserve: 1}, e(0x80, 2), {Mods: 0x81, Level: 3, Preserve: 1}, e(0x0c, 4)}},
	}}
	key := func(kc uint8, info uint8, width int, types []uint8, syms ...uint32) {
		k := x11.XKBKey{GroupInfo: info, Width: width, Syms: syms}
		copy(k.Types[:], types)
		m.Keys[kc] = k
	}
	key(10, 1, 4, []uint8{xkbFour}, '&', '1', 0xfe5a, 0xfe5c)
	key(11, 1, 4, []uint8{xkbFour}, 0xe9, '2', '~', 0xc9) // é
	key(63, 1, 5, []uint8{xkbCtrlAlt}, 0xffaa, 0x10022c5, 0x10000d7, 0xffffff, 0x1008fe21)
	key(79, 1, 4, []uint8{xkbMixedKeypad}, 0xff95, 0xffb7, 0x1002196, 0x10021d6) // KP_Home KP_7
	key(87, 1, 2, []uint8{xkbKeypad}, 0xff9c, 0xffb1)                            // KP_End KP_1
	key(91, 1, 4, []uint8{xkbMixedKeypad}, 0xff9f, '.', ',', 0x100202f)          // KP_Delete .
	// Two levels in the first group and four in the second.
	key(24, 2, 4, []uint8{xkbAlphabetic, xkbFour}, 'q', 'Q', 0, 0, 'a', 'A', 0xe6, 0xc6)
	// Two groups that wrap and clamp, three that redirect to the second.
	key(38, 2, 1, []uint8{xkbOne, xkbOne}, 'w', 'x')
	key(39, 0x40|2, 1, []uint8{xkbOne, xkbOne}, 'w', 'x')
	key(40, 0x80|1<<4|3, 1, []uint8{xkbOne, xkbOne, xkbOne}, 'e', 'r', 't')
	return m
}

const (
	xkbTShift, xkbTLock, xkbTCtrl, xkbTAlt = 1, 2, 4, 8
	xkbTNum, xkbTAltGr                     = 0x10, 0x80
	xkbTG2, xkbTG3, xkbTG4                 = 1 << 13, 2 << 13, 3 << 13
)

func TestX11XKBLookup(t *testing.T) {
	k := testX11Keymap()
	k.xmap = testXKBMap()
	const shift, lock, ctrl, alt, num, altgr = xkbTShift, xkbTLock, xkbTCtrl, xkbTAlt, xkbTNum, xkbTAltGr
	for _, c := range []struct {
		kc    uint8
		state uint16
		want  uint32
	}{
		{79, 0, 0xff95}, {79, shift, 0xffb7}, {79, num, 0xffb7}, {79, num | shift, 0xff95},
		{79, altgr, 0x1002196}, {79, altgr | shift, 0x10021d6},
		{87, shift, 0xff9c}, {87, num, 0xffb1}, {87, num | shift, 0xff9c},
		{91, shift, '.'}, {91, num | shift, 0xff9f},
		{10, lock, '&'}, {11, lock, 0xc9}, {11, lock | shift, '2'}, // Caps Lock the type did not use
		{24, 0, 'q'}, {24, lock, 'Q'}, {24, altgr, 'q'}, {24, xkbTG2, 'a'},
		{24, xkbTG2 | altgr, 0xe6}, {24, xkbTG2 | altgr | shift, 0xc6},
		{24, xkbTG3, 'q'}, {24, xkbTG4, 'a'}, // wraps
		{38, xkbTG3, 'w'}, {38, xkbTG4, 'x'}, // wraps
		{39, xkbTG3, 'x'}, {39, xkbTG4, 'x'}, // clamps
		{40, xkbTG3, 't'}, {40, xkbTG4, 'r'}, // redirects
		{63, ctrl, 0xffaa}, {63, shift, 0x10022c5}, {63, ctrl | alt, 0x1008fe21},
		{200, 0, 0}, {255, shift, 0},
	} {
		if got := k.lookup(c.kc, c.state); got != c.want {
			t.Errorf("lookup(%d, %#x) = %#x, want %#x", c.kc, c.state, got, c.want)
		}
	}
	for _, c := range []struct {
		kc    uint8
		state uint16
		want  uint32
	}{
		{79, num | shift, 0xff95}, {24, shift | lock | altgr, 'q'}, {24, xkbTG2 | altgr, 'a'},
		{40, xkbTG4 | shift, 'r'},
	} {
		if got := k.base(c.kc, c.state); got != c.want {
			t.Errorf("base(%d, %#x) = %#x, want %#x", c.kc, c.state, got, c.want)
		}
	}
	// A type's preserved modifiers are not used up.
	if _, got := k.xkbSym(63, 0, shift); got != 0x8c {
		t.Errorf("consumed with Shift preserved = %#x, want 0x8c", got)
	}
}

func TestX11XKBText(t *testing.T) {
	k := testX11Keymap()
	k.xmap = testXKBMap()
	app := &App{}
	b := &x11Backend{app: app, keys: k}
	ww := &x11Window{w: &Window{app: app}, b: b}
	const shift, ctrl, alt, num, altgr = xkbTShift, xkbTCtrl, xkbTAlt, xkbTNum, xkbTAltGr
	for _, c := range []struct {
		kc    uint8
		state uint16
		key   Key
		text  string
	}{
		// The keypad's digits under every Num Lock and Shift.
		{79, 0, KeyKP7, ""}, {79, shift, KeyKP7, "7"}, {79, num, KeyKP7, "7"}, {79, num | shift, KeyKP7, ""},
		{87, 0, KeyKP1, ""}, {87, shift, KeyKP1, ""}, {87, num, KeyKP1, "1"}, {87, num | shift, KeyKP1, ""},
		// Shortcuts type nothing, also with a type that looks at Ctrl
		// and Alt for the two together.
		{63, 0, KeyKPMultiply, "*"}, {63, ctrl, KeyKPMultiply, ""}, {63, alt, KeyKPMultiply, ""},
		{79, ctrl, KeyKP7, ""}, {79, ctrl | shift, KeyKP7, ""}, {10, altgr | ctrl, KeyUnknown, ""},
		{24, alt, KeyQ, ""},
	} {
		app.queue = nil
		b.keyLocal(ww, c.kc, c.state, true, false)
		b.keyLocal(ww, c.kc, c.state, false, false)
		want := fmt.Sprint(c.key)
		if c.text != "" {
			want += " text " + c.text
		}
		if got := keypadEvents(app.queue); got != want {
			t.Errorf("key %d, state %#x: %q, want %q", c.kc, c.state, got, want)
		}
	}
}

func TestX11XKBKeyLayout(t *testing.T) {
	k := testX11Keymap()
	k.xmap = testXKBMap()
	k.mode = xkbTAltGr // Mode_switch on AltGr's modifier, as most layouts have it
	const shift, alt, num, altgr = xkbTShift, xkbTAlt, xkbTNum, xkbTAltGr
	for _, c := range []struct {
		kc    uint8
		state uint16
		want  KeyLayout
	}{
		{79, 0, KeyLayout{KeyKP7, 0, '7', 0, 0}},
		{79, shift, KeyLayout{KeyKP7, 0, '7', '7', ModShift}},
		{79, num, KeyLayout{KeyKP7, '7', 0, '7', ModNumLock}},
		{24, altgr | xkbTG2, KeyLayout{KeyQ, 'a', 'A', 'æ', 0}},
		{24, alt, KeyLayout{KeyQ, 'q', 'Q', 'q', 0}},
		{11, altgr, KeyLayout{Key2, 'é', '2', '~', 0}},
	} {
		if got := k.layout(c.kc, c.state, true); got != c.want {
			t.Errorf("keycode %d, state %#x: %+v, want %+v", c.kc, c.state, got, c.want)
		}
	}
}

// xkbTestReply is m as the body of XkbGetMap's reply, after its first
// eight bytes.
func xkbTestReply(m *x11.XKBMap) []byte {
	le := binary.LittleEndian
	b := make([]byte, 32)
	le.PutUint16(b[4:], 3) // types and symbols
	b[7], b[8] = uint8(len(m.Types)), uint8(len(m.Types))
	b[9], b[12] = 8, 248
	for _, t := range m.Types {
		b = append(b, t.Mods, t.Mods, 0, 0, 8, uint8(len(t.Entries)), 1, 0)
		for _, e := range t.Entries {
			b = append(b, 1, e.Mods, e.Level, e.Mods, 0, 0, 0, 0)
		}
		for _, e := range t.Entries {
			b = append(b, e.Preserve, e.Preserve, 0, 0)
		}
	}
	for kc := 8; kc < 256; kc++ {
		k := m.Keys[kc]
		b = append(b, k.Types[:]...)
		b = append(b, k.GroupInfo, uint8(k.Width))
		b = le.AppendUint16(b, uint16(len(k.Syms)))
		for _, s := range k.Syms {
			b = le.AppendUint32(b, s)
		}
	}
	return b
}

// The backend reads the XKB map at the start and again when the server
// says the map changed, once for a run of such events, and takes the core
// mapping when the reply is short.
func TestX11FakeXKBMap(t *testing.T) {
	const major, first = 135, 85
	le := binary.LittleEndian
	var mu sync.Mutex
	served := xkbTestReply(testXKBMap())
	maps := 0
	var selected []byte
	_, _, xb := x11Fake(t, x11test.Options{Handle: func(r *x11test.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		body := make([]byte, 24)
		if r.Major == x11test.OpQueryExtension {
			if n := int(le.Uint16(r.Data[4:])); string(r.Data[8:8+n]) != "XKEYBOARD" {
				return false
			}
			body[0], body[1], body[2] = 1, major, first
			r.C.Reply(r.Seq, 0, body)
			return true
		}
		if r.Major != major {
			return false
		}
		switch r.Minor {
		case 0: // UseExtension
			r.C.Reply(r.Seq, 1, body)
		case 1: // SelectEvents
			selected = r.Data[4:]
		case 8: // GetMap
			maps++
			r.C.Reply(r.Seq, 0, served)
		case 21: // PerClientFlags
			body[4] = 1
			r.C.Reply(r.Seq, 0, body)
		}
		return true
	}})
	count := func() int {
		mu.Lock()
		defer mu.Unlock()
		return maps
	}
	serve := func(b []byte) {
		mu.Lock()
		defer mu.Unlock()
		served = b
	}
	mu.Lock()
	// The core keyboard: new keyboard and map events, the latter for
	// types, symbols, modifier map and virtual modifiers.
	want := []byte{0, 1, 3, 0, 0, 0, 1, 0, 0x47, 0, 0x47, 0}
	if string(selected) != string(want) {
		t.Errorf("SelectEvents %v, want %v", selected, want)
	}
	mu.Unlock()
	if xb.keys.xmap == nil || xb.keys.lookup(79, xkbTShift) != 0xffb7 {
		t.Fatalf("no XKB map at the start: %v", xb.keys.xmap)
	}

	event := func(typ uint8) []byte {
		ev := make([]byte, 32)
		ev[0], ev[1] = first, typ
		return ev
	}
	changed := testXKBMap()
	changed.Keys[79].Types[0] = xkbKeypad
	serve(xkbTestReply(changed))
	n := count()
	xb.dispatch([][]byte{event(2)}) // StateNotify: the state comes with each key
	if count() != n {
		t.Error("map read for a state change")
	}
	xb.dispatch([][]byte{event(0), event(1), event(1)})
	if got := count() - n; got != 1 {
		t.Errorf("map read %d times for one run of events, want 1", got)
	}
	if got := xb.keys.lookup(79, xkbTShift); got != 0xff95 {
		t.Errorf("after the change, Shift+KP7 = %#x", got)
	}

	serve(make([]byte, 24))
	xb.dispatch([][]byte{event(1)})
	if xb.keys.xmap != nil {
		t.Error("a short reply left an XKB map")
	}
	xb.keys.lookup(79, xkbTShift)
}
