package dwg

import (
	"bytes"
	"errors"
	"math"
	"math/rand"
	"testing"
)

// The lengths and offsets of the spec's own examples (§4.7 p. 34), and the
// forms next to them.
func TestLzNumbers(t *testing.T) {
	for _, c := range []struct {
		src  []byte
		want int
	}{
		{[]byte{0x05}, 0x08}, {[]byte{0x00, 0x02}, 0x14}, // printed
		{[]byte{0x01}, 4}, {[]byte{0x0F}, 0x12}, {[]byte{0x00, 0x01}, 0x13}, {[]byte{0x00, 0x00, 0x01}, 0x0F + 0xFF + 1 + 3},
		{[]byte{0x40}, 0}, // the next opcode
	} {
		r := &lzReader{src: c.src, max: 1 << 20}
		if n := r.literals(); n != c.want || r.bad {
			t.Errorf("literal length % x = %#x, want %#x", c.src, n, c.want)
		}
	}
	for _, c := range []struct {
		src  []byte
		want int
	}{{[]byte{0xDD}, 0xDD}, {[]byte{0x00, 0x00, 0x34}, 0x232}, {[]byte{0x00, 0x01}, 0x100}} {
		r := &lzReader{src: c.src, max: 1 << 20}
		if n := r.long(0); n != c.want || r.bad {
			t.Errorf("long offset % x = %#x, want %#x", c.src, n, c.want)
		}
	}
}

// Every form of opcode, worked out by hand from §4.7, with an offset bias
// of 0.
func TestLzOpcodes(t *testing.T) {
	far := make([]byte, 0x4000)
	for i := range far {
		far[i] = byte(i ^ i>>8)
	}
	// The literals of far: 0, then 0xFF for each further 0, then the rest.
	head := []byte{0}
	n := len(far) - 3 - 0x0F
	for ; n > 0xFF; n -= 0xFF {
		head = append(head, 0)
	}
	head = append(append(head, byte(n)), far...)
	for _, c := range []struct {
		name      string
		src, want []byte
	}{
		{"literals", []byte{1, 'a', 'b', 'c', 'd', 0x11}, []byte("abcd")},
		{"0x40, one literal", []byte{1, 'a', 'b', 'c', 'd', 0x41, 1, 'x', 0x11}, []byte("abcdabcx")},
		{"0x40, offset 6", []byte{3, 'a', 'b', 'c', 'd', 'e', 'f', 0x68, 1, 0x11}, []byte("abcdefabcde")},
		{"0x40, then literals", []byte{1, 'a', 'b', 'c', 'd', 0x40, 1, 1, 'w', 'x', 'y', 'z', 0x11}, []byte("abcdabcwxyz")},
		{"0x21, overlapping", []byte{1, 'a', 'b', 'c', 'd', 0x26, 2 << 2, 0, 0x11}, []byte("abcdcdcdcdcd")},
		{"0x20", []byte{1, 'a', 'b', 'c', 'd', 0x20, 1, 1 << 2, 0, 0x11}, append([]byte("abcd"), bytes.Repeat([]byte{'d'}, 0x22)...)},
		{"0x12, far", append(bytes.Clone(head), 0x13, 1<<2, 0, 0x11), append(bytes.Clone(far), far[:5]...)},
		{"0x10, far", append(bytes.Clone(head), 0x10, 2, 1<<2, 0, 0x11), append(bytes.Clone(far), far[:11]...)},
	} {
		got, err := lzDecompress([]byte("before"), c.src, len(c.want), 0)
		if err != nil || !bytes.Equal(got, append([]byte("before"), c.want...)) {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
		if _, err := lzDecompress(nil, c.src, len(c.want)-1, 0); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: one byte over the limit: %v", c.name, err)
		}
		for n := range c.src {
			if _, err := lzDecompress(nil, c.src[:n], len(c.want), 0); !errors.Is(err, ErrFormat) {
				t.Errorf("%s: cut to %d bytes: %v", c.name, n, err)
			}
		}
	}
	for _, src := range [][]byte{
		{1, 'a', 'b', 'c', 'd', 0x0F, 0, 0x11}, // no opcode
		{1, 'a', 'b', 'c', 'd', 0x44, 1, 0x11}, // from before the start
		{0x40, 0, 0x11},                        // a copy first
		bytes.Repeat([]byte{0}, 1000),
	} {
		if got, err := lzDecompress([]byte("before"), src, 1<<20, 0); !errors.Is(err, ErrFormat) || len(got) != 6 {
			t.Errorf("% x: %q %v", src, got, err)
		}
	}
}

