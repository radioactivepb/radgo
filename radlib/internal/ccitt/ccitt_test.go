package ccitt

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestVectors decodes data made by libtiff's encoders (testdata/gen_vectors.py).
func TestVectors(t *testing.T) {
	js, err := os.ReadFile(filepath.Join("testdata", "vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vs []struct {
		Name   string
		Params Params
	}
	if err := json.Unmarshal(js, &vs); err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Run(v.Name, func(t *testing.T) {
			in, err := os.ReadFile(filepath.Join("testdata", v.Name+".bin"))
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", v.Name+".raw"))
			if err != nil {
				t.Fatal(err)
			}
			p := v.Params
			p.EndOfBlock = true
			got, err := Decode(in, p, 1<<30)
			if err != nil {
				t.Fatalf("Decode: %v (got %d of %d bytes)", err, len(got), len(want))
			}
			if !bytes.Equal(got, want) {
				stride := (p.Columns + 7) / 8
				for i := range want {
					if i >= len(got) || got[i] != want[i] {
						t.Fatalf("first difference at row %d byte %d (got %d bytes, want %d)", i/stride, i%stride, len(got), len(want))
					}
				}
				t.Fatalf("got %d bytes, want %d", len(got), len(want))
			}
			// Without Rows, the end of the data (or RTC) ends decoding.
			p.Rows = 0
			got, err = Decode(in, p, 1<<30)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("Rows 0: err %v, %d bytes, want %d", err, len(got), len(want))
			}
		})
	}
}

func randomRows(rnd *rand.Rand, w, h int) [][]bool {
	rows := make([][]bool, h)
	for y := range rows {
		rows[y] = make([]bool, w)
		switch rnd.Intn(4) {
		case 0: // all white
		case 1: // copy of the row above with a small shift
			if y > 0 {
				s := rnd.Intn(7) - 3
				for x := range rows[y] {
					if x+s >= 0 && x+s < w {
						rows[y][x] = rows[y-1][x+s]
					}
				}
				continue
			}
			fallthrough
		default:
			black := rnd.Intn(2) == 0
			for x := 0; x < w; {
				n := 1 + rnd.Intn(1+rnd.Intn(w))
				for i := 0; i < n && x < w; i++ {
					rows[y][x] = black
					x++
				}
				black = !black
			}
		}
	}
	return rows
}

func pack(rows [][]bool, blackIs1 bool) []byte {
	stride := (len(rows[0]) + 7) / 8
	out := make([]byte, 0, stride*len(rows))
	for _, row := range rows {
		b := make([]byte, stride)
		for x, black := range row {
			if black == blackIs1 {
				b[x/8] |= 0x80 >> (x % 8)
			}
		}
		if !blackIs1 {
			for x := len(row); x < stride*8; x++ {
				b[x/8] |= 0x80 >> (x % 8)
			}
		}
		out = append(out, b...)
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewSource(9))
	opts := []encOpts{
		{K: -1},
		{K: -1, EndOfBlock: true},
		{K: -1, ByteAlign: true},
		{K: -1, EOL: true, EndOfBlock: true},
		{K: 0},
		{K: 0, EOL: true},
		{K: 0, EOL: true, EndOfBlock: true},
		{K: 0, ByteAlign: true},
		{K: 0, EOL: true, ByteAlign: true, EndOfBlock: true},
		{K: 2, EOL: true},
		{K: 4, EOL: true, EndOfBlock: true},
		{K: 3, EOL: true, ByteAlign: true, EndOfBlock: true},
		{K: 3, ByteAlign: true},
	}
	sizes := [][2]int{{1, 1}, {7, 3}, {8, 8}, {9, 5}, {100, 40}, {1728, 10}, {5000, 6}}
	for _, o := range opts {
		for _, sz := range sizes {
			rows := randomRows(rnd, sz[0], sz[1])
			data := encode(rows, o)
			for _, blackIs1 := range []bool{false, true} {
				for _, giveRows := range []bool{false, true} {
					p := Params{K: o.K, Columns: sz[0], EndOfLine: o.EOL, ByteAlign: o.ByteAlign,
						EndOfBlock: o.EndOfBlock, BlackIs1: blackIs1}
					if giveRows {
						p.Rows = sz[1]
					}
					got, err := Decode(data, p, 1<<30)
					want := pack(rows, blackIs1)
					if err != nil || !bytes.Equal(got, want) {
						t.Fatalf("%+v %v: err %v, got %d bytes, want %d, equal %v", o, sz, err, len(got), len(want), bytes.Equal(got, want))
					}
				}
			}
		}
	}
}

