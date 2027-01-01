package buffer

import (
	"bytes"
	"io"
	"math/rand/v2"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// check verifies the tree's invariants.
func check(t *testing.T, n *node) {
	t.Helper()
	var rec func(n *node) (int8, int, int)
	rec = func(n *node) (int8, int, int) {
		if n == nil {
			return 0, 0, 0
		}
		if len(n.p.data) == 0 {
			t.Fatal("empty piece")
		}
		if len(n.p.data) > maxPiece {
			t.Fatalf("piece of %d bytes", len(n.p.data))
		}
		if c := bytes.Count(n.p.data, nl); c != n.p.nl {
			t.Fatalf("piece nl %d, want %d", n.p.nl, c)
		}
		hl, sl, nll := rec(n.left)
		hr, sr, nlr := rec(n.right)
		if d := hl - hr; d > 1 || d < -1 {
			t.Fatalf("unbalanced: %d vs %d", hl, hr)
		}
		h := max(hl, hr) + 1
		if h != n.h || n.size != sl+len(n.p.data)+sr || n.nl != nll+n.p.nl+nlr {
			t.Fatal("bad node totals")
		}
		return h, n.size, n.nl
	}
	rec(n)
}

func lineStarts(b []byte) []int {
	ls := []int{0}
	for i, c := range b {
		if c == '\n' {
			ls = append(ls, i+1)
		}
	}
	return ls
}

// compare checks every read method of s against the model text.
func compare(t *testing.T, s Snapshot, want []byte, r *rand.Rand) {
	t.Helper()
	check(t, s.root)
	if got := s.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("text %q, want %q", got, want)
	}
	if s.Len() != len(want) {
		t.Fatalf("Len %d, want %d", s.Len(), len(want))
	}
	ls := lineStarts(want)
	if s.LineCount() != len(ls) {
		t.Fatalf("LineCount %d, want %d", s.LineCount(), len(ls))
	}
	for i, st := range ls {
		if got := s.LineStart(i); got != st {
			t.Fatalf("LineStart(%d) = %d, want %d", i, got, st)
		}
		end := len(want)
		if i+1 < len(ls) {
			end = ls[i+1] - 1
			if s.LineEndFull(i) != ls[i+1] {
				t.Fatalf("LineEndFull(%d)", i)
			}
			if end > st && want[end-1] == '\r' {
				end--
			}
		}
		if got := s.LineEnd(i); got != end {
			t.Fatalf("LineEnd(%d) = %d, want %d", i, got, end)
		}
	}
	for k := 0; k < 10; k++ {
		off := r.IntN(len(want) + 1)
		line := bytes.Count(want[:off], nl)
		if got := s.LineOf(off); got != line {
			t.Fatalf("LineOf(%d) = %d, want %d", off, got, line)
		}
		p := s.Pos(off)
		if p.Line != line || p.Col != off-ls[line] {
			t.Fatalf("Pos(%d) = %v", off, p)
		}
		if p.Col <= s.LineEnd(line)-ls[line] && s.Offset(p) != off {
			t.Fatalf("Offset(Pos(%d)) = %d", off, s.Offset(p))
		}
		if off < len(want) && s.ByteAt(off) != want[off] {
			t.Fatalf("ByteAt(%d)", off)
		}
		r1, n1 := s.RuneAt(off)
		r2, n2 := utf8.DecodeRune(want[off:])
		if off == len(want) {
			n2 = 0
		}
		if r1 != r2 || n1 != n2 {
			t.Fatalf("RuneAt(%d) = %q %d, want %q %d", off, r1, n1, r2, n2)
		}
		r1, n1 = s.RuneBefore(off)
		r2, n2 = utf8.DecodeLastRune(want[:off])
		if r1 != r2 || n1 != n2 {
			t.Fatalf("RuneBefore(%d)", off)
		}
		end := off + r.IntN(len(want)-off+1)
		if got := s.Slice(off, end); !bytes.Equal(got, want[off:end]) {
			t.Fatalf("Slice(%d, %d)", off, end)
		}
		var cat []byte
		for c := range s.Chunks(off, end) {
			cat = append(cat, c...)
		}
		if !bytes.Equal(cat, want[off:end]) {
			t.Fatalf("Chunks(%d, %d)", off, end)
		}
		var back [][]byte
		for c := range s.ChunksBackward(off, end) {
			back = append(back, c)
		}
		cat = cat[:0]
		for i := len(back) - 1; i >= 0; i-- {
			cat = append(cat, back[i]...)
		}
		if !bytes.Equal(cat, want[off:end]) {
			t.Fatalf("ChunksBackward(%d, %d)", off, end)
		}
		if end > off {
			sep := want[off:min(end, off+1+r.IntN(4))]
			from := r.IntN(off + 1)
			wi := bytes.Index(want[from:], sep)
			if wi >= 0 {
				wi += from
			}
			if got := s.Index(sep, from); got != wi {
				t.Fatalf("Index(%q, %d) = %d, want %d", sep, from, got, wi)
			}
			before := off + r.IntN(len(want)-off+1)
			if got, w := s.LastIndex(sep, before), bytes.LastIndex(want[:before], sep); got != w {
				t.Fatalf("LastIndex(%q, %d) = %d, want %d", sep, before, got, w)
			}
		}
		buf := make([]byte, r.IntN(20))
		n, err := s.ReadAt(buf, int64(off))
		wn := min(len(buf), len(want)-off)
		if n != wn || !bytes.Equal(buf[:n], want[off:off+n]) || (n < len(buf)) != (err == io.EOF) {
			t.Fatalf("ReadAt(%d, %d) = %d, %v", len(buf), off, n, err)
		}
		for _, u := range []Unit{Runes, UTF16} {
			pu := s.PosUnits(off, u)
			o := s.OffsetUnits(pu, u)
			if o != off && off <= s.LineEnd(line) && runeBoundary(want[ls[line]:], off-ls[line]) {
				t.Fatalf("OffsetUnits(PosUnits(%d, %d)) = %d", off, u, o)
			}
		}
	}
	rd := s.NewReader(0)
	all, err := io.ReadAll(rd)
	if err != nil || !bytes.Equal(all, want) {
		t.Fatal("Reader")
	}
	rd.Seek(0, io.SeekStart)
	var rs []rune
	for {
		c, _, err := rd.ReadRune()
		if err != nil {
			break
		}
		rs = append(rs, c)
	}
	if string(rs) != string([]rune(string(want))) {
		t.Fatal("ReadRune")
	}
}

