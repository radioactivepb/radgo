package x11

import "testing"

func TestFindARGB32(t *testing.T) {
	format := func(id uint32, depth uint8, shifts [4]uint16) []byte {
		f := make([]byte, 28)
		le.PutUint32(f, id)
		f[4], f[5] = 1, depth
		for i, s := range shifts { // red, green, blue, alpha
			le.PutUint16(f[8+4*i:], s)
			le.PutUint16(f[10+4*i:], 0xff)
		}
		return f
	}
	reply := func(fs ...[]byte) []byte {
		r := make([]byte, 32)
		le.PutUint32(r[8:], uint32(len(fs)))
		for _, f := range fs {
			r = append(r, f...)
		}
		return r
	}
	argb := [4]uint16{16, 8, 0, 24}
	if id, ok := findARGB32(reply(format(5, 24, argb), format(7, 32, [4]uint16{0, 8, 16, 24}), format(9, 32, argb))); !ok || id != 9 {
		t.Errorf("found %d, %v; want 9", id, ok)
	}
	if _, ok := findARGB32(reply(format(5, 24, argb))); ok {
		t.Error("found ARGB32 at depth 24")
	}
	r := reply(format(9, 32, argb))
	le.PutUint32(r[8:], 1000) // more formats than the reply holds
	if id, ok := findARGB32(r[:len(r)-1]); ok {
		t.Errorf("found %d in a short reply", id)
	}
	if _, ok := findARGB32(nil); ok {
		t.Error("found in an empty reply")
	}
}