func TestEndOfBlockStops(t *testing.T) {
	rows := randomRows(rand.New(rand.NewSource(1)), 50, 10)
	for _, k := range []int{-1, 0, 2} {
		data := encode(rows, encOpts{K: k, EOL: k >= 0, EndOfBlock: true})
		// Garbage after the end of block is never read.
		data = append(data, 0xde, 0xad, 0xbe, 0xef)
		got, err := Decode(data, Params{K: k, Columns: 50, EndOfLine: k >= 0, EndOfBlock: true}, 1<<20)
		if err != nil || !bytes.Equal(got, pack(rows, false)) {
			t.Fatalf("K %d: err %v, %d bytes", k, err, len(got))
		}
	}
}

func TestLimits(t *testing.T) {
	if _, err := Decode(nil, Params{Columns: MaxColumns + 1}, 1<<30); !errors.Is(err, ErrFormat) {
		t.Fatalf("too wide: %v", err)
	}
	if _, err := Decode(nil, Params{Columns: 0}, 1<<30); !errors.Is(err, ErrFormat) {
		t.Fatalf("zero columns: %v", err)
	}
	// All-white Group 4 rows cost one bit each: the output cap must hold.
	data := bytes.Repeat([]byte{0xff}, 1000) // 8000 V0 codes
	got, err := Decode(data, Params{K: -1, Columns: 1000}, 5000)
	if !errors.Is(err, ErrTooLarge) || len(got) > 5000 {
		t.Fatalf("cap: err %v, %d bytes", err, len(got))
	}
	got, err = Decode(data, Params{K: -1, Columns: 1000, Rows: 3}, 5000)
	if err != nil || len(got) != 375 {
		t.Fatalf("Rows 3: err %v, %d bytes", err, len(got))
	}
	for _, b := range got {
		if b != 0xff {
			t.Fatal("V0 rows under a white reference must be white")
		}
	}
}

func TestUncompressedRefused(t *testing.T) {
	w := &bitWriter{}
	w.bits("0000001111") // 2D extension 111: uncompressed mode
	w.bits("0000000000000000")
	if _, err := Decode(w.buf, Params{K: -1, Columns: 10}, 1<<20); !errors.Is(err, ErrUncompressed) {
		t.Fatalf("2D: %v", err)
	}
	w = &bitWriter{}
	w.bits("000000001111")
	w.bits("0000000000000000")
	if _, err := Decode(w.buf, Params{K: 0, Columns: 10}, 1<<20); !errors.Is(err, ErrUncompressed) {
		t.Fatalf("1D: %v", err)
	}
}

