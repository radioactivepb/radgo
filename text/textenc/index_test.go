package textenc

import (
	"encoding/json"
	"os"
	"testing"
)

// The tests in this file check the embedded tables, and the pointer
// arithmetic of every multi-byte encoding, against testdata/indexes.json,
// the standard's own indexes.json (whatwg/encoding, fetched 2026-12-08).
// The expectations are written out from the standard's text, not taken
// from the handlers.

func loadIndexes(t *testing.T) map[string][]*uint32 {
	t.Helper()
	b, err := os.ReadFile("testdata/indexes.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	m := map[string][]*uint32{}
	for k, v := range raw {
		var vs []*uint32
		if json.Unmarshal(v, &vs) == nil {
			m[k] = vs
		}
	}
	return m
}

func TestSingleByteIndexes(t *testing.T) {
	m := loadIndexes(t)
	n := 0
	for _, e := range All() {
		name := e.Name()
		switch name {
		case "UTF-8", "GBK", "gb18030", "Big5", "EUC-JP", "ISO-2022-JP", "Shift_JIS", "EUC-KR",
			"replacement", "UTF-16BE", "UTF-16LE", "x-user-defined":
			continue
		}
		key := lowerASCII(name)
		if key == "iso-8859-8-i" {
			key = "iso-8859-8"
		}
		vs, ok := m[key]
		if !ok || len(vs) != 128 {
			t.Errorf("%s: no 128-entry index %q", name, key)
			continue
		}
		n++
		firstPtr := map[rune]int{}
		for p := len(vs) - 1; p >= 0; p-- {
			if vs[p] != nil {
				firstPtr[rune(*vs[p])] = p
			}
		}
		for i, v := range vs {
			got := e.DecodeString([]byte{byte(0x80 + i)})
			want := "�"
			if v != nil {
				want = string(rune(*v))
			}
			if got != want {
				t.Errorf("%s: byte %#x decodes to %+q, want %+q", name, 0x80+i, got, want)
			}
		}
		for cp := rune(0); cp < 0x10000; cp++ {
			if cp >= 0xD800 && cp < 0xE000 {
				continue
			}
			got, err := e.EncodeString(string(cp), Fatal)
			var want []byte
			switch p, ok := firstPtr[cp]; {
			case cp < 0x80:
				want = []byte{byte(cp)}
			case ok:
				want = []byte{byte(p + 0x80)}
			default:
				want = nil
			}
			if (want == nil) != (err != nil) || string(got) != string(want) {
				t.Errorf("%s: U+%04X encodes to %x, %v; want %x", name, cp, got, err, want)
			}
		}
	}
	if n != 28 {
		t.Errorf("checked %d single-byte encodings, want 28", n)
	}
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

func TestMultiByteIndexes(t *testing.T) {
	m := loadIndexes(t)
	jis0208, jis0212, big5, kr, gb := m["jis0208"], m["jis0212"], m["big5"], m["euc-kr"], m["gb18030"]
	if len(jis0208) != 11280 || len(jis0212) != 8836 || len(big5) != 19782 || len(kr) != 23940 || len(gb) != 23940 {
		t.Fatalf("index sizes %d %d %d %d %d", len(jis0208), len(jis0212), len(big5), len(kr), len(gb))
	}
	decode := func(enc string, ptrs []*uint32, bytesFor func(p int) []byte, skip func(p int) bool) {
		e := Lookup(enc)
		for p, v := range ptrs {
			if v == nil || skip != nil && skip(p) {
				continue
			}
			bs := bytesFor(p)
			if got := e.DecodeString(bs); got != string(rune(*v)) {
				t.Errorf("%s: pointer %d (%x) decodes to %+q, want U+%04X", enc, p, bs, got, *v)
				return
			}
		}
	}
	decode("gb18030", gb, func(p int) []byte {
		o := 0x41
		if p%190 < 0x3F {
			o = 0x40
		}
		return []byte{byte(p/190 + 0x81), byte(p%190 + o)}
	}, nil)
	decode("big5", big5, func(p int) []byte {
		o := 0x62
		if p%157 < 0x3F {
			o = 0x40
		}
		return []byte{byte(p/157 + 0x81), byte(p%157 + o)}
	}, func(p int) bool { return p == 1133 || p == 1135 || p == 1164 || p == 1166 })
	decode("euc-kr", kr, func(p int) []byte { return []byte{byte(p/190 + 0x81), byte(p%190 + 0x41)} }, nil)
	decode("euc-jp", jis0208, func(p int) []byte { return []byte{byte(p/94 + 0xA1), byte(p%94 + 0xA1)} },
		func(p int) bool { return p >= 94*94 })
	decode("euc-jp", jis0212, func(p int) []byte { return []byte{0x8F, byte(p/94 + 0xA1), byte(p%94 + 0xA1)} }, nil)
	decode("iso-2022-jp", jis0208, func(p int) []byte {
		return []byte{0x1B, '$', 'B', byte(p/94 + 0x21), byte(p%94 + 0x21)}
	}, func(p int) bool { return p >= 94*94 })
	decode("shift_jis", jis0208, func(p int) []byte {
		lo := 0xC1
		if p/188 < 0x1F {
			lo = 0x81
		}
		o := 0x41
		if p%188 < 0x3F {
			o = 0x40
		}
		return []byte{byte(p/188 + lo), byte(p%188 + o)}
	}, func(p int) bool { return p >= 8836 && p <= 10715 }) // those are the private use range

	// Encoders: for every code point the expected bytes come from the
	// standard's "index pointer" definitions.
	first := func(vs []*uint32, min int) map[rune]int {
		f := map[rune]int{}
		for p := len(vs) - 1; p >= min; p-- {
			if vs[p] != nil {
				f[rune(*vs[p])] = p
			}
		}
		return f
	}
	krF, gbF, j8F, b5F := first(kr, 0), first(gb, 0), first(jis0208, 0), first(big5, (0xA1-0x81)*157)
	b5Last := map[rune]int{}
	for _, c := range []rune{0x2550, 0x255E, 0x2561, 0x256A, 0x5341, 0x5345} {
		for p := len(big5) - 1; p >= (0xA1-0x81)*157; p-- {
			if big5[p] != nil && rune(*big5[p]) == c {
				b5Last[c] = p
				break
			}
		}
	}
	sjF := map[rune]int{}
	for p := len(jis0208) - 1; p >= 0; p-- {
		if jis0208[p] != nil && !(p >= 8272 && p <= 8835) {
			sjF[rune(*jis0208[p])] = p
		}
	}
	two := func(p, div, base1, split int, o1, o2 int) []byte {
		o := o2
		if p%div < split {
			o = o1
		}
		return []byte{byte(p/div + base1), byte(p%div + o)}
	}
	type spec struct {
		enc string
		fn  func(cp rune) []byte // nil: unencodable
	}
	specs := []spec{
		{"euc-kr", func(cp rune) []byte {
			if p, ok := krF[cp]; ok {
				return []byte{byte(p/190 + 0x81), byte(p%190 + 0x41)}
			}
			return nil
		}},
		{"big5", func(cp rune) []byte {
			p, ok := b5F[cp]
			if l, isLast := b5Last[cp]; isLast {
				p, ok = l, true
			}
			if !ok {
				return nil
			}
			return two(p, 157, 0x81, 0x3F, 0x40, 0x62)
		}},
		{"euc-jp", func(cp rune) []byte {
			switch {
			case cp == 0xA5:
				return []byte{0x5C}
			case cp == 0x203E:
				return []byte{0x7E}
			case cp >= 0xFF61 && cp <= 0xFF9F:
				return []byte{0x8E, byte(cp - 0xFF61 + 0xA1)}
			case cp == 0x2212:
				cp = 0xFF0D
			}
			if p, ok := j8F[cp]; ok {
				return []byte{byte(p/94 + 0xA1), byte(p%94 + 0xA1)}
			}
			return nil
		}},
		{"shift_jis", func(cp rune) []byte {
			switch {
			case cp == 0x80:
				return []byte{0x80}
			case cp == 0xA5:
				return []byte{0x5C}
			case cp == 0x203E:
				return []byte{0x7E}
			case cp >= 0xFF61 && cp <= 0xFF9F:
				return []byte{byte(cp - 0xFF61 + 0xA1)}
			case cp == 0x2212:
				cp = 0xFF0D
			}
			p, ok := sjF[cp]
			if !ok {
				return nil
			}
			lo := 0xC1
			if p/188 < 0x1F {
				lo = 0x81
			}
			o := 0x41
			if p%188 < 0x3F {
				o = 0x40
			}
			return []byte{byte(p/188 + lo), byte(p%188 + o)}
		}},
		{"gbk", func(cp rune) []byte {
			switch {
			case cp == 0xE5E5:
				return nil
			case cp == 0x20AC:
				return []byte{0x80}
			}
			if p, ok := gbF[cp]; ok {
				return two(p, 190, 0x81, 0x3F, 0x40, 0x41)
			}
			return nil
		}},
	}
	for _, sp := range specs {
		e := Lookup(sp.enc)
		bad := 0
		for cp := rune(0x80); cp <= 0x10FFFF && bad < 5; cp++ {
			if cp >= 0xD800 && cp < 0xE000 {
				continue
			}
			got, err := e.EncodeString(string(cp), Fatal)
			want := sp.fn(cp)
			if (want == nil) != (err != nil) || string(got) != string(want) {
				bad++
				t.Errorf("%s: U+%04X encodes to %x, %v; want %x", sp.enc, cp, got, err, want)
			}
		}
	}
}

// gb18030's four-byte forms: every pointer decodes as the standard's
// "index gb18030 ranges code point" says, and every code point that has an
// encoding (two- or four-byte) decodes back to itself.
func TestGB18030Ranges(t *testing.T) {
	b, err := os.ReadFile("testdata/indexes.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(b, &raw)
	var rs [][2]uint32
	if err := json.Unmarshal(raw["gb18030-ranges"], &rs); err != nil || len(rs) < 200 {
		t.Fatalf("ranges: %v, %d", err, len(rs))
	}
	e := Lookup("gb18030")
	ri := 0
	bad := 0
	for p := uint32(0); p <= 1237576 && bad < 5; p++ {
		for ri+1 < len(rs) && rs[ri+1][0] <= p {
			ri++
		}
		want := "�"
		switch {
		case p > 39419 && p < 189000 || p > 1237575:
		case p == 7457:
			want = ""
		case p >= 189000:
			want = string(rune(0x10000 + p - 189000))
		default:
			want = string(rune(rs[ri][1] + p - rs[ri][0]))
		}
		in := []byte{byte(p/12600 + 0x81), byte(p/1260%10 + 0x30), byte(p/10%126 + 0x81), byte(p%10 + 0x30)}
		if got := e.DecodeString(in); got != want {
			bad++
			t.Errorf("pointer %d (%x) decodes to %+q, want %+q", p, in, got, want)
		}
	}
	bad = 0
	for cp := rune(0x80); cp <= 0x10FFFF && bad < 5; cp++ {
		if cp >= 0xD800 && cp < 0xE000 {
			continue
		}
		got, err := e.EncodeString(string(cp), Fatal)
		if err != nil {
			continue
		}
		if back := e.DecodeString(got); back != string(cp) {
			bad++
			t.Errorf("U+%04X encodes to %x, which decodes to %+q", cp, got, back)
		}
	}
	// Code points the standard leaves unencodable.
	if _, err := e.EncodeString("", Fatal); err == nil {
		t.Error("U+E5E5 encoded")
	}
}
