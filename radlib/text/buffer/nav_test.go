package buffer

import (
	"math"
	"math/rand/v2"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radlib/unicode/width"
)

func TestGraphemes(t *testing.T) {
	// "e" + combining acute, a family emoji, CRLF, a flag.
	text := "é👨‍👩‍👧\r\n🇩🇪x"
	s := NewString(text).Snapshot()
	var stops []int
	for off := 0; off < s.Len(); {
		off = s.NextGrapheme(off)
		stops = append(stops, off)
	}
	want := []int{3, 3 + 18, 3 + 18 + 2, 3 + 18 + 2 + 8, len(text)}
	if len(stops) != len(want) {
		t.Fatalf("stops %v, want %v", stops, want)
	}
	for i := range want {
		if stops[i] != want[i] {
			t.Fatalf("stops %v, want %v", stops, want)
		}
	}
	var back []int
	for off := s.Len(); off > 0; {
		off = s.PrevGrapheme(off)
		back = append(back, off)
	}
	wantBack := []int{3 + 18 + 2 + 8, 3 + 18 + 2, 3 + 18, 3, 0}
	for i := range wantBack {
		if back[i] != wantBack[i] {
			t.Fatalf("back %v, want %v", back, wantBack)
		}
	}
	// Between CR and LF.
	if got := s.PrevGrapheme(22); got != 21 {
		t.Fatal(got)
	}
	if got := s.NextGrapheme(22); got != 23 {
		t.Fatal(got)
	}
}

func TestWords(t *testing.T) {
	s := NewString("foo(bar)  baz\n  qux").Snapshot()
	var fwd []int
	for off := 0; off < s.Len(); {
		off = s.NextWord(off)
		fwd = append(fwd, off)
	}
	want := []int{3, 7, 13, 14, 19}
	if len(fwd) != len(want) {
		t.Fatalf("%v", fwd)
	}
	for i := range want {
		if fwd[i] != want[i] {
			t.Fatalf("%v, want %v", fwd, want)
		}
	}
	var back []int
	for off := s.Len(); off > 0; {
		off = s.PrevWord(off)
		back = append(back, off)
	}
	wantBack := []int{16, 14, 13, 10, 4, 0}
	for i := range wantBack {
		if i >= len(back) || back[i] != wantBack[i] {
			t.Fatalf("%v, want %v", back, wantBack)
		}
	}
	for _, c := range []struct{ off, a, b int }{
		{0, 0, 3}, {1, 0, 3}, {3, 0, 3}, {4, 4, 7}, {8, 8, 8}, {10, 10, 13}, {13, 10, 13}, {14, 14, 14},
	} {
		a, b := s.WordAt(c.off)
		if a != c.a || b != c.b {
			t.Errorf("WordAt(%d) = %d, %d, want %d, %d", c.off, a, b, c.a, c.b)
		}
	}
}

func TestColumn(t *testing.T) {
	s := NewString("a\tb漢字😀x\n\tz").Snapshot()
	cases := []struct{ off, col int }{
		{0, 0}, {1, 1}, {2, 4}, {3, 5}, {6, 7}, {9, 9}, {13, 11},
	}
	for _, c := range cases {
		if got := s.Column(c.off, 4); got != c.col {
			t.Errorf("Column(%d) = %d, want %d", c.off, got, c.col)
		}
		if got := s.OffsetAtColumn(0, c.col, 4); got != c.off {
			t.Errorf("OffsetAtColumn(%d) = %d, want %d", c.col, got, c.off)
		}
	}
	// Inside the tab: columns 1..3 round to the nearer edge.
	if s.OffsetAtColumn(0, 2, 4) != 1 || s.OffsetAtColumn(0, 3, 4) != 2 {
		t.Error("tab rounding")
	}
	if got := s.OffsetAtColumn(0, 99, 4); got != 14 {
		t.Error(got)
	}
	if got := s.Column(16, 0); got != 8 {
		t.Error(got)
	}
}

// Reference versions of the cursor-movement helpers: segment the whole
// line, as they did before they read only a window of a long line.

func refLine(s Snapshot, off int) (line, st, end int, text []byte) {
	line, st, end = s.lineBounds(off)
	return line, st, end, s.Slice(st, end)
}

func refNextGrapheme(s Snapshot, off int) int {
	line, st, end, text := refLine(s, off)
	if off >= end {
		return s.LineEndFull(line)
	}
	pos := 0
	for g := range segment.Graphemes(text) {
		pos += len(g)
		if st+pos > off {
			return st + pos
		}
	}
	return end
}

func refPrevGrapheme(s Snapshot, off int) int {
	line, st, end, text := refLine(s, off)
	if off == st {
		if line == 0 {
			return 0
		}
		return s.LineEnd(line - 1)
	}
	if off > end {
		return end
	}
	pos, last := 0, 0
	for g := range segment.Graphemes(text[:off-st]) {
		last = pos
		pos += len(g)
	}
	return st + last
}

