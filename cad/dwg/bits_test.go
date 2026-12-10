package dwg

import (
	"bytes"
	"encoding/hex"
	"math"
	"strings"
	"testing"
)

// bitsFrom packs a string of '0' and '1' into bytes, MSB first.
func bitsFrom(s string) []byte {
	var w bitWriter
	for _, c := range s {
		w.bit(c == '1')
	}
	return w.bytes()
}

func bitString(w *bitWriter) string {
	var sb strings.Builder
	for i := 0; i < w.pos(); i++ {
		if w.buf[i>>3]>>(7-uint(i&7))&1 == 1 {
			sb.WriteByte('1')
		} else {
			sb.WriteByte('0')
		}
	}
	return sb.String()
}

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// ODA spec §2.2 p. 7: five bitshorts.
func TestBitShortSpecExample(t *testing.T) {
	const stream = "0000000001000000011011010000111110"
	want := []int16{257, 0, 256, 15, 0}
	r := &bitReader{b: bitsFrom(stream)}
	var w bitWriter
	for _, v := range want {
		if got := r.bs(); got != v {
			t.Fatalf("read %d, want %d", got, v)
		}
		w.bs(v)
	}
	if got := bitString(&w); got != stream {
		t.Fatalf("wrote %s, want %s", got, stream)
	}
	// -1 uses the short form (§2.2).
	w = bitWriter{}
	w.bs(-1)
	if got := bitString(&w); got != "00"+"11111111"+"11111111" {
		t.Fatalf("-1 = %s", got)
	}
}

// ODA spec §2.3 p. 8: bitlongs 257, 0, 15, 0.
func TestBitLongSpecExample(t *testing.T) {
	const stream = "000000000100000001000000000000000010010000111110"
	want := []int32{257, 0, 15, 0}
	r := &bitReader{b: bitsFrom(stream)}
	var w bitWriter
	for _, v := range want {
		if got := r.bl(); got != v {
			t.Fatalf("read %d, want %d", got, v)
		}
		w.bl(v)
	}
	if got := bitString(&w); got != stream {
		t.Fatalf("wrote %s, want %s", got, stream)
	}
	w = bitWriter{}
	w.bl(-1)
	if got := bitString(&w); got != "00"+strings.Repeat("1", 32) {
		t.Fatalf("-1 = %s", got)
	}
}

// ODA spec §2.6 pp. 9-11: modular chars.
func TestModularCharSpecExamples(t *testing.T) {
	for _, c := range []struct {
		in   string
		want int64
	}{
		{"8224", 4610},
		{"e997e635", 112823273},
		{"854b", -1413},
	} {
		got, n, err := readMC(mustHex(c.in))
		if err != nil || got != c.want || n != len(c.in)/2 {
			t.Errorf("readMC(%s) = %d, %d, %v; want %d", c.in, got, n, err, c.want)
		}
		if enc := hex.EncodeToString(appendMC(nil, c.want)); enc != c.in {
			t.Errorf("appendMC(%d) = %s, want %s", c.want, enc, c.in)
		}
	}
	for _, v := range []int64{0, 1, 63, 64, 127, 128, -1, -64, 1 << 40, -(1 << 33)} {
		got, _, err := readMC(appendMC(nil, v))
		if err != nil || got != v {
			t.Errorf("MC round trip %d = %d %v", v, got, err)
		}
	}
}

// ODA spec §2.7 pp. 11-12: modular short 4650033.
func TestModularShortSpecExample(t *testing.T) {
	in := mustHex("31f48d00")
	got, n, err := readMS(in)
	if err != nil || got != 4650033 || n != 4 {
		t.Fatalf("readMS = %d %d %v", got, n, err)
	}
	if enc := appendMS(nil, 4650033); !bytes.Equal(enc, in) {
		t.Fatalf("appendMS = %x", enc)
	}
	for _, v := range []uint32{0, 1, 0x7fff, 0x8000, 1 << 30} {
		got, _, _ := readMS(appendMS(nil, v))
		if got != v {
			t.Errorf("MS round trip %d = %d", v, got)
		}
	}
}

// ODA spec §2.13 p. 15: a hard pointer (code 5) to handle 5E7.
func TestHandleSpecExample(t *testing.T) {
	var w bitWriter
	w.handle(5, 0x5E7)
	if got := hex.EncodeToString(w.bytes()); got != "5205e7" {
		t.Fatalf("handle = %s", got)
	}
	r := &bitReader{b: w.bytes()}
	if h := r.handle(); h != (href{5, 0x5E7}) {
		t.Fatalf("read %+v", h)
	}
	w = bitWriter{}
	w.handle(4, 0)
	if got := bitString(&w); got != "01000000" {
		t.Fatalf("null handle = %s", got)
	}
}

// ODA spec §2.14.1 p. 15: an object holding the bitshort 3, read as
// 01 00000011 followed by unused bits.
func TestBitShortCRCExampleLayout(t *testing.T) {
	r := &bitReader{b: mustHex("40e0")}
	if v := r.bs(); v != 3 || r.p != 10 {
		t.Fatalf("got %d at bit %d", v, r.p)
	}
}

func TestDoubleCodes(t *testing.T) {
	vals := []float64{0, 1, -1, 0.5, math.Copysign(0, -1), 1e300, 3.25, math.SmallestNonzeroFloat64}
	var w bitWriter
	for _, v := range vals {
		w.bd(v)
		w.bt(v)
		w.rd(v)
		for _, def := range []float64{0, 1, v, v + 1e-12, math.Float64frombits(math.Float64bits(v) ^ 0x0000_00ff_0000_0000)} {
			w.dd(v, def)
		}
		w.bit(true) // misalign the next value
	}
	r := &bitReader{b: w.bytes()}
	for _, v := range vals {
		same := func(got float64, what string) {
			if math.Float64bits(got) != math.Float64bits(v) {
				t.Errorf("%s(%v) read %v", what, v, got)
			}
		}
		same(r.bd(), "bd")
		same(r.bt(), "bt")
		same(r.rd(), "rd")
		for _, def := range []float64{0, 1, v, v + 1e-12, math.Float64frombits(math.Float64bits(v) ^ 0x0000_00ff_0000_0000)} {
			same(r.dd(def), "dd")
		}
		r.bit()
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	// Code choices (§2.5, §2.9, §2.10).
	w = bitWriter{}
	w.bd(1)
	w.bd(0)
	w.dd(2, 2)
	w.bt(0)
	if got := bitString(&w); got != "01"+"10"+"00"+"1" {
		t.Fatalf("codes = %s", got)
	}
}

func TestTextAndRaw(t *testing.T) {
	var w bitWriter
	w.bit(true)
	w.text([]byte("this is text"))
	w.rs(0xBEEF)
	w.rl(0xDEADBEEF)
	w.cmc(256)
	w.handle(3, 0x1234567)
	r := &bitReader{b: w.bytes()}
	r.bit()
	if s := r.text(); s != "this is text" {
		t.Fatalf("text %q", s)
	}
	if r.rs() != 0xBEEF || r.rl() != 0xDEADBEEF || r.bs() != 256 {
		t.Fatal("raw values")
	}
	if h := r.handle(); h != (href{3, 0x1234567}) {
		t.Fatalf("handle %+v", h)
	}
}