// runeBoundary reports whether decoding b rune by rune stops at i.
func runeBoundary(b []byte, i int) bool {
	j := 0
	for j < i {
		_, n := utf8.DecodeRune(b[j:])
		j += n
	}
	return j == i
}

var alphabet = []string{"a", "b", "\n", "\r\n", "é", "😀", " ", "xyz", "\r", "\xff"}

func randText(r *rand.Rand, n int) []byte {
	var b []byte
	for i := 0; i < n; i++ {
		b = append(b, alphabet[r.IntN(len(alphabet))]...)
	}
	return b
}

type modelMark struct {
	m   *Mark
	off int
}

func modelAdjust(off int, bias Bias, c Change) int {
	end := c.Off + c.Removed
	switch {
	case off < c.Off:
		return off
	case off >= end && off > c.Off:
		return off + c.Inserted - c.Removed
	}
	if bias == After {
		return c.Off + c.Inserted
	}
	return c.Off
}

func TestRandom(t *testing.T) {
	defer func(m, a int) { maxPiece, addBlock = m, a }(maxPiece, addBlock)
	for seed := uint64(0); seed < 60; seed++ {
		maxPiece = []int{3, 7, 64, 4 << 10}[seed%4]
		// Small add blocks start new blocks and give longer inserts
		// their own allocation often.
		addBlock = []int{8, 13, 40, 64 << 10, 64 << 10}[seed%5]
		r := rand.New(rand.NewPCG(seed, 1))
		init := randText(r, r.IntN(40))
		b := New(bytes.Clone(init))
		b.MergeTyping = seed%2 == 0
		model := bytes.Clone(init)
		type snap struct {
			s    Snapshot
			text []byte
		}
		var snaps []snap
		var marks []modelMark
		var watched []Change
		b.Watch(func(c Change) { watched = append(watched, c) })
		// WatchEdits sees one batch per edit call, holding the same
		// changes as Watch, once all of them are made.
		var batches [][]Change
		var batchLen int
		b.WatchEdits(func(cs []Change) {
			batches = append(batches, slices.Clone(cs))
			batchLen = b.Len()
		})
		for i := 0; i < 400; i++ {
			before := b.Bytes()
			watched = watched[:0]
			batches = batches[:0]
			switch op := r.IntN(12); {
			case op < 4:
				off := r.IntN(len(model) + 1)
				txt := randText(r, r.IntN(5))
				b.Insert(off, txt)
				model = append(model[:off:off], append(txt, model[off:]...)...)
			case op < 6 && len(model) > 0:
				off := r.IntN(len(model))
				n := r.IntN(len(model) - off + 1)
				b.Delete(off, n)
				model = append(model[:off:off], model[off+n:]...)
			case op < 7:
				off := r.IntN(len(model) + 1)
				n := r.IntN(len(model) - off + 1)
				txt := randText(r, r.IntN(5))
				b.Replace(off, n, txt)
				model = append(model[:off:off], append(txt, model[off+n:]...)...)
			case op < 8:
				// Multi-edit.
				var edits []Edit
				pos := 0
				for pos <= len(model) && len(edits) < 4 {
					off := pos + r.IntN(len(model)-pos+1)
					n := r.IntN(len(model) - off + 1)
					n = min(n, 3)
					edits = append(edits, Edit{off, n, randText(r, r.IntN(3))})
					pos = off + n + 1
				}
				r.Shuffle(len(edits), func(i, j int) { edits[i], edits[j] = edits[j], edits[i] })
				if err := b.Apply(edits); err != nil {
					t.Fatal(err)
				}
				// Build model from sorted edits.
				sorted := append([]Edit(nil), edits...)
				for i := range sorted {
					for j := i + 1; j < len(sorted); j++ {
						if sorted[j].Off < sorted[i].Off {
							sorted[i], sorted[j] = sorted[j], sorted[i]
						}
					}
				}
				var out []byte
				last := 0
				for _, e := range sorted {
					out = append(out, model[last:e.Off]...)
					out = append(out, e.Text...)
					last = e.Off + e.Len
				}
				model = append(out, model[last:]...)
			case op < 9:
				if b.Undo() != nil {
					model = b.Bytes()
				}
			case op < 10:
				if b.Redo() != nil {
					model = b.Bytes()
				}
			case op < 11:
				b.Seal()
				if r.IntN(3) == 0 {
					marks = append(marks, modelMark{b.NewMark(r.IntN(len(model)+1), Bias(r.IntN(2))), 0})
					marks[len(marks)-1].off = marks[len(marks)-1].m.Offset()
				}
			default:
				snaps = append(snaps, snap{b.Snapshot(), bytes.Clone(model)})
			}
			if !bytes.Equal(b.Bytes(), model) {
				t.Fatalf("seed %d op %d: text %q, want %q", seed, i, b.Bytes(), model)
			}
			switch {
			case len(watched) == 0 && len(batches) != 0,
				len(watched) > 0 && (len(batches) != 1 || !slices.Equal(batches[0], watched) || batchLen != len(model)):
				t.Fatalf("seed %d op %d: batches %v, want one of %v", seed, i, batches, watched)
			}
			// Replaying the watched changes on the old text must give the
			// new one, and marks must follow them.
			replay := before
			for _, c := range watched {
				// Line fields are checked for single changes, where the
				// inserted bytes are known (the model's).
				if len(watched) == 1 && (c.Line != bytes.Count(replay[:c.Off], nl) || c.RemovedLines != bytes.Count(replay[c.Off:c.Off+c.Removed], nl) ||
					c.InsertedLines != bytes.Count(model[c.Off:c.Off+c.Inserted], nl)) {
					t.Fatalf("seed %d op %d: change lines %+v", seed, i, c)
				}
				replay = append(replay[:c.Off:c.Off], append(make([]byte, c.Inserted), replay[c.Off+c.Removed:]...)...)
				for k := range marks {
					marks[k].off = modelAdjust(marks[k].off, marks[k].m.Bias(), c)
				}
			}
			if len(replay) != len(model) {
				t.Fatalf("seed %d op %d: changes give length %d, want %d", seed, i, len(replay), len(model))
			}
			for _, m := range marks {
				if m.m.Offset() != m.off {
					t.Fatalf("seed %d op %d: mark %d, want %d", seed, i, m.m.Offset(), m.off)
				}
			}
			if i%37 == 0 {
				compare(t, b.Snapshot(), model, r)
			}
		}
		compare(t, b.Snapshot(), model, r)
		for _, s := range snaps {
			compare(t, s.s, s.text, r)
		}
		// Undo everything gives the initial text; redo everything gives
		// the final text.
		for b.Redo() != nil {
		}
		final := b.Bytes()
		for b.Undo() != nil {
		}
		if !bytes.Equal(b.Bytes(), init) && b.UndoLimit == 0 {
			t.Fatalf("seed %d: undo all gives %q, want %q", seed, b.Bytes(), init)
		}
		for b.Redo() != nil {
		}
		if !bytes.Equal(b.Bytes(), final) {
			t.Fatalf("seed %d: redo all gives %q, want %q", seed, b.Bytes(), final)
		}
	}
}

