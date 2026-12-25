package docsync

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// server is a reference LSP server's copy of a document: UTF-16 text,
// changed by content changes as the protocol says.
type server struct{ text []uint16 }

// encode is what a server receives for b: encoding/json sends each
// invalid UTF-8 byte as U+FFFD.
func encode(b []byte) []uint16 {
	var rs []rune
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		rs = append(rs, r)
		b = b[n:]
	}
	return utf16.Encode(rs)
}

// index finds p in the server's text: lines end at LF, CRLF or CR, and a
// character past the line's content means its end.
func (s *server) index(p Position) int {
	t := s.text
	i := 0
	for l := uint32(0); l < p.Line; l++ {
		for i < len(t) && t[i] != '\n' && t[i] != '\r' {
			i++
		}
		if i == len(t) {
			return len(t)
		}
		if t[i] == '\r' && i+1 < len(t) && t[i+1] == '\n' {
			i++
		}
		i++
	}
	end := i
	for end < len(t) && t[end] != '\n' && t[end] != '\r' {
		end++
	}
	return min(i+int(p.Character), end)
}

func (s *server) apply(cs []Change) {
	for _, c := range cs {
		nt := encode([]byte(c.Text))
		if c.Range == nil {
			s.text = nt
			continue
		}
		a, b := s.index(c.Range.Start), s.index(c.Range.End)
		if b < a {
			panic("range ends before it starts")
		}
		s.text = slices.Concat(s.text[:a], nt, s.text[b:])
	}
}

var pieces = []string{"a", "b", "z", " ", "\n", "\r", "\r\n", "é", "日", "😀", "\xff", "\t", "\xe2", "\x82\xac", "€"}

func randText(r *rand.Rand, n int) []byte {
	var b []byte
	for range n {
		b = append(b, pieces[r.IntN(len(pieces))]...)
	}
	return b
}

// boundary returns a random offset of b's text at a character start.
func boundary(r *rand.Rand, b *buffer.Buffer) int {
	off := r.IntN(b.Len() + 1)
	if r.IntN(5) == 0 {
		return off // inside a character now and then
	}
	for off > 0 && off < b.Len() && !utf8.RuneStart(b.ByteAt(off)) {
		off--
	}
	return off
}

// The server's copy always equals the buffer, over random edits, groups,
// undo, redo and SetText, with and without lone CRs, whenever changes
// are sent; and MapOffset agrees with a buffer mark.
func TestModel(t *testing.T) {
	for seed := uint64(0); seed < 300; seed++ {
		runModel(t, seed, 7)
	}
}

// FuzzSync runs the model with fuzzed seeds.
func FuzzSync(f *testing.F) {
	f.Add(uint64(1), uint64(2))
	f.Add(uint64(15), uint64(7))
	f.Fuzz(func(t *testing.T, seed, stream uint64) { runModel(t, seed, stream) })
}

