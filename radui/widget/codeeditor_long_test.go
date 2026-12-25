package widget

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// longLine returns about n bytes of minified-looking code on one line.
func longLine(n int) string {
	var b strings.Builder
	for i := 0; b.Len() < n; i++ {
		b.WriteString("var a")
		b.WriteString(strconv.Itoa(i))
		b.WriteString("=function(b){return b+")
		b.WriteString(strconv.Itoa(i * 7 % 1000))
		b.WriteString("};")
	}
	return b.String()[:n]
}

// benchLongLine opens a 2 MB single-line file with the caret in the
// middle of the line, painted once.
func benchLongLine(b *testing.B) (*CodeEditor, *Root, *testHost) {
	c, r, h := newTestCode(b, longLine(2<<20))
	mid := c.Buffer().Len() / 2
	c.Select(mid, mid)
	r.Frame()
	r.Paint(h.Framebuffer())
	return c, r, h
}

// BenchmarkCodeEditorLongLineType types one character in the middle of
// a 2 MB line, then lays out and paints (radui-go issue #114).
func BenchmarkCodeEditorLongLineType(b *testing.B) {
	_, r, h := benchLongLine(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		typeText(r, "x")
		r.Frame()
		r.Paint(h.Framebuffer())
	}
}

// BenchmarkCodeEditorLongLineOpen opens a 2 MB single-line file and
// paints it once.
func BenchmarkCodeEditorLongLineOpen(b *testing.B) {
	src := longLine(2 << 20)
	for i := 0; i < b.N; i++ {
		c, r, h := newTestCode(b, src)
		r.Paint(h.Framebuffer())
		_ = c
	}
}

// BenchmarkCodeEditorLongLineCaret moves the caret one place in the
// middle of a 2 MB line, then lays out and paints (radui-go issue #114).
func BenchmarkCodeEditorLongLineCaret(b *testing.B) {
	_, r, h := benchLongLine(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		k := window.KeyLeft
		if i%2 == 1 {
			k = window.KeyRight
		}
		press(r, k, 0)
		r.Frame()
		r.Paint(h.Framebuffer())
	}
}

// mixedLine returns about n bytes on one line of code mixed with tabs,
// wide characters, combining marks, emoji and ligature-prone
// punctuation, from seed. With rtl it has Arabic words too.
func mixedLine(n int, seed int64, rtl bool) string {
	parts := []string{
		"var x=1;", "\t", "日本語", "e\u0301", "👍🏽", "👨\u200d👩\u200d👧", " ", "  ",
		"a.b", "3.14", "don't", "foo_bar", "=>", "!=", "===", "🇺🇸", "x\u0308",
		"(f)", "{a:[1,2]}", "/*c*/", "\"s\"", "0x1F", "αβγ", "ﬁ",
	}
	if rtl {
		parts = append(parts, "مرحبا", "שלום", "\u200f")
	}
	rnd := rand.New(rand.NewSource(seed))
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(parts[rnd.Intn(len(parts))])
	}
	return b.String()
}

// wholeLayout lays line out whole, as the editor does for short lines.
func wholeLayout(c *CodeEditor, line string) (*text.Layout, *codeRow) {
	disp, tabs := codeExpandTabs(line, c.tabWidth())
	return c.face().Layout(disp, text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight}), &codeRow{tabs: tabs}
}

// checkLongCarets compares the caret positions and hit testing of line
// 0, a long line laid out in chunks, with the line laid out whole.
func checkLongCarets(t *testing.T, c *CodeEditor, what string) {
	t.Helper()
	line := c.lineText(0)
	ref, tabs := wholeLayout(c, line)
	row := c.row(0)
	if row.pieces == nil || len(row.pieces) < 3 {
		t.Fatalf("%s: line of %d bytes not laid out in chunks (%d)", what, len(line), len(row.pieces))
	}
	if w, _, _ := ref.Caret(len(ref.Text)); math.Abs(w-row.width) > 0.01 {
		t.Errorf("%s: width %v, whole line %v", what, row.width, w)
	}
	xs := ref.LineCarets(0)
	car := row.carets()
	bad := 0
	ti, extra := 0, 0 // tabs before i and their extra display bytes, as toDisp counts
	for i, k := 0, 0; i <= len(line); k++ {
		for ti < len(tabs.tabs) && tabs.tabs[ti].src < i {
			extra += tabs.tabs[ti].extra
			ti++
		}
		d := i + extra
		want := xs[d]
		got := car(d)
		switch k % 499 {
		case 0:
			got = c.caretX(0, i) // through the editor's offset mapping
		case 1:
			got = row.caretAt(d)
		}
		if math.Abs(got-want) > 0.01 {
			if bad++; bad < 5 {
				t.Errorf("%s: caret x of %d = %v, whole line %v", what, i, got, want)
			}
		}
		// Hit testing a little right of the caret finds what the
		// whole line finds (Index reads the whole line: only some).
		if x := want + 0.3*c.cellW(); k%997 == 0 {
			if got, want := row.indexAt(x, 0), ref.Index(x, ref.Height/2); got != want {
				if bad++; bad < 5 {
					t.Errorf("%s: index at x %v = %d, whole line %d", what, x, got, want)
				}
			}
		}
		if i == len(line) {
			break
		}
		i += max(1, segment.FirstGrapheme(line[i:]))
	}
	if bad > 0 {
		t.Fatalf("%s: %d caret positions differ", what, bad)
	}
}