func TestUndoMergeTyping(t *testing.T) {
	b := NewString("")
	b.MergeTyping = true
	for i, c := range "hello" {
		b.InsertString(i, string(c))
	}
	b.InsertString(5, " ")
	b.Seal()
	b.InsertString(6, "world")
	if b.String() != "hello world" {
		t.Fatal(b.String())
	}
	cs := b.Undo()
	if b.String() != "hello " || len(cs) != 1 || cs[0] != (Change{Off: 6, Removed: 5}) {
		t.Fatalf("%q %+v", b.String(), cs)
	}
	b.Undo()
	if b.String() != "" {
		t.Fatalf("%q", b.String())
	}
	b.Redo()
	b.Redo()
	// Backspace run.
	for i := 0; i < 3; i++ {
		b.Delete(b.Len()-1, 1)
	}
	if b.String() != "hello wo" {
		t.Fatal(b.String())
	}
	b.Undo()
	if b.String() != "hello world" {
		t.Fatal(b.String())
	}
	// A newline breaks the run.
	b.InsertString(11, "!")
	b.InsertString(12, "\n")
	b.InsertString(13, "x")
	b.Undo()
	if b.String() != "hello world!\n" {
		t.Fatalf("%q", b.String())
	}
}

func TestGroupAndLimit(t *testing.T) {
	b := NewString("abc")
	b.Group(func() {
		b.InsertString(0, "1")
		b.Group(func() { b.InsertString(0, "2") })
		b.Delete(2, 1)
	})
	if b.String() != "21bc" {
		t.Fatal(b.String())
	}
	cs := b.Undo()
	if b.String() != "abc" || len(cs) != 3 {
		t.Fatalf("%q %v", b.String(), cs)
	}
	if b.Undo() != nil {
		t.Fatal("undo past start")
	}
	b.UndoLimit = 2
	for i := 0; i < 5; i++ {
		b.InsertString(0, "x")
	}
	n := 0
	for b.Undo() != nil {
		n++
	}
	if n != 2 || b.String() != "xxxabc" {
		t.Fatal(n, b.String())
	}
}