func refNextWord(s Snapshot, off int) int {
	line, st, end, text := refLine(s, off)
	if off >= end {
		return s.LineEndFull(line)
	}
	pos := 0
	for w := range segment.Words(text) {
		pos += len(w)
		if st+pos > off && segment.IsWordLike(w) {
			return st + pos
		}
	}
	return end
}

func refPrevWord(s Snapshot, off int) int {
	line, st, end, text := refLine(s, off)
	if off == st {
		if line == 0 {
			return 0
		}
		return s.LineEnd(line - 1)
	}
	off = min(off, end)
	pos, found := 0, 0
	for w := range segment.Words(text[:off-st]) {
		if segment.IsWordLike(w) {
			found = pos
		}
		pos += len(w)
	}
	return st + found
}

func refWordAt(s Snapshot, off int) (int, int) {
	_, st, _, text := refLine(s, off)
	pos := 0
	start, end := off, off
	for w := range segment.Words(text) {
		a, b := st+pos, st+pos+len(w)
		pos += len(w)
		if a > off {
			break
		}
		if !segment.IsWordLike(w) {
			continue
		}
		if off < b {
			return a, b
		}
		if off == b {
			start, end = a, b
		}
	}
	return start, end
}

func refColumn(s Snapshot, off, tw int) int {
	_, st, end, text := refLine(s, off)
	col := 0
	for g := range segment.Graphemes(text[:min(off, end)-st]) {
		if len(g) == 1 && g[0] == '\t' {
			col += tw - col%tw
			continue
		}
		col += width.Cluster(g)
	}
	return col
}

func refOffsetAtColumn(s Snapshot, line, col, tw int) int {
	st, end := s.LineStart(line), s.LineEnd(line)
	c, pos := 0, 0
	for g := range segment.Graphemes(s.Slice(st, end)) {
		if c >= col {
			break
		}
		var w int
		if len(g) == 1 && g[0] == '\t' {
			w = tw - c%tw
		} else {
			w = width.Cluster(g)
		}
		if c+w > col {
			if col-c > c+w-col {
				pos += len(g)
			}
			break
		}
		c += w
		pos += len(g)
	}
	return st + pos
}

// navTokens make up the random lines of TestNavWindow: ASCII words,
// spaces and punctuation, combining marks, ZWJ emoji, regional
// indicator flags, Hangul, Arabic, a Devanagari conjunct (GB9c),
// numbers with separators (WB11/12), tabs and a lone CR.
var navTokens = []string{
	"a", "bc", "x1", "_", " ", "  ", "(", ")", "{", ".", ",", ":", ";", "'", "\"", "=", "+",
	"1", "23", "3.5", "é", "́", "‍", "👨‍👩‍👧", "👍🏽", "🇩", "🇪", "🇩🇪",
	"가", "각", "عربي", "क्ष", "\t", "\r", "日本", "ｶ", " ", "⁠",
}

// TestNavWindow checks that the cursor-movement helpers, which read a
// window around the offset in a long line (radui-go issue #115), give
// the same answers as segmenting the whole line, at every offset.
func TestNavWindow(t *testing.T) {
	defer func(l, r int) { navLine, navReach = l, r }(navLine, navReach)
	for seed := uint64(0); seed < 40; seed++ {
		navLine, navReach = []int{0, 4, 16, 1024}[seed%4], []int{1, 3, 8, 256}[seed%4]
		r := rand.New(rand.NewPCG(seed, 7))
		var sb strings.Builder
		for sb.Len() < 600 {
			switch k := r.IntN(100); {
			case k < 2:
				sb.WriteString("\n")
			case k < 3:
				sb.WriteString("\r\n")
			case k < 40: // runs of plain code-like text
				sb.WriteString(navTokens[r.IntN(18)])
			default:
				sb.WriteString(navTokens[r.IntN(len(navTokens))])
			}
		}
		s := NewString(sb.String()).Snapshot()
		for off := 0; off <= s.Len(); off++ {
			check := func(name string, got, want int) {
				t.Helper()
				if got != want {
					t.Fatalf("seed %d: %s(%d) = %d, want %d in %q", seed, name, off, got, want, sb.String())
				}
			}
			check("NextGrapheme", s.NextGrapheme(off), refNextGrapheme(s, off))
			check("PrevGrapheme", s.PrevGrapheme(off), refPrevGrapheme(s, off))
			check("NextWord", s.NextWord(off), refNextWord(s, off))
			check("PrevWord", s.PrevWord(off), refPrevWord(s, off))
			a, b := s.WordAt(off)
			ra, rb := refWordAt(s, off)
			check("WordAt start", a, ra)
			check("WordAt end", b, rb)
			for _, tw := range []int{1, 4} {
				check("Column", s.Column(off, tw), refColumn(s, off, tw))
			}
		}
		for line := 0; line < s.LineCount(); line++ {
			for col := 0; col < 80; col += 1 + col/8 {
				if got, want := s.OffsetAtColumn(line, col, 4), refOffsetAtColumn(s, line, col, 4); got != want {
					t.Fatalf("seed %d: OffsetAtColumn(%d, %d) = %d, want %d", seed, line, col, got, want)
				}
			}
		}
	}
}