// lzPage is the size of a normal page.
const lzPage = 0x7400

// lzInputs are data of many shapes.
func lzInputs() [][]byte {
	r := rand.New(rand.NewSource(1))
	noise := make([]byte, lzPage)
	r.Read(noise)
	runs := make([]byte, 0, lzPage)
	for len(runs) < lzPage-600 {
		runs = append(runs, bytes.Repeat([]byte{byte(r.Intn(4))}, 1+r.Intn(600))...)
	}
	text := bytes.Repeat([]byte("the same words again and again, "), 900)
	in := [][]byte{noise, runs, text, make([]byte, lzPage), []byte("abcd"), append(bytes.Clone(noise[:40]), noise[:40]...)}
	for n := 4; n < 700; n++ { // every length code
		in = append(in, append(bytes.Repeat([]byte{7}, n), 1, 2, 3), append(bytes.Clone(noise[:n]), 5, 5, 5, 5, 5, 5, 5, 5))
	}
	return in
}

func TestLzRoundTrip(t *testing.T) {
	for _, runsOnly := range []bool{false, true} {
		for i, in := range lzInputs() {
			c := lzCompress(in, runsOnly)
			got, err := lzDecompress(nil, c, len(in), lzOffsetBias)
			if err != nil || !bytes.Equal(got, in) {
				t.Fatalf("input %d of %d bytes: %v", i, len(in), err)
			}
			if runsOnly { // the same whatever the bias
				if got, err := lzDecompress(nil, c, len(in), 1-lzOffsetBias); err != nil || !bytes.Equal(got, in) {
					t.Fatalf("input %d of %d bytes, other bias: %v", i, len(in), err)
				}
			}
			if i == 2 && !runsOnly && len(c) > len(in)/20 || i == 3 && len(c) > 400 {
				t.Errorf("input %d: %d bytes from %d", i, len(c), len(in))
			}
			if len(c) > len(in)+len(in)/100+8 {
				t.Errorf("input %d grew from %d to %d bytes", i, len(in), len(c))
			}
		}
	}
}

// A length near the largest int does not overflow, which it could on 32-bit
// systems.
func TestLzLengthOverflow(t *testing.T) {
	const max = math.MaxInt32 - 1
	zeros := make([]byte, (max-0x0F)/0xFF+1) // one more adds up to more than max
	for name, head := range map[string][]byte{
		"literals": {},
		"0x10":     {1, 'a', 'b', 'c', 'd', 0x10},
		"0x20":     {1, 'a', 'b', 'c', 'd', 0x20},
	} {
		for _, n := range []int{len(zeros) - 2, len(zeros) - 1, len(zeros)} {
			src := append(append(bytes.Clone(head), zeros[:n]...), 0xFF, 0x11, 0, 0x11)
			if _, err := lzDecompress(nil, src, max, 1); !errors.Is(err, ErrFormat) {
				t.Errorf("%s, %d zeros: %v, want ErrFormat", name, n, err)
			}
		}
	}
}

// FuzzLzDecompress checks that any input gives data within the limit or
// ErrFormat, and that what Write compresses reads back.
func FuzzLzDecompress(f *testing.F) {
	f.Add([]byte{1, 'a', 'b', 'c', 'd', 0x41, 1, 'x', 0x11}, uint16(100))
	f.Add([]byte{0, 0, 0, 0x20, 0, 0}, uint16(0xFFFF))
	f.Add(lzCompress([]byte("abcdabcdabcdaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaabcdabcd"), false), uint16(80))
	f.Fuzz(func(t *testing.T, b []byte, max uint16) {
		for bias := range 2 {
			got, err := lzDecompress(nil, b, int(max), bias)
			if len(got) > int(max) || err != nil && !errors.Is(err, ErrFormat) {
				t.Fatalf("%d bytes, limit %d, %v", len(got), max, err)
			}
		}
		if len(b) < 4 {
			return
		}
		for _, runsOnly := range []bool{false, true} {
			if got, err := lzDecompress(nil, lzCompress(b, runsOnly), len(b), lzOffsetBias); err != nil || !bytes.Equal(got, b) {
				t.Fatalf("round trip, runs only %v: %v", runsOnly, err)
			}
		}
	})
}