func TestApplyOverlap(t *testing.T) {
	b := NewString("abcdef")
	if err := b.Apply([]Edit{{Off: 1, Len: 2}, {Off: 2, Len: 1}}); err != ErrOverlap {
		t.Fatal(err)
	}
	if err := b.Apply([]Edit{{Off: 4, Len: 1, Text: []byte("E")}, {Off: 0, Len: 0, Text: []byte(">")}, {Off: 0, Len: 0, Text: []byte(">")}}); err != nil {
		t.Fatal(err)
	}
	if b.String() != ">>abcdEf" {
		t.Fatal(b.String())
	}
}

func TestMarks(t *testing.T) {
	b := NewString("hello world")
	cur := b.NewMark(5, After)
	sel := b.NewMark(5, Before)
	b.InsertString(5, ",")
	if cur.Offset() != 6 || sel.Offset() != 5 {
		t.Fatal(cur.Offset(), sel.Offset())
	}
	b.Delete(3, 5) // "hel" + "orld"
	if cur.Offset() != 3 || sel.Offset() != 3 {
		t.Fatal(cur.Offset(), sel.Offset())
	}
	b.Undo()
	if cur.Offset() != 8 || sel.Offset() != 3 {
		// Undo reinserts 5 bytes at 3: After moves past them, Before stays.
		t.Fatal(cur.Offset(), sel.Offset())
	}
	sel.Remove()
	b.InsertString(0, "xx")
	if sel.Offset() != 3 || cur.Offset() != 10 {
		t.Fatal(sel.Offset(), cur.Offset())
	}
}