func TestDamagedRows(t *testing.T) {
	rows := randomRows(rand.New(rand.NewSource(3)), 64, 6)
	w := &bitWriter{}
	for y, row := range rows {
		w.bits("000000000001")
		if y == 2 {
			w.bits("00000001111111") // not a valid code
			continue
		}
		cur := changes(row)
		pos, white := 0, true
		for i := 0; pos < 64; i++ {
			w.run(white, cur[i]-pos)
			pos = cur[i]
			white = !white
		}
	}
	p := Params{K: 0, Columns: 64, EndOfLine: true}
	if _, err := Decode(w.buf, p, 1<<20); !errors.Is(err, ErrFormat) {
		t.Fatalf("no tolerance: %v", err)
	}
	p.DamagedRowsBeforeError = 1
	got, err := Decode(w.buf, p, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := rows
	want[2] = rows[1]
	if !bytes.Equal(got, pack(want, false)) {
		t.Fatal("damaged row not replaced by the row above")
	}
}

func TestTruncated(t *testing.T) {
	rows := randomRows(rand.New(rand.NewSource(4)), 300, 20)
	data := encode(rows, encOpts{K: -1})
	for n := 0; n < len(data); n += 7 {
		got, err := Decode(data[:n], Params{K: -1, Columns: 300}, 1<<20)
		if err != nil && !errors.Is(err, ErrFormat) {
			t.Fatalf("%d: %v", n, err)
		}
		if len(got)%38 != 0 {
			t.Fatalf("%d: partial row", n)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"g4_small", "mh_aligned"} {
		if b, err := os.ReadFile(filepath.Join("testdata", name+".bin")); err == nil {
			f.Add(b, -1, 61, false, false)
		}
	}
	f.Add(encode(randomRows(rand.New(rand.NewSource(5)), 40, 8), encOpts{K: 2, EOL: true}), 2, 40, true, false)
	f.Fuzz(func(t *testing.T, data []byte, k, cols int, eol, align bool) {
		if cols <= 0 || cols > 4096 {
			cols = 1 + (cols&0xfff+4096)%4096
		}
		p := Params{K: k%3 - 1, Columns: cols, EndOfLine: eol, ByteAlign: align, EndOfBlock: true, DamagedRowsBeforeError: 2, NoUncompressed: k&8 != 0}
		const max = 1 << 20
		out, _ := Decode(data, p, max)
		if len(out) > max || len(out)%((cols+7)/8) != 0 {
			t.Fatalf("output %d bytes", len(out))
		}
	})
}

// Review findings on the first version of the decoder.
func TestReviewRegressions(t *testing.T) {
	rnd := rand.New(rand.NewSource(11))
	check := func(name string, rows [][]bool, o encOpts, p Params) {
		t.Helper()
		got, err := Decode(encode(rows, o), p, 1<<30)
		if err != nil || !bytes.Equal(got, pack(rows, false)) {
			t.Errorf("%s: err %v, %d bytes, want %d", name, err, len(got), len(pack(rows, false)))
		}
	}
	// Fill before each EOL so that it ends on a byte boundary.
	for _, k := range []int{0, 3} {
		for _, w := range []int{37, 45, 64, 100} {
			rows := randomRows(rnd, w, 10)
			check("EOL ends aligned", rows, encOpts{K: k, EOL: true, ByteAlign: true, EOLEndsAligned: true, EndOfBlock: true},
				Params{K: k, Columns: w, EndOfLine: true, ByteAlign: true, EndOfBlock: true})
		}
	}
	// EOFB right after the last byte-aligned row.
	for _, w := range []int{45, 61, 200} {
		rows := randomRows(rnd, w, 7)
		check("unaligned EOFB", rows, encOpts{K: -1, ByteAlign: true, EndOfBlock: true, UnalignedEnd: true},
			Params{K: -1, Columns: w, ByteAlign: true, EndOfBlock: true})
	}
	// RTC right after the last aligned row in mixed coding.
	for _, w := range []int{37, 45, 61, 200} {
		rows := randomRows(rnd, w, 7)
		check("unaligned RTC", rows, encOpts{K: 2, ByteAlign: true, EndOfBlock: true, UnalignedEnd: true},
			Params{K: 2, Columns: w, ByteAlign: true, EndOfBlock: true})
	}
	// Without EndOfBlock, an end-of-block code still ends the data:
	// bytes after it are not rows.
	for _, k := range []int{-1, 0, 2} {
		rows := randomRows(rnd, 45, 5)
		data := append(encode(rows, encOpts{K: k, EOL: k >= 0, EndOfBlock: true}), '\n', 0xff, 0x37)
		got, err := Decode(data, Params{K: k, Columns: 45, EndOfLine: k >= 0}, 1<<20)
		if err != nil || !bytes.Equal(got, pack(rows, false)) {
			t.Errorf("K %d: trailing bytes after the end code: err %v, %d bytes", k, err, len(got))
		}
	}
	// An extra EOL is fill when EndOfBlock is false.
	rows := randomRows(rnd, 50, 20)
	check("double EOL", rows, encOpts{K: 0, EOL: true, DoubleEOL: true},
		Params{K: 0, Columns: 50, Rows: 20, EndOfLine: true})
	check("double EOL 2D", rows, encOpts{K: 2, EOL: true, DoubleEOL: true},
		Params{K: 2, Columns: 50, EndOfLine: true})
}

// A row cut short by the next EOL costs that row only.
func TestDamagedShortRow(t *testing.T) {
	rows := randomRows(rand.New(rand.NewSource(12)), 40, 6)
	w := &bitWriter{}
	for y, row := range rows {
		w.bits("000000000001")
		if y == 2 {
			w.run(true, 5)
			continue
		}
		cur := changes(row)
		pos, white := 0, true
		for i := 0; pos < 40; i++ {
			w.run(white, cur[i]-pos)
			pos = cur[i]
			white = !white
		}
	}
	got, err := Decode(w.buf, Params{K: 0, Columns: 40, EndOfLine: true, DamagedRowsBeforeError: 5}, 1<<20)
	want := append([][]bool{}, rows...)
	want[2] = rows[1]
	if err != nil || !bytes.Equal(got, pack(want, false)) {
		t.Fatalf("err %v, %d rows", err, len(got)/5)
	}
}

// One damaged row costs that row only, whatever the damage and however many
// fill bits come before its EOL.
func TestDamageStaysInRow(t *testing.T) {
	rows := randomRows(rand.New(rand.NewSource(13)), 40, 6)
	want := append([][]bool{}, rows...)
	want[2] = rows[1]
	run1D := func(w *bitWriter, row []bool) {
		cur := changes(row)
		pos, white := 0, true
		for i := 0; pos < 40; i++ {
			w.run(white, cur[i]-pos)
			pos = cur[i]
			white = !white
		}
	}
	for _, c := range []struct {
		name   string
		damage func(w *bitWriter)
		// long is whether the damaged row is full: it is not replaced, so
		// only the rows around it are compared.
		long bool
	}{
		{"short", func(w *bitWriter) { w.run(true, 5) }, false},
		{"bad code", func(w *bitWriter) { w.bits("0000000011010") }, false},
		{"uncompressed code", func(w *bitWriter) { w.bits("000000001111101") }, false},
		{"too long", func(w *bitWriter) { w.run(true, 63); w.run(false, 3); w.run(true, 9) }, true},
		{"too long, 2 bits left", func(w *bitWriter) { w.run(true, 63); w.run(false, 2) }, true},
		{"too long, 1 bit left", func(w *bitWriter) { w.run(true, 63); w.bits("1") }, true},
		{"too long, white left", func(w *bitWriter) { w.run(true, 63); w.run(true, 1); w.run(false, 1) }, true},
		{"short, black", func(w *bitWriter) { w.run(true, 5); w.run(false, 4) }, false},
	} {
		for fill := range 24 {
			for _, k := range []int{0, 2} {
				w := &bitWriter{}
				for y, row := range rows {
					w.bits(strings.Repeat("0", fill) + "000000000001")
					if k > 0 {
						w.bits("1") // a 1D row
					}
					if y == 2 {
						c.damage(w)
						continue
					}
					run1D(w, row)
				}
				p := Params{K: k, Columns: 40, Rows: 6, EndOfLine: true, DamagedRowsBeforeError: 6, NoUncompressed: true}
				got, err := Decode(w.buf, p, 1<<20)
				if err == nil && c.long && len(got) == 30 {
					copy(got[10:15], got[5:10])
				}
				if err != nil || !bytes.Equal(got, pack(want, false)) {
					t.Errorf("%s, K %d, %d fill bits: err %v, %d rows", c.name, k, fill, err, len(got)/5)
				}
				if strings.HasPrefix(c.name, "uncompressed") {
					p.NoUncompressed = false
					if _, err := Decode(w.buf, p, 1<<20); !errors.Is(err, ErrUncompressed) {
						t.Errorf("uncompressed mode allowed: %v", err)
					}
				}
			}
		}
	}
	// Rows with no EOL before them are still read where they start: all but
	// the first, with and without an RTC at the end, or only one.
	for _, c := range []struct {
		name string
		eol  func(y int) bool
		rtc  bool
	}{
		{"one EOL", func(y int) bool { return y == 0 }, false},
		{"one EOL and RTC", func(y int) bool { return y == 0 }, true},
		{"one missing EOL", func(y int) bool { return y != 3 }, false},
	} {
		w := &bitWriter{}
		for y, row := range rows {
			if c.eol(y) {
				w.bits("000000000001")
			}
			run1D(w, row)
		}
		if c.rtc {
			w.bits(strings.Repeat("000000000001", 6))
		}
		got, err := Decode(w.buf, Params{Columns: 40, Rows: 6, EndOfLine: true, DamagedRowsBeforeError: 6}, 1<<20)
		if err != nil || !bytes.Equal(got, pack(rows, false)) {
			t.Errorf("%s: err %v, %d rows", c.name, err, len(got)/5)
		}
	}
}

// Some TIFF writers code runs of no pixels, which T.6 does not have.
// With KeepEmptyRuns the rows are those libtiff 4.5.1 decodes: a row that
// starts with two empty runs, a next row whose pass steps over them, and
// a vertical code that ends a run where it began.
func TestKeepEmptyRuns(t *testing.T) {
	data := []byte{0x26, 0xa1, 0xb9, 0x7e, 0x24, 0x7e, 0x73, 0x97, 0xd6, 0x00, 0x20, 0x02}
	p := Params{K: -1, Columns: 8, Rows: 4, BlackIs1: true, KeepEmptyRuns: true}
	got, err := Decode(data, p, 4)
	if want := []byte{0b00110000, 0b01100000, 0b00000110, 0b00111110}; err != nil || !bytes.Equal(got, want) {
		t.Errorf("Decode = %08b, %v; want %08b", got, err, want)
	}
	p.KeepEmptyRuns = false
	if got, err := Decode(data, p, 4); !errors.Is(err, ErrFormat) {
		t.Errorf("without KeepEmptyRuns: %08b, %v; want ErrFormat", got, err)
	}
}

// DecodeMMR reads just the rows it is asked for, black as 1, and the end code
// if there is one.
func TestDecodeMMR(t *testing.T) {
	// 8 x 3: a white row twice (V0), then white 0, black 8.
	const rows = "1" + "1" + "001" + "00110101" + "000101"
	const eofb = "000000000001" + "000000000001"
	pack := func(bits string) (out []byte) {
		for i, c := range bits {
			if i%8 == 0 {
				out = append(out, 0)
			}
			out[i/8] |= byte(c-'0') << (7 - i%8)
		}
		return out
	}
	for _, end := range []string{"", eofb} {
		data := pack(rows + end)
		out, used, err := DecodeMMR(append(data, 0xAB, 0xCD), 8, 3)
		if err != nil || !bytes.Equal(out, []byte{0, 0, 0xFF}) || used != len(data) {
			t.Errorf("end %q: %x, %d of %d bytes, %v", end, out, used, len(data), err)
		}
	}
	for name, c := range map[string]struct {
		data          []byte
		columns, rows int
		good          int // rows, of a byte each
	}{
		"cut short":  {pack(rows)[:1], 8, 3, 2},
		"ends early": {pack("11" + eofb), 8, 3, 2},
		"damaged":    {pack("1" + "0000000001"), 8, 3, 1},
		"no data":    {nil, 8, 1, 0},
		"no columns": {pack(rows), 0, 3, 0},
		"no rows":    {pack(rows), 8, 0, 0},
		"too wide":   {pack(rows), MaxColumns + 1, 3, 0},
	} {
		if out, _, err := DecodeMMR(c.data, c.columns, c.rows); !errors.Is(err, ErrFormat) || len(out) != c.good {
			t.Errorf("%s: %x, %v", name, out, err)
		}
	}
}