func runModel(t *testing.T, seed, stream uint64) {
	t.Helper()
	{
		r := rand.New(rand.NewPCG(seed, stream))
		b := buffer.New(randText(r, r.IntN(20)))
		b.MergeTyping = seed%2 == 0
		d := New(b.Snapshot(), 1, Options{Full: seed%17 == 0, MaxHistory: 40, MaxPending: 30 + int(seed%50)})
		b.WatchEdits(func(cs []buffer.Change) { d.Edit(cs, b.Snapshot()) })
		srv := &server{text: encode(b.Bytes())}
		type mark struct {
			m       *buffer.Mark
			version int32
			off     int
		}
		var marks []mark
		for i := range 200 {
			switch op := r.IntN(14); {
			case op < 5:
				b.Insert(boundary(r, b), randText(r, 1+r.IntN(3)))
			case op < 7 && b.Len() > 0:
				x, y := boundary(r, b), boundary(r, b)
				b.Delete(min(x, y), max(x, y)-min(x, y))
			case op < 8:
				x, y := boundary(r, b), boundary(r, b)
				b.Replace(min(x, y), max(x, y)-min(x, y), randText(r, r.IntN(3)))
			case op < 9:
				var es []buffer.Edit
				pos := 0
				for range 1 + r.IntN(4) {
					if pos > b.Len() {
						break
					}
					x := pos + r.IntN(b.Len()-pos+1)
					for x < b.Len() && !utf8.RuneStart(b.ByteAt(x)) {
						x++
					}
					y := x + r.IntN(min(4, b.Len()-x)+1)
					for y < b.Len() && !utf8.RuneStart(b.ByteAt(y)) {
						y++
					}
					es = append(es, buffer.Edit{Off: x, Len: y - x, Text: randText(r, r.IntN(3))})
					pos = y + 1
				}
				r.Shuffle(len(es), func(i, j int) { es[i], es[j] = es[j], es[i] })
				if err := b.Apply(es); err != nil {
					t.Fatal(err)
				}
			case op < 10:
				b.Undo()
			case op < 11:
				b.Redo()
			case op < 12:
				b.Group(func() {
					for range 1 + r.IntN(3) {
						b.Insert(boundary(r, b), randText(r, 1))
						if b.Len() > 0 && r.IntN(2) == 0 {
							x := boundary(r, b)
							y := x
							if x < b.Len() {
								_, n := utf8.DecodeRune(b.Slice(x, min(x+4, b.Len())))
								y = x + n
							}
							b.Delete(x, y-x)
						}
					}
				})
			case op < 13:
				if r.IntN(10) == 0 {
					b.SetText(randText(r, r.IntN(10)))
				} else {
					off := boundary(r, b)
					marks = append(marks, mark{b.NewMark(off, buffer.Bias(r.IntN(2))), d.Version(), off})
				}
			default:
				if v, cs, ok := d.Take(d.Version() - int32(r.IntN(3))); ok {
					srv.apply(cs)
					if want, _ := d.At(v); want == nil || !slices.Equal(srv.text, encode(want.Snapshot().Bytes())) {
						t.Fatalf("seed %d op %d: server has %q at version %d", seed, i, string(utf16.Decode(srv.text)), v)
					}
				}
			}
		}
		if _, cs, ok := d.Take(d.Version()); ok {
			srv.apply(cs)
		}
		if !slices.Equal(srv.text, encode(b.Bytes())) {
			t.Fatalf("seed %d: server has %q, buffer %q", seed, string(utf16.Decode(srv.text)), b.Bytes())
		}
		if d.Sent() != d.Version() {
			t.Fatalf("seed %d: sent %d, version %d", seed, d.Sent(), d.Version())
		}
		for _, m := range marks {
			got, ok := d.MapOffset(m.version, m.off, m.m.Bias())
			if ok != (d.Version()-m.version <= 40) {
				t.Fatalf("seed %d: MapOffset from %d at %d: ok %v", seed, m.version, d.Version(), ok)
			}
			if ok && got != m.m.Offset() {
				t.Fatalf("seed %d: MapOffset(%d, %d) = %d, mark at %d", seed, m.version, m.off, got, m.m.Offset())
			}
			if !ok {
				continue
			}
			// Mapping through a version in between gives the same offset.
			mid := m.version + (d.Version()-m.version)/2
			o1, ok1 := d.MapOffsetTo(m.version, mid, m.off, m.m.Bias())
			o2, ok2 := d.MapOffset(mid, o1, m.m.Bias())
			if !ok1 || !ok2 || o2 != got {
				t.Fatalf("seed %d: MapOffsetTo(%d, %d, %d) = %d %v, then %d %v; want %d", seed, m.version, mid, m.off, o1, ok1, o2, ok2, got)
			}
			if _, ok := d.MapOffsetTo(m.version, m.version-1, m.off, m.m.Bias()); ok {
				t.Fatalf("seed %d: MapOffsetTo backwards is ok", seed)
			}
		}
	}
}

func TestPositions(t *testing.T) {
	for _, c := range []struct {
		text string
		off  int
		pos  Position
	}{
		{"ab\ncd", 4, Position{1, 1}},
		{"a😀b", 5, Position{0, 3}},    // the emoji is two UTF-16 units
		{"a\xffb", 2, Position{0, 2}}, // an invalid byte is one
		{"ab\r\ncd", 2, Position{0, 2}},
		{"ab\r\ncd", 3, Position{0, 2}}, // inside the line break: end of the line
		{"ab\r\ncd", 4, Position{1, 0}},
		{"ab\rcd\ref", 4, Position{1, 1}}, // lone CRs end lines
		{"ab\rcd\ref", 7, Position{2, 1}},
		{"é", 2, Position{0, 1}},
	} {
		b := buffer.NewString(c.text)
		s := b.Snapshot()
		tx := NewText(s, countLoneCR(s, 0, s.Len()) > 0)
		if got := tx.Pos(c.off); got != c.pos {
			t.Errorf("Pos(%q, %d) = %v, want %v", c.text, c.off, got, c.pos)
		}
		back := tx.Offset(c.pos)
		want := c.off
		if c.text == "ab\r\ncd" && c.off == 3 {
			want = 2
		}
		if back != want {
			t.Errorf("Offset(%q, %v) = %d, want %d", c.text, c.pos, back, want)
		}
	}
	tx := NewText(buffer.NewString("ab\r\ncd\n😀").Snapshot(), false)
	for _, c := range []struct {
		p   Position
		off int
	}{
		{Position{0, 99}, 2}, // past the content: before the CR
		{Position{9, 0}, 11}, // past the last line: the end
		{Position{2, 1}, 7},  // inside the surrogate pair: its start
		{Position{2, 2}, 11}, //
		{Position{1, 2}, 6},  //
	} {
		if got := tx.Offset(c.p); got != c.off {
			t.Errorf("Offset(%v) = %d, want %d", c.p, got, c.off)
		}
	}
}