func TestSnapshotIsolation(t *testing.T) {
	b := NewString("one\ntwo\n")
	s := b.Snapshot()
	b.InsertString(4, "TWO ")
	b.Delete(0, 4)
	if s.String() != "one\ntwo\n" || b.String() != "TWO two\n" {
		t.Fatal(s.String(), b.String())
	}
	if s.Version() == b.Version() {
		t.Fatal("version unchanged")
	}
}

func TestLines(t *testing.T) {
	s := NewString("a\r\nbb\n\nccc").Snapshot()
	want := []string{"a", "bb", "", "ccc"}
	if s.LineCount() != 4 {
		t.Fatal(s.LineCount())
	}
	for i, w := range want {
		if string(s.Line(i)) != w {
			t.Fatalf("line %d = %q", i, s.Line(i))
		}
	}
	for i, l := range s.LinesIn(1, 10) {
		if string(l) != want[i] {
			t.Fatal(i, string(l))
		}
	}
	if s.Offset(Pos{0, 99}) != 1 || s.Offset(Pos{9, 0}) != s.Len() || s.Offset(Pos{-1, 3}) != 0 {
		t.Fatal("Offset clamping")
	}
	var z Snapshot
	if z.LineCount() != 1 || z.Len() != 0 || z.LineEnd(0) != 0 || z.String() != "" {
		t.Fatal("zero snapshot")
	}
	var zb Buffer
	zb.InsertString(0, "ok")
	if zb.String() != "ok" {
		t.Fatal("zero buffer")
	}
}

func TestUnits(t *testing.T) {
	s := NewString("x\na😀é b").Snapshot()
	off := strings.Index(s.String(), " ")
	if p := s.PosUnits(off, Runes); p != (Pos{1, 3}) {
		t.Fatal(p)
	}
	if p := s.PosUnits(off, UTF16); p != (Pos{1, 4}) {
		t.Fatal(p)
	}
	if o := s.OffsetUnits(Pos{1, 4}, UTF16); o != off {
		t.Fatal(o)
	}
	// Inside the surrogate pair rounds down.
	if o := s.OffsetUnits(Pos{1, 2}, UTF16); o != 3 {
		t.Fatal(o)
	}
}

