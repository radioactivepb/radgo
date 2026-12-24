package x11

import (
	"reflect"
	"testing"
)

// xkbReply is a reply to XkbGetMap: two key types, the second with an
// inactive entry and preserved modifiers, and keycodes 8 and 9.
func xkbReply() []byte {
	r := make([]byte, 40)
	r[0] = 1
	r[10], r[11] = 8, 9
	le.PutUint16(r[12:], 3) // types and symbols
	r[15], r[16] = 2, 2     // nTypes, totalTypes
	r[17], r[20] = 8, 2     // firstKeySym, nKeySyms
	// ONE_LEVEL.
	r = append(r, 0, 0, 0, 0, 1, 0, 0, 0)
	// Shift+NumLock, preserving Shift on its own.
	r = append(r, 0x11, 0x01, 0, 0, 2, 3, 1, 0)
	r = append(r,
		1, 0x10, 1, 0, 0, 0, 0, 0, // active, NumLock, level 2
		0, 0x01, 1, 0, 0, 0, 0, 0, // not active
		1, 0x01, 0, 1, 0, 0, 0, 0) // Shift, level 1
	r = append(r, 0, 0, 0, 0, 0, 0, 0, 0, 0x01, 0x01, 0, 0) // preserve
	// Keycode 8 has no symbols, keycode 9 two groups of two levels.
	r = append(r, 0, 0, 0, 0, 0, 0, 0, 0)
	r = append(r, 1, 0, 0, 0, 0x42, 2, 4, 0)
	for _, s := range []uint32{0xff95, 0xffb7, 'a', 'b'} {
		r = le.AppendUint32(r, s)
	}
	le.PutUint32(r[4:], uint32((len(r)-32)/4))
	return r
}

func TestDecodeXKBMap(t *testing.T) {
	m, err := DecodeXKBMap(xkbReply())
	if err != nil {
		t.Fatal(err)
	}
	want := []XKBType{{}, {Mods: 0x11, Entries: []XKBEntry{{Mods: 0x10, Level: 1}, {Mods: 1, Level: 0, Preserve: 1}}}}
	if !reflect.DeepEqual(m.Types, want) {
		t.Errorf("types %+v, want %+v", m.Types, want)
	}
	k := m.Keys[9]
	if k.Groups() != 2 || k.GroupInfo != 0x42 || k.Width != 2 || k.Types != [4]uint8{1} ||
		!reflect.DeepEqual(k.Syms, []uint32{0xff95, 0xffb7, 'a', 'b'}) {
		t.Errorf("keycode 9: %+v", k)
	}
	if m.Keys[8].Groups() != 0 || m.Keys[10].Groups() != 0 {
		t.Error("keycodes without symbols have groups")
	}
}

func TestDecodeXKBMapMalformed(t *testing.T) {
	// Cut off anywhere, the reply is an error.
	full := xkbReply()
	for n := range len(full) {
		if _, err := DecodeXKBMap(full[:n]); err == nil {
			t.Errorf("no error for %d of %d bytes", n, len(full))
		}
	}
	// The offsets are of the second type's header and of keycode 9.
	const typ, key = 40 + 8, 40 + 8 + 8 + 24 + 12 + 8
	for name, set := range map[string]func(r []byte){
		"no types":             func(r []byte) { r[12] = 2 },
		"no symbols":           func(r []byte) { r[12] = 1 },
		"types from the third": func(r []byte) { r[14] = 2 },
		"too many types":       func(r []byte) { r[15] = 255 },
		"keycodes past 255":    func(r []byte) { r[17], r[20] = 200, 100 },
		"too many keys":        func(r []byte) { r[20] = 200 },
		"too many entries":     func(r []byte) { r[typ+5] = 255 },
		"five groups":          func(r []byte) { r[key+4] = 5 },
		"unknown key type":     func(r []byte) { r[key+1] = 2 },
		"too many symbols":     func(r []byte) { le.PutUint16(r[key+6:], 0xffff) },
	} {
		r := xkbReply()
		set(r)
		if _, err := DecodeXKBMap(r); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func FuzzDecodeXKBMap(f *testing.F) {
	f.Add(xkbReply())
	f.Fuzz(func(t *testing.T, r []byte) { DecodeXKBMap(r) })
}