// TestCodeEditorLongLineCarets checks caret positions and hit testing
// in long lines laid out in chunks against the line laid out whole,
// before and after edits (radui-go issue #114).
func TestCodeEditorLongLineCarets(t *testing.T) {
	mixed, wide, ascii := 40000, 1500, 30000
	if smallRuns() {
		mixed, wide, ascii = 14000, 800, 14000 // still several chunks
	}
	cases := map[string]string{
		"mixed": mixedLine(mixed, 1, false),
		"wide":  strings.Repeat("日本語の文字列", wide), // no ASCII: cut every codeChunkMax bytes
		"ascii": longLine(ascii),
	}
	for name, src := range cases {
		c, r, _ := newTestCode(t, src+"\nshort line")
		checkLongCarets(t, c, name)
		rnd := rand.New(rand.NewSource(2))
		for k := 0; k < 6; k++ {
			p := c.snapOff(rnd.Intn(c.buf.LineEnd(0)))
			c.Select(p, p)
			typeText(r, []string{"x", "\t", "語", "=>", " "}[k%5])
			r.Frame()
			if k%2 == 1 {
				press(r, window.KeyBackspace, 0)
				r.Frame()
			}
			checkLongCarets(t, c, name+" edited")
		}
	}
}

// TestCodeEditorLongLineWork checks that typing in a 2 MB line lays out
// a chunk or two, not the line, and paints only the chunks in view.
func TestCodeEditorLongLineWork(t *testing.T) {
	c, r, h := newTestCode(t, longLine(2<<20))
	mid := c.Buffer().Len() / 2
	c.Select(mid, mid)
	r.Frame()
	r.Paint(h.Framebuffer())
	for i := 0; i < 20; i++ {
		lays, drawn := c.chunkLays, c.chunksDrawn
		typeText(r, "x")
		r.Frame()
		r.Paint(h.Framebuffer())
		if n := c.chunkLays - lays; n > 3 {
			t.Fatalf("keystroke %d laid out %d chunks", i, n)
		}
		if n := c.chunksDrawn - drawn; n > 4 {
			t.Fatalf("keystroke %d drew %d chunks", i, n)
		}
		press(r, window.KeyLeft, 0)
		lays = c.chunkLays
		press(r, window.KeyRight, 0)
		r.Frame()
		if n := c.chunkLays - lays; n > 0 {
			t.Fatalf("caret move %d laid out %d chunks", i, n)
		}
	}
	if s, _ := c.Selection(); s != mid+20 {
		t.Fatalf("caret at %d, want %d", s, mid+20)
	}
	if n := len(c.chunks); n > 2*len(c.row(0).pieces)+256 {
		t.Errorf("%d chunks cached for %d in use", n, len(c.row(0).pieces))
	}
}

// TestCodeEditorLongLinePaint checks that painting only the chunks in
// view draws the same pixels as painting them all.
func TestCodeEditorLongLinePaint(t *testing.T) {
	c, r, _ := newTestCode(t, mixedLine(60000, 3, true)+"\n"+longLine(50000)+"\nend")
	c.SetStyler(&copyStyler{})
	for _, x := range []float64{0, 3000, 151234.5, -1} {
		if x < 0 { // a chunk boundary in the middle of the view
			x = c.row(0).pieces[5].x - 250
		}
		c.ScrollTo(gfx.Point{X: x})
		c.Select(c.offsetAt(gfx.Point{X: 200, Y: 5}), c.offsetAt(gfx.Point{X: 200, Y: 5}))
		c.ScrollTo(gfx.Point{X: x})
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		c.noCull = false
		got := gfx.NewSurface(600, 400)
		drawn := c.chunksDrawn
		r.Paint(got)
		if n := c.chunksDrawn - drawn; n > 8 {
			t.Errorf("x %v: drew %d chunks", x, n)
		}
		c.noCull = true
		want := gfx.NewSurface(600, 400)
		r.Paint(want)
		if n, at := diffPixels(got, want); n > 0 {
			t.Fatalf("x %v: %d pixels differ from drawing every chunk, first at %s", x, n, at)
		}
	}
}