// Folded changes stand for the versions before them, and Take after a
// fold returns a version newer than asked for.
func TestFold(t *testing.T) {
	b := buffer.NewString("")
	d := New(b.Snapshot(), 1, Options{MaxPending: 3})
	b.WatchEdits(func(cs []buffer.Change) { d.Edit(cs, b.Snapshot()) })
	for range 5 {
		b.InsertString(b.Len(), "x")
	}
	v, cs, ok := d.Take(2)
	if !ok || v != 5 || len(cs) != 1 || cs[0].Range != nil || cs[0].Text != "xxxx" {
		t.Fatalf("Take = %d %+v %v", v, cs, ok)
	}
	v, cs, ok = d.Take(6)
	if !ok || v != 6 || len(cs) != 1 || cs[0].Range == nil || cs[0].Text != "x" {
		t.Fatalf("second Take = %d %+v %v", v, cs, ok)
	}
	if _, _, ok := d.Take(6); ok {
		t.Error("third Take found changes")
	}
}

// TestMapRange checks that a mapped range still holds the same text and
// agrees with marks, and some cases by hand.
func TestMapRange(t *testing.T) {
	for seed := range uint64(200) {
		r := rand.New(rand.NewPCG(seed, 9))
		b := buffer.NewString("hello world\nsecond line\nthird\n")
		d := New(b.Snapshot(), 1, Options{MaxHistory: 100})
		stop := b.WatchEdits(func(cs []buffer.Change) { d.Edit(cs, b.Snapshot()) })
		start := r.IntN(b.Len())
		end := start + r.IntN(b.Len()-start+1)
		want := string(b.Bytes()[start:end])
		ms, me := b.NewMark(start, buffer.After), b.NewMark(end, buffer.Before)
		if start == end {
			// An empty range is a point: it may land anywhere text was
			// inserted at it.
			ms, me = b.NewMark(start, buffer.Before), b.NewMark(start, buffer.After)
		}
		for range 1 + r.IntN(4) {
			off := r.IntN(b.Len() + 1)
			n := r.IntN(min(3, b.Len()-off) + 1)
			b.Replace(off, n, []byte("xy"[:r.IntN(3)]))
		}
		stop()
		s, e, ok := d.MapRange(1, start, end)
		if ok && start == end && (s != e || s < ms.Offset() || s > me.Offset()) {
			t.Fatalf("seed %d: point %d -> [%d,%d), marks %d %d", seed, start, s, e, ms.Offset(), me.Offset())
		}
		if ok && start < end && (string(b.Bytes()[s:e]) != want || s != ms.Offset() || e != me.Offset()) {
			t.Fatalf("seed %d: [%d,%d) -> [%d,%d) %q, want %q at [%d,%d)", seed, start, end, s, e, b.Bytes()[s:e], want, ms.Offset(), me.Offset())
		}
	}
	b := buffer.NewString("abcdef")
	d := New(b.Snapshot(), 1, Options{MaxHistory: 10})
	b.WatchEdits(func(cs []buffer.Change) { d.Edit(cs, b.Snapshot()) })
	b.InsertString(2, "X")  // at the start of [2,4): before it
	b.InsertString(5, "Y")  // at its end (now [3,5)): after it
	b.InsertString(0, "ZZ") // before it
	if s, e, ok := d.MapRange(1, 2, 4); !ok || s != 5 || e != 7 {
		t.Errorf("MapRange = %d %d %v", s, e, ok)
	}
	if _, _, ok := d.MapRange(1, 1, 3); ok {
		t.Error("a range with an insert inside it mapped")
	}
	if s, e, ok := d.MapRange(1, 2, 2); !ok || s != 5 || e != 5 {
		t.Errorf("empty range: %d %d %v", s, e, ok)
	}
}

// Many changes in one long line cost the changes and the line, not their
// product: each change's position is not found by reading the line from
// its start. Past MaxPending the whole text goes at once.
func TestEditLongLine(t *testing.T) {
	const n, step = 5000, 20
	line := strings.Repeat(`{"a":1,"b":2},------`, n)
	for _, max := range []int{2 * n, n / 2} {
		b := buffer.NewString(line)
		d := New(b.Snapshot(), 1, Options{MaxPending: max})
		b.WatchEdits(func(cs []buffer.Change) { d.Edit(cs, b.Snapshot()) })
		edits := make([]buffer.Edit, n)
		for i := range edits {
			edits[i] = buffer.Edit{Off: i*step + 1, Len: 3, Text: []byte(`"é"`)}
		}
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		if err := b.Apply(edits); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&m1)
		if got := (m1.TotalAlloc - m0.TotalAlloc) >> 20; got > 40 {
			t.Errorf("MaxPending %d: %d changes to a %d byte line allocated %d MB", max, n, len(line), got)
		}
		_, cs, ok := d.Take(2)
		if max < n {
			if !ok || len(cs) != 1 || cs[0].Range != nil || cs[0].Text != b.Snapshot().String() {
				t.Errorf("MaxPending %d: %d changes, want the whole text", max, len(cs))
			}
		} else if !ok || len(cs) != n || cs[n-1].Range.Start.Character != uint32((n-1)*step+1) {
			t.Errorf("MaxPending %d: %d changes, last %+v", max, len(cs), cs[len(cs)-1])
		}
	}
}