func TestRegexpReader(t *testing.T) {
	defer func(m int) { maxPiece = m }(maxPiece)
	maxPiece = 2
	b := NewString("the quick brown fox")
	b.InsertString(4, "very ")
	loc := regexp.MustCompile(`b\w+n`).FindReaderIndex(b.NewReader(0))
	if loc == nil || b.String()[loc[0]:loc[1]] != "brown" {
		t.Fatal(loc)
	}
}

func TestBigText(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 50000; i++ {
		sb.WriteString("line of text number something\n")
	}
	text := sb.String()
	b := NewString(text)
	check(t, b.cur.root)
	if b.LineCount() != 50001 {
		t.Fatal(b.LineCount())
	}
	r := rand.New(rand.NewPCG(1, 2))
	model := []byte(text)
	for i := 0; i < 300; i++ {
		off := r.IntN(len(model) + 1)
		b.InsertString(off, "ab\n")
		model = append(model[:off:off], append([]byte("ab\n"), model[off:]...)...)
	}
	compare(t, b.Snapshot(), model, r)
}

func BenchmarkInsert(b *testing.B) {
	buf := New(bytes.Repeat([]byte("0123456789abcdef\n"), 1<<16))
	r := rand.New(rand.NewPCG(1, 2))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.InsertString(r.IntN(buf.Len()+1), "x")
	}
}

func BenchmarkLineStart(b *testing.B) {
	buf := New(bytes.Repeat([]byte("0123456789abcdef\n"), 1<<16))
	for i := 0; i < 1000; i++ {
		buf.InsertString(i*1000, "x")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf.LineStart(i % buf.LineCount())
	}
}

func FuzzEdits(f *testing.F) {
	f.Add([]byte("hello\nworld"), []byte{0, 3, 1, 2, 5, 9})
	f.Fuzz(func(t *testing.T, init, ops []byte) {
		defer func(m, a int) { maxPiece, addBlock = m, a }(maxPiece, addBlock)
		maxPiece, addBlock = 4, 12
		b := New(bytes.Clone(init))
		model := bytes.Clone(init)
		for len(ops) >= 3 {
			op, x, y := ops[0], int(ops[1]), int(ops[2])
			ops = ops[3:]
			switch op % 4 {
			case 0:
				off := x % (len(model) + 1)
				txt := []byte(alphabet[y%len(alphabet)])
				b.Insert(off, txt)
				model = append(model[:off:off], append(txt, model[off:]...)...)
			case 1:
				if len(model) == 0 {
					continue
				}
				off := x % len(model)
				n := y % (len(model) - off + 1)
				b.Delete(off, n)
				model = append(model[:off:off], model[off+n:]...)
			case 2:
				b.Undo()
				model = b.Bytes()
			case 3:
				b.Redo()
				model = b.Bytes()
			}
		}
		compare(t, b.Snapshot(), model, rand.New(rand.NewPCG(uint64(len(init)), 0)))
	})
}

// Apply validates every edit before it changes anything: an Off+Len that
// wraps around must not slip through and panic half way, leaving a group
// open.
func TestApplyOverflowIsAtomic(t *testing.T) {
	b := NewString("hello")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		b.Apply([]Edit{{Off: 0, Len: 1, Text: []byte("J")}, {Off: int(^uint(0) >> 1), Len: 2}})
	}()
	if b.String() != "hello" || b.depth != 0 {
		t.Errorf("text %q, depth %d after a rejected Apply", b.String(), b.depth)
	}
}

// TestSetTextFrees checks that the text of earlier SetText calls is
// freed once no undo step holds it (radui-go issue #115): the add area
// used to keep every text ever inserted.
func TestSetTextFrees(t *testing.T) {
	const size = 4 << 20
	b := New(nil)
	b.UndoLimit = 1
	heap := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	text := bytes.Repeat([]byte("0123456789abcde\n"), size/16)
	base := heap()
	for i := 0; i < 8; i++ {
		text[0] = byte('a' + i)
		b.SetText(text)
		b.InsertString(b.Len()/2, "typing")
		b.ClearHistory()
	}
	// The buffer holds one text (plus pieces and tree nodes), not 8.
	if got := heap() - min(base, heap()); got > 3*size {
		t.Fatalf("heap grew by %d bytes after 8 SetText of %d bytes", got, size)
	}
	if b.ByteAt(0) != 'h' || b.Len() != len(text)+6 {
		t.Fatal("text wrong after SetText")
	}
	runtime.KeepAlive(text)
}

