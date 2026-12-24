//go:build linux

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A small core keyboard mapping as an XKB server reports it, four
// keysyms per keycode, US layout with a German second group on one key.
func testX11Keymap() x11Keymap {
	const per = 6
	keys := map[uint8][]uint32{
		38:  {'a', 'A', 0xe4, 0xc4, 0xe6, 0xc6}, // a A ä Ä æ Æ (AltGr)
		10:  {'1', '!', 0, 0, 0xb9, 0xa1},
		24:  {'q', 0, 0, 0, '@', 0}, // a lone letter splits into both cases
		50:  {0xffe1},               // Shift_L
		66:  {0xffe5},               // Caps_Lock
		64:  {0xffe9, 0xffe7},       // Alt_L Meta_L
		133: {0xffeb},               // Super_L
		77:  {0xff7f},               // Num_Lock
		108: {0xfe03},               // ISO_Level3_Shift
		87:  {0xff9c, 0xffb1},       // KP_End KP_1
		9:   {0xff1b},               // Escape
	}
	syms := make([]uint32, (255-8+1)*per)
	for kc, ks := range keys {
		copy(syms[int(kc-8)*per:], ks)
	}
	var mm [8][]uint8
	mm[0] = []uint8{50}
	mm[1] = []uint8{66}
	mm[2] = []uint8{37}
	mm[3] = []uint8{64}  // Mod1: Alt
	mm[4] = []uint8{77}  // Mod2: Num Lock
	mm[6] = []uint8{133} // Mod4: Super
	mm[7] = []uint8{108} // Mod5: AltGr
	return newX11Keymap(8, per, syms, mm)
}

func TestX11Keymap(t *testing.T) {
	k := testX11Keymap()
	if k.alt != 1<<3 || k.num != 1<<4 || k.super != 1<<6 || k.level3 != 1<<7 || k.shiftLk {
		t.Fatalf("masks alt %#x num %#x super %#x level3 %#x", k.alt, k.num, k.super, k.level3)
	}
	const shift, lock, num, altgr, group2 = 1, 2, 1 << 4, 1 << 7, 1 << 13
	for _, c := range []struct {
		kc    uint8
		state uint16
		want  uint32
	}{
		{38, 0, 'a'}, {38, shift, 'A'}, {38, lock, 'A'}, {38, shift | lock, 'A'},
		{10, lock, '1'}, {10, shift, '!'}, {10, shift | lock, '!'},
		{24, 0, 'q'}, {24, shift, 'Q'}, {24, altgr, '@'},
		{38, group2, 0xe4}, {38, group2 | shift, 0xc4},
		{38, altgr, 0xe6}, {38, altgr | shift, 0xc6},
		{87, 0, 0xff9c}, {87, num, 0xffb1}, {87, num | shift, 0xff9c},
		{9, shift, 0xff1b},
	} {
		if got := k.lookup(c.kc, c.state); got != c.want {
			t.Errorf("lookup(%d, %#x) = %#x, want %#x", c.kc, c.state, got, c.want)
		}
	}
	if b := k.base(38, shift|altgr); b != 'a' {
		t.Errorf("base = %#x", b)
	}
	if m := k.mods(1 | 2 | 4 | 8 | 16 | 64 | 128); m != ModShift|ModCapsLock|ModCtrl|ModAlt|ModNumLock|ModSuper {
		t.Errorf("mods = %#x", m)
	}
	if k.column(7) != nil || k.column(255) == nil {
		t.Error("column bounds")
	}
}

func TestX11Scale(t *testing.T) {
	for res, want := range map[string]float64{
		"":                                 1,
		"Xft.dpi:\t96\n":                   1,
		"Xcursor.size:\t24\nXft.dpi:\t192": 2,
		"Xft.dpi: 120\n":                   1.25,
		"Xft.dpi:\t144.0\n":                1.5,
		"Xft.dpi:\tbogus\n":                1,
		"Xft.dpi:\t0\n":                    1,
		"*.dpi:\t192\n":                    1,
	} {
		if got := x11ScaleFromResources(res); got != want {
			t.Errorf("%q: %v, want %v", res, got, want)
		}
	}
}

func TestX11Pixels(t *testing.T) {
	rs := x11DamageRects([]gfx.Rect{{X: 0.5, Y: 1, W: 2, H: 2}, {X: 90, Y: 90, W: 50, H: 50}, {X: -5, Y: -5, W: 2, H: 2}}, 1.5, 100, 100)
	want := []x11Rect{{0, 1, 4, 4}}
	if len(rs) != 1 || rs[0] != want[0] {
		t.Errorf("damage rects %v", rs)
	}
	pix := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	got := make([]byte, 4)
	if x11Rows(got, pix, 8, 1, 1, 1, 1, false); string(got) != string(pix[12:16]) {
		t.Errorf("rows %v", got)
	}
	got = make([]byte, 8)
	if x11Rows(got, pix, 8, 0, 0, 1, 2, true); string(got) != string([]byte{4, 3, 2, 1, 12, 11, 10, 9}) {
		t.Errorf("swapped rows %v", got)
	}
	if string(latin1("aé✓")) != "a\xe9?" {
		t.Errorf("latin1 %q", latin1("aé✓"))
	}
}

// TestX11KeyLayout is TestWaylandKeyLayout for the core keymap (#277).
func TestX11KeyLayout(t *testing.T) {
	k := testX11Keymap()
	const shift, control, alt, num, altgr, group2 = 1, 4, 1 << 3, 1 << 4, 1 << 7, 1 << 13
	for _, c := range []struct {
		kc    uint8
		state uint16
		want  KeyLayout
	}{
		{38, alt, KeyLayout{KeyA, 'a', 'A', 'a', 0}},
		{38, control | shift, KeyLayout{KeyA, 'a', 'A', 'A', ModShift}},
		{38, group2 | control | shift, KeyLayout{KeyA, 'ä', 'Ä', 'Ä', ModShift}},
		{38, altgr | alt, KeyLayout{KeyA, 'a', 'A', 'æ', 0}},
		{87, num, KeyLayout{KeyKP1, '1', 0, '1', ModNumLock}},
		{87, num | shift, KeyLayout{KeyKP1, '1', 0, 0, ModShift}},
		{9, shift, KeyLayout{Position: KeyEscape}},
	} {
		if got := k.layout(c.kc, c.state, true); got != c.want {
			t.Errorf("keycode %d, state %#x: %+v, want %+v", c.kc, c.state, got, c.want)
		}
	}
	if got, want := k.layout(38, shift, false), (KeyLayout{Position: KeyA, Plain: 'a', Shifted: 'A'}); got != want {
		t.Errorf("release: %+v, want %+v", got, want)
	}
}