// TestNavLongLineLocal checks that moving in a long line reads only
// around the offset: the answers stay right in a line of megabytes,
// and Column on ASCII text needs no segmenting (see BenchmarkNav).
func TestNavLongLineLocal(t *testing.T) {
	line := strings.Repeat("foo(bar, baz) + qux; ", 100000)
	s := NewString(line + "\nnext").Snapshot()
	mid := len(line)/2 + 1 // inside "foo"
	if got := s.NextWord(mid); got != mid+2 {
		t.Fatalf("NextWord = %d, want %d", got, mid+2)
	}
	if got := s.PrevWord(mid); got != mid-1 {
		t.Fatalf("PrevWord = %d, want %d", got, mid-1)
	}
	if got := s.NextGrapheme(mid); got != mid+1 {
		t.Fatal(got)
	}
	if a, b := s.WordAt(mid); a != mid-1 || b != mid+2 {
		t.Fatal(a, b)
	}
	if got := s.Column(len(line), 4); got != len(line) {
		t.Fatal(got)
	}
	if got := s.OffsetAtColumn(0, 1000, 4); got != 1000 {
		t.Fatal(got)
	}
}

// BenchmarkNav moves by grapheme and word and finds columns in the
// middle and near the end of a 2 MB line.
func BenchmarkNav(b *testing.B) {
	line := strings.Repeat("foo(bar, baz) + qux; ", 100000)
	s := NewString(line).Snapshot()
	mid := len(line) / 2
	b.Run("NextGrapheme", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.NextGrapheme(mid)
		}
	})
	b.Run("PrevWord", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.PrevWord(mid)
		}
	})
	b.Run("Column", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.Column(len(line)-1, 4)
		}
	})
	b.Run("OffsetAtColumn", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			s.OffsetAtColumn(0, 100, 4)
		}
	})
}

// TestColumnLongCluster checks Column and OffsetAtColumn where grapheme
// clusters run over many chunks (a cluster of hundreds of combining
// marks), the case where clusters carries text from chunk to chunk.
func TestColumnLongCluster(t *testing.T) {
	defer func(m int) { maxPiece = m }(maxPiece)
	maxPiece = 5
	acute := string(rune(0x301))
	lines := []string{"ab" + strings.Repeat(acute, 300) + "\tc" + string(rune(0x65e5)) + strings.Repeat(acute, 7) + "d" + acute + "e"}
	r := rand.New(rand.NewPCG(3, 9))
	for range 20 {
		var sb strings.Builder
		for sb.Len() < 200 {
			sb.WriteString(navTokens[r.IntN(len(navTokens))])
		}
		lines = append(lines, sb.String())
	}
	for _, line := range lines {
		b := New(nil)
		// Small inserts make small pieces, cut inside runes.
		for i := 0; i < len(line); i += 3 {
			b.InsertString(b.Len(), line[i:min(i+3, len(line))])
		}
		s := b.Snapshot()
		for off := 0; off <= s.Len(); off++ {
			if got, want := s.Column(off, 4), refColumn(s, off, 4); got != want {
				t.Fatalf("Column(%d) = %d, want %d in %q", off, got, want, line)
			}
		}
		for col := 0; col < 200; col++ {
			if got, want := s.OffsetAtColumn(0, col, 4), refOffsetAtColumn(s, 0, col, 4); got != want {
				t.Fatalf("OffsetAtColumn(%d) = %d, want %d in %q", col, got, want, line)
			}
		}
	}
}

// BenchmarkColumnLongCluster finds the column after a 1 MB grapheme
// cluster; it took time quadratic in the cluster's length when each
// chunk segmented the whole carried cluster again.
func BenchmarkColumnLongCluster(b *testing.B) {
	line := "a" + strings.Repeat(string(rune(0x301)), 1<<19)
	s := NewString(line).Snapshot()
	for i := 0; i < b.N; i++ {
		s.Column(len(line), 4)
	}
}