// WatchEdits waits for the end of the outermost group, and stops after
// cancel.
func TestWatchEditsGroups(t *testing.T) {
	b := NewString("abc")
	var got [][]Change
	cancel := b.WatchEdits(func(cs []Change) { got = append(got, slices.Clone(cs)) })
	b.BeginGroup()
	b.InsertString(0, "x")
	b.BeginGroup()
	b.Delete(1, 1)
	b.EndGroup()
	if len(got) != 0 {
		t.Fatalf("called inside a group: %v", got)
	}
	b.EndGroup()
	if len(got) != 1 || len(got[0]) != 2 {
		t.Fatalf("group: %v", got)
	}
	b.Undo()
	if len(got) != 2 || len(got[1]) != 2 || got[1][0].Off != 1 || got[1][0].Inserted != 1 {
		t.Fatalf("undo: %v", got)
	}
	b.BeginGroup()
	b.EndGroup() // no changes: no call
	cancel()
	b.InsertString(0, "y")
	if len(got) != 2 {
		t.Fatalf("called after cancel: %v", got)
	}
}

func TestClean(t *testing.T) {
	check := func(b *Buffer, want bool) {
		t.Helper()
		if b.IsClean() != want {
			t.Fatalf("IsClean %v with %q, want %v", b.IsClean(), b, want)
		}
	}
	var zero Buffer
	check(&zero, true)
	zero.InsertString(0, "a")
	check(&zero, false)
	zero.Delete(0, 1)
	check(&zero, true)

	b := NewString("one")
	check(b, true)
	b.MergeTyping = true
	b.InsertString(3, "a")
	b.InsertString(4, "b")
	check(b, false)
	b.SetClean()
	b.InsertString(5, "c") // continues the run, but for the mark
	check(b, false)
	b.Undo()
	check(b, true)
	if b.String() != "oneab" {
		t.Fatalf("undo went past the mark, to %q", b)
	}
	b.Undo()
	check(b, false)
	b.Redo()
	check(b, true)
	b.Redo()
	check(b, false)
	b.Undo()
	b.Undo()
	b.InsertString(0, "x") // the marked state is out of reach
	for b.CanUndo() {
		check(b, false)
		b.Undo()
	}
	check(b, false)

	// In a group: half way is a state that undo skips, its end one that
	// redo comes back to.
	b = NewString("one")
	b.BeginGroup()
	b.InsertString(0, "1")
	b.SetClean()
	b.InsertString(0, "2")
	b.EndGroup()
	check(b, false)
	b.Undo()
	check(b, false)
	b.BeginGroup()
	b.InsertString(0, "1")
	b.SetClean()
	b.EndGroup()
	check(b, true)
	b.Undo()
	check(b, false)
	b.Redo()
	check(b, true)
	b.ClearHistory()
	check(b, true)
}

// The mark does not keep the text it was set on in memory, and a mark that
// is gone is not taken for the empty text.
func TestCleanFrees(t *testing.T) {
	b := New(bytes.Repeat([]byte("0123456789abcde\n"), 1<<16))
	b.SetClean()
	b.Snapshot().Len()
	b.SetText(nil)
	b.ClearHistory()
	for i := 0; b.clean.Value() != nil; i++ {
		if i == 100 {
			t.Fatal("the marked text is still in memory")
		}
		runtime.GC()
	}
	if b.IsClean() {
		t.Fatal("the empty text is clean, but another was marked")
	}
	b.SetClean()
	if !b.IsClean() {
		t.Fatal("the marked empty text is not clean")
	}
}