// TestCodeEditorLongLineNav checks moving by grapheme and word, word
// selection and columns in long lines against the buffer's own
// methods, which read the whole line.
func TestCodeEditorLongLineNav(t *testing.T) {
	steps := 3000
	if smallRuns() {
		steps = 600
	}
	for seed := int64(1); seed <= 3; seed++ {
		src := mixedLine(3*codeNavReach, seed, true) + "\n" + mixedLine(100, seed, true) + "\n" +
			strings.Repeat("abc", 3000) + "\n" + strings.Repeat("語", 3000)
		c := NewCodeEditor()
		c.SetText(src)
		snap := c.buf.Snapshot()
		rnd := rand.New(rand.NewSource(seed))
		for k := 0; k < steps; k++ {
			p := rnd.Intn(len(src) + 1)
			if k < 200 { // around the window's edges too
				p = codeNavReach + k - 100
			} else if ln := k % snap.LineCount(); k < 220 { // line ends (#115)
				p = snap.LineStart(ln)
				if k%2 == 1 {
					p = snap.LineEnd(ln)
				}
			}
			if got, want := c.nextGrapheme(p), snap.NextGrapheme(p); got != want {
				t.Fatalf("seed %d: nextGrapheme(%d) = %d, want %d", seed, p, got, want)
			}
			if got, want := c.prevGrapheme(p), snap.PrevGrapheme(p); got != want {
				t.Fatalf("seed %d: prevGrapheme(%d) = %d, want %d", seed, p, got, want)
			}
			if got, want := c.nextWord(p), snap.NextWordOptions(p, &words.Options); got != want {
				t.Fatalf("seed %d: nextWord(%d) = %d, want %d", seed, p, got, want)
			}
			if got, want := c.prevWord(p), snap.PrevWordOptions(p, &words.Options); got != want {
				t.Fatalf("seed %d: prevWord(%d) = %d, want %d", seed, p, got, want)
			}
			a, b := c.wordAt(p)
			if wa, wb := snap.WordAtOptions(p, &words.Options); a != wa || b != wb {
				t.Fatalf("seed %d: wordAt(%d) = %d,%d, want %d,%d", seed, p, a, b, wa, wb)
			}
			tw := 1 + k%4
			col := c.column(p, tw)
			if want := snap.Column(p, tw); col != want {
				t.Fatalf("seed %d: column(%d, %d) = %d, want %d", seed, p, tw, col, want)
			}
			ln := k % snap.LineCount()
			if got, want := c.offsetAtColumn(ln, col, tw), snap.OffsetAtColumn(ln, col, tw); got != want {
				t.Fatalf("seed %d: offsetAtColumn(%d, %d, %d) = %d, want %d", seed, ln, col, tw, got, want)
			}
		}
	}

	// Words and runs of spaces longer than the window: the answer lies
	// beyond the text read around the caret, so the window's edge must
	// not be taken for it (navAround's edge fallback). Every offset near
	// where one part meets the next (the answers that end at the
	// window's edge lie just before a long word), a stride elsewhere.
	big := strings.Repeat("ab1", 2000)
	parts := []string{"x=", big, "(y)", strings.Repeat(" ", 3000), "z+", big, "א", big, "\nq"}
	src := strings.Join(parts, "")
	var near []int
	at := 0
	for _, s := range parts {
		for p := max(0, at-8); p <= at+8; p++ {
			near = append(near, p)
		}
		at += len(s)
	}
	for p := 0; p <= len(src); p += 97 {
		near = append(near, p)
	}
	c := NewCodeEditor()
	c.SetText(src)
	snap := c.buf.Snapshot()
	for _, p := range near {
		p := c.snapOff(min(p, len(src)))
		if got, want := c.nextWord(p), snap.NextWordOptions(p, &words.Options); got != want {
			t.Fatalf("long words: nextWord(%d) = %d, want %d", p, got, want)
		}
		if got, want := c.prevWord(p), snap.PrevWordOptions(p, &words.Options); got != want {
			t.Fatalf("long words: prevWord(%d) = %d, want %d", p, got, want)
		}
		a, b := c.wordAt(p)
		if wa, wb := snap.WordAtOptions(p, &words.Options); a != wa || b != wb {
			t.Fatalf("long words: wordAt(%d) = %d,%d, want %d,%d", p, a, b, wa, wb)
		}
	}
}

