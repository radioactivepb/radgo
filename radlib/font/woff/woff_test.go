package woff

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// testdata/sub.ttf is a subset of DejaVu Sans (free licence) with simple
// and composite glyphs; the WOFF files were made from it with fontTools.
// cff.otf is a subset of Inter (OFL) for the CFF flavour.

func tables(t *testing.T, b []byte) map[string][]byte {
	t.Helper()
	n := int(binary.BigEndian.Uint16(b[4:]))
	m := map[string][]byte{}
	for i := 0; i < n; i++ {
		e := b[12+16*i:]
		off, ln := binary.BigEndian.Uint32(e[8:]), binary.BigEndian.Uint32(e[12:])
		tb := append([]byte(nil), b[off:off+ln]...)
		if string(e[:4]) == "head" {
			// fontTools rewrites the modified date and, for WOFF2, flag
			// bit 11 when it saves; the adjustment depends on the layout.
			clear(tb[8:12])
			tb[16] &^= 0x08
			clear(tb[28:36])
		}
		m[string(e[:4])] = tb
	}
	return m
}

func outlines(t *testing.T, b []byte) []sfnt.Outline {
	t.Helper()
	f, err := sfnt.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]sfnt.Outline, f.NumGlyphs())
	for g := range out {
		if err := f.LoadGlyph(sfnt.GlyphID(g), &out[g]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func sameOutlines(a, b []sfnt.Outline) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i].Segments) != len(b[i].Segments) {
			return false
		}
		for j := range a[i].Segments {
			if a[i].Segments[j] != b[i].Segments[j] {
				return false
			}
		}
	}
	return true
}

func TestRoundTrip(t *testing.T) {
	for _, c := range []struct{ orig, wrapped string }{
		{"sub.ttf", "sub.woff"},
		{"sub.ttf", "sub.woff2"},
		{"sub.ttf", "sub-hmtx.woff2"},
		{"cff.otf", "cff.woff2"},
	} {
		orig, _ := os.ReadFile("testdata/" + c.orig)
		w, _ := os.ReadFile("testdata/" + c.wrapped)
		got, err := Decode(w, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.wrapped, err)
		}
		want, have := tables(t, orig), tables(t, got)
		for tag, tb := range want {
			if tag == "DSIG" {
				continue
			}
			g, ok := have[tag]
			if !ok {
				t.Errorf("%s: table %s missing", c.wrapped, tag)
				continue
			}
			if tag == "glyf" || tag == "loca" {
				continue // re-encoded by the WOFF2 transform; compared below
			}
			if !bytes.Equal(g, tb) {
				t.Errorf("%s: table %s differs", c.wrapped, tag)
			}
		}
		if !sameOutlines(outlines(t, orig), outlines(t, got)) {
			t.Errorf("%s: outlines differ", c.wrapped)
		}
		// The checksum adjustment makes the whole font sum to the magic.
		if checksum(got) != 0xB1B0AFBA && c.wrapped != "sub.woff" {
			t.Errorf("%s: font checksum %#x", c.wrapped, checksum(got))
		}
	}
}

func TestErrors(t *testing.T) {
	if _, err := Decode([]byte("OTTO...."), 0); err != ErrFormat {
		t.Errorf("not woff: %v", err)
	}
	w, _ := os.ReadFile("testdata/sub.woff2")
	if _, err := Decode(w, 1000); err != ErrTooLarge {
		t.Errorf("limit: %v", err)
	}
	w1, _ := os.ReadFile("testdata/sub.woff")
	if _, err := Decode(w1, 1000); err != ErrTooLarge {
		t.Errorf("limit woff1: %v", err)
	}
}

func TestTruncated(t *testing.T) {
	for _, name := range []string{"sub.woff", "sub.woff2", "sub-hmtx.woff2", "cff.woff2"} {
		w, _ := os.ReadFile("testdata/" + name)
		// The last block may lack its padding, as google/woff2 allows.
		for n := 0; n < len(w)-3; n += 7 {
			cut := append([]byte(nil), w[:n]...)
			if n >= 12 {
				binary.BigEndian.PutUint32(cut[8:], uint32(n))
			}
			if _, err := Decode(cut, 0); err == nil {
				t.Errorf("%s cut to %d decoded", name, n)
			}
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"sub.woff", "sub.woff2", "sub-hmtx.woff2", "cff.woff2"} {
		w, _ := os.ReadFile("testdata/" + name)
		f.Add(w)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		out, err := Decode(b, 1<<22)
		if err == nil && len(out) > 1<<22 {
			t.Fatalf("output %d over the limit", len(out))
		}
	})
}

// FuzzGlyf drives the glyf transform decoder directly, past the Brotli
// layer that keeps FuzzDecode shallow.
func FuzzGlyf(f *testing.F) {
	w, _ := os.ReadFile("testdata/sub.woff2")
	r := &reader{b: w, off: 48}
	// Walk the table directory to find the transformed glyf data.
	var tabs []table2
	src := 0
	for i := 0; i < int(binary.BigEndian.Uint16(w[12:])); i++ {
		var t table2
		flag := r.u8()
		if flag&0x3f == 0x3f {
			t.tag = r.u32()
		} else {
			t.tag = tagOf(knownTags[flag&0x3f])
		}
		ver := flag >> 6
		t.transformed = (t.tag == tagGlyf || t.tag == tagLoca) == (ver == 0)
		t.origLen = int64(r.base128())
		t.srcLen = int(t.origLen)
		if t.transformed {
			t.srcLen = int(r.base128())
		}
		t.srcOff = src
		src += t.srcLen
		tabs = append(tabs, t)
	}
	data, err := brotliExact(w[r.off:r.off+int(binary.BigEndian.Uint32(w[20:]))], src)
	if err != nil {
		f.Fatal(err)
	}
	for _, t := range tabs {
		if t.tag == tagGlyf {
			f.Add(data[t.srcOff:t.srcOff+t.srcLen], 72)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte, locaLen int) {
		w := &writer{max: 1 << 22}
		var info glyfInfo
		w.reconstructGlyf(b, &table2{}, &table2{origLen: int64(locaLen)}, &info)
	})
}