// With a dictionary the word movements stop at Thai words, from inside a
// word too, and in a long line as in a short one.
func TestNavWordsDictionary(t *testing.T) {
	o := &segment.Options{Dictionary: dict.Default()}
	const line = "(a) ภาษาไทย (b)\nไทย"
	w1 := strings.Index(line, "ภาษา")
	w2 := w1 + len("ภาษา")
	end := w2 + len("ไทย")
	for _, long := range []bool{false, true} {
		pad := ""
		if long {
			pad = strings.Repeat("(x) ", 1000)
		}
		p := len(pad)
		s := NewString(pad + strings.Replace(line, "\n", " "+pad+"\n", 1)).Snapshot()
		for _, c := range []struct{ off, next, prev, a, b int }{
			{w1, w2, 1, w1, w2},
			{w1 + 3, w2, w1, w1, w2},
			{w2, end, w1, w2, end},
			{w2 + 3, end, w2, w2, end},
			{end, end + 3, w2, w2, end},
		} {
			if got := s.NextWordOptions(p+c.off, o); got != p+c.next {
				t.Errorf("long %v: NextWordOptions(%d) = %d, want %d", long, c.off, got-p, c.next)
			}
			if got := s.PrevWordOptions(p+c.off, o); got != p+c.prev {
				t.Errorf("long %v: PrevWordOptions(%d) = %d, want %d", long, c.off, got-p, c.prev)
			}
			if a, b := s.WordAtOptions(p+c.off, o); a != p+c.a || b != p+c.b {
				t.Errorf("long %v: WordAtOptions(%d) = %d, %d, want %d, %d", long, c.off, a-p, b-p, c.a, c.b)
			}
		}
	}
}

// TestGraphemeUnits checks the columns counted in grapheme clusters against
// segmenting each line as a whole: every offset gives the column of the
// cluster it is in, and every column the cluster's start.
func TestGraphemeUnits(t *testing.T) {
	check := func(t *testing.T, s Snapshot) {
		t.Helper()
		for line := range s.LineCount() {
			off, col := s.LineStart(line), 0
			for g := range segment.Graphemes(s.Line(line)) {
				p := Pos{line, col}
				if got := s.OffsetUnits(p, Graphemes); got != off {
					t.Fatalf("OffsetUnits(%v) = %d, want %d (%q)", p, got, off, g)
				}
				for j := range len(g) {
					if got := s.PosUnits(off+j, Graphemes); got != p {
						t.Fatalf("PosUnits(%d) = %v, want %v (%q)", off+j, got, p, g)
					}
				}
				off += len(g)
				col++
			}
			for o := off; o < s.LineEndFull(line); o++ { // the line's end, and inside CR LF
				if got := s.PosUnits(o, Graphemes); got != (Pos{line, col}) {
					t.Fatalf("PosUnits(%d) = %v at the end of line %d, want column %d", o, got, line, col)
				}
			}
			for _, past := range []int{col, col + 1, math.MaxInt} {
				if got := s.OffsetUnits(Pos{line, past}, Graphemes); got != off {
					t.Fatalf("OffsetUnits(%d:%d) = %d, want the line's end %d", line, past, got, off)
				}
			}
			for _, before := range []int{-1, math.MinInt} {
				if got := s.OffsetUnits(Pos{line, before}, Graphemes); got != s.LineStart(line) {
					t.Fatalf("OffsetUnits(%d:%d) = %d, want the line's start", line, before, got)
				}
			}
		}
	}

	s := NewString("one\r\nabe\u0301👨‍👩‍👧\t世界\n\n\xff\xe4\xb8x\rz\r").Snapshot()
	check(t, s)
	if got := s.PosUnits(s.Index([]byte("界"), 0), Graphemes); got != (Pos{1, 6}) {
		t.Fatalf("column of 界: %v, want {1 6}", got)
	}
	if a, b := s.PosUnits(-5, Graphemes), s.PosUnits(math.MaxInt, Graphemes); a != (Pos{}) || b != s.PosUnits(s.Len(), Graphemes) {
		t.Fatalf("offsets outside the text: %v, %v", a, b)
	}
	if a, b := s.OffsetUnits(Pos{-1, 3}, Graphemes), s.OffsetUnits(Pos{99, 0}, Graphemes); a != 0 || b != s.Len() {
		t.Fatalf("lines outside the text: %d, %d", a, b)
	}
	check(t, Snapshot{})

	// Text in many small pieces, so that clusters cross from one to the next.
	r := rand.New(rand.NewPCG(7, 39))
	parts := []string{"a", "bc def", "\u0301", "👩", "\u200d", "🚀", "🇫", "🇷", "世", "\t", "\r", "\n", "\r\n", "ก\u0e33", "\xe4", "\xb8"}
	for range 40 {
		b := NewString("")
		for range 40 {
			b.InsertString(r.IntN(b.Len()+1), parts[r.IntN(len(parts))])
		}
		check(t, b.Snapshot())
	}
}