// TestCodeEditorLongLineIME checks that the input method gets the text
// around the caret of a long line, not the whole line.
func TestCodeEditorLongLineIME(t *testing.T) {
	src := mixedLine(50000, 4, false)
	c, _, _ := newTestCode(t, src)
	for _, p := range []int{0, 7, 25000, len(src)} {
		p = c.snapOff(p)
		c.Select(p, p)
		sp := c.TextInputSpec()
		if len(sp.Surrounding) > 2*codeNavReach || len(sp.Surrounding) < codeNavReach-4 {
			t.Fatalf("caret %d: %d bytes of surrounding text", p, len(sp.Surrounding))
		}
		start := p - sp.Cursor
		if sp.Anchor != sp.Cursor || src[start:start+len(sp.Surrounding)] != sp.Surrounding {
			t.Fatalf("caret %d: surrounding text is not the text around the caret", p)
		}
	}
}

// wordStyler colours every word of a line, with a background on some
// and a wavy underline on others.
type wordStyler struct{ copyStyler }

func (s *wordStyler) StyleLine(i int, line string) []TextStyle {
	var st []TextStyle
	at := 0
	for w := range segment.Words(line) {
		if segment.IsWordLike(w) {
			ts := TextStyle{Start: at, End: at + len(w), Color: gfx.RGB(uint8(at*37), 90, 160)}
			switch at % 5 {
			case 1:
				ts.Background = gfx.RGB(230, 230, 200)
			case 2:
				ts.Wavy = gfx.RGB(220, 0, 0)
			case 3:
				ts.Underline = true
			}
			st = append(st, ts)
		}
		at += len(w)
	}
	return st
}

// TestCodeEditorLongLineStyled checks that a styled long line with a
// selection, painted in chunks, looks as it does laid out whole.
func TestCodeEditorLongLineStyled(t *testing.T) {
	src := mixedLine(20000, 5, false) + "\n" + longLine(20000)
	c, r, _ := newTestCode(t, src)
	c.SetStyler(&wordStyler{})
	r.Frame()
	for _, ln := range []int{0, 1} {
		row := c.row(ln)
		pc := row.pieces[4]
		x := pc.x - 250 // a chunk boundary in the middle of the view
		ls := c.buf.LineStart(ln)
		c.Select(ls+pc.at-40, ls+pc.at+30) // selected across it (no tabs before it in line 1)
		paint := func(whole bool) *gfx.Surface {
			c.noChunks = whole
			c.rows, c.pool, c.chunks = nil, nil, nil
			c.ScrollTo(gfx.Point{X: x})
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			s := gfx.NewSurface(600, 400)
			c.blinkOn = true // the caret shows in both
			r.Paint(s)
			return s
		}
		want := paint(true)
		got := paint(false)
		if n, at := diffPixels(got, want); n > 0 {
			t.Fatalf("line %d: %d pixels differ from the line laid out whole, first at %s", ln, n, at)
		}
	}
}

// Typing in a long line replaces a chunk per key; the chunks left
// behind are dropped after a fixed number, not a share of the line
// (radui-go #114 review S2).
func TestCodeEditorLongLineChunkTrim(t *testing.T) {
	c, r, h := newTestCode(t, longLine(300<<10))
	mid := c.Buffer().Len() / 2
	c.Select(mid, mid)
	r.Frame()
	r.Paint(h.Framebuffer())
	// Enough keys that the cache would be far over the limit if the chunks
	// left behind stayed: twice as far in a full run.
	keys := 2*codeChunkSlack + 100
	if smallRuns() {
		keys = codeChunkSlack + 100
	}
	worst := 0
	for i := 0; i < keys; i++ {
		typeText(r, "x")
		r.Frame()
		r.Paint(h.Framebuffer())
		live := map[string]bool{}
		for _, row := range c.rows {
			for _, p := range row.pieces {
				live[p.key] = true
			}
		}
		worst = max(worst, len(c.chunks)-len(live))
	}
	if worst > codeChunkSlack+1 {
		t.Fatalf("cache held %d chunks no row uses, want at most %d", worst, codeChunkSlack+1)
	}
	t.Logf("at most %d unused chunks", worst)
}
