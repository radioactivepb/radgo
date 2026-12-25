package widget

import (
	"fmt"
	"math"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/bidi"
	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// bigFile returns about size bytes of Go-like code in lines of about
// size/lines bytes each (radui-go issue #115).
func bigFile(lines, size int) string {
	var b strings.Builder
	b.Grow(size + 64)
	per := size / lines
	for i := 0; i < lines; i++ {
		start := b.Len()
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, "func f%d(x int) int {", i)
		case 1:
			fmt.Fprintf(&b, "\treturn x * %d // comment", i)
		case 2:
			b.WriteString("}")
		default:
			b.WriteString("\t// ")
		}
		for b.Len()-start < per-1 {
			b.WriteByte("abcdefgh ij"[(b.Len()-start)%11])
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// bigCases are the inputs of the #115 benchmarks: a 10 MB file of
// 200,000 lines and a 5 MB file that is one line.
var bigCases = []struct {
	name string
	src  func() string
}{
	{"file10MB", func() string { return bigFile(200000, 10<<20) }},
	{"line5MB", func() string { return longLine(5 << 20) }},
}

// bigSrc caches the generated inputs across sub-benchmarks.
var bigSrc = map[string]string{}

func bigInput(name string, f func() string) string {
	if s, ok := bigSrc[name]; ok {
		return s
	}
	s := f()
	bigSrc[name] = s
	return s
}

func benchFrame(b testing.TB, r *Root, h *testHost) {
	if err := r.Frame(); err != nil {
		if b == nil {
			panic(err)
		}
		b.Fatal(err)
	}
	r.Paint(h.Framebuffer())
}

// BenchmarkCodeEditorBig measures opening, scrolling, typing, deleting
// and select-all-then-delete in a large file and in one very long line
// (radui-go issue #115). Each step ends with a frame and a paint.
func BenchmarkCodeEditorBig(b *testing.B) {
	for _, bc := range bigCases {
		b.Run(bc.name, func(b *testing.B) {
			src := bigInput(bc.name, bc.src)
			b.Run("open", func(b *testing.B) {
				// A new editor each time, as a buffer keeps the text of
				// every SetText (its add buffer only grows).
				b.SetBytes(int64(len(src)))
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					_, r, h := newTestCode(b, src)
					r.Paint(h.Framebuffer())
				}
			})
			b.Run("scroll", func(b *testing.B) {
				c, r, h := newTestCode(b, src)
				benchFrame(b, r, h)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					// A page further each time, wrapping at the end; a
					// long line scrolls sideways.
					o := c.Offset()
					if c.Buffer().LineCount() > 1 {
						o.Y += c.Bounds().H
						if o.Y > c.s.content.H-c.Bounds().H {
							o.Y = 0
						}
					} else {
						o.X += c.Bounds().W
						if o.X > c.s.content.W-c.Bounds().W {
							o.X = 0
						}
					}
					c.ScrollTo(o)
					benchFrame(b, r, h)
				}
			})
			for _, at := range []string{"start", "mid", "end"} {
				pos := func(c *CodeEditor) int {
					n := c.Buffer().Len()
					switch at {
					case "start":
						return 0
					case "mid":
						return c.snapOff(n / 2)
					}
					return n
				}
				b.Run("insert-"+at, func(b *testing.B) {
					c, r, h := newTestCode(b, src)
					p := pos(c)
					c.Select(p, p)
					benchFrame(b, r, h)
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						typeText(r, "x")
						benchFrame(b, r, h)
					}
				})
				b.Run("delete-"+at, func(b *testing.B) {
					c, r, h := newTestCode(b, src)
					p := pos(c)
					if p == 0 {
						p = 1 // Backspace needs a byte before the caret
					}
					c.Select(p, p)
					benchFrame(b, r, h)
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						// Type one byte and take it back, so the text
						// stays the same size.
						typeText(r, "x")
						press(r, window.KeyBackspace, 0)
						benchFrame(b, r, h)
					}
				})
			}
			b.Run("selectall-delete", func(b *testing.B) {
				c, r, h := newTestCode(b, src)
				benchFrame(b, r, h)
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					press(r, window.KeyA, window.ModPrimary)
					press(r, window.KeyDelete, 0)
					benchFrame(b, r, h)
					b.StopTimer()
					c.Undo()
					c.ScrollTo(gfx.Point{})
					benchFrame(b, r, h)
					b.StartTimer()
				}
			})
		})
	}
}

// wavyMatches is a MatchStyler that also puts a wavy underline under
// the matches of odd length.
type wavyMatches struct{ *MatchStyler }

func (w wavyMatches) StyleLine(i int, line string) []TextStyle {
	st := w.MatchStyler.StyleLine(i, line)
	for k := range st {
		if (st[k].End-st[k].Start)%2 == 1 {
			st[k].Wavy = gfx.RGB(255, 0, 0)
		}
	}
	return st
}

// checkLongRow compares line ln's cached row, kept up to date by edits,
// with the line laid out afresh: the same chunks at the same places.
func checkLongRow(t *testing.T, c *CodeEditor, ln int, what string) {
	t.Helper()
	got := c.row(ln)
	disp, _ := codeExpandTabs(c.lineText(ln), c.tabWidth())
	styles, _ := c.lineStyles(ln, c.lineText(ln))
	want := c.longRow(disp, styles, c.face())
	if !slices.Equal(got.marks, want.marks) {
		t.Fatalf("%s: marks %v, afresh %v", what, got.marks, want.marks)
	}
	if len(got.pieces) != len(want.pieces) {
		t.Fatalf("%s: %d chunks, laid out afresh %d", what, len(got.pieces), len(want.pieces))
	}
	for k, p := range got.pieces {
		w := want.pieces[k]
		if p.at != w.at || p.key != w.key || math.Abs(p.x-w.x) > 0.01 {
			t.Fatalf("%s: chunk %d at %d x %v (%d bytes), afresh at %d x %v (%d bytes)",
				what, k, p.at, p.x, len(p.key), w.at, w.x, len(w.key))
		}
	}
	if math.Abs(got.width-want.width) > 0.01 || got.asc != want.asc || got.h != want.h {
		t.Fatalf("%s: width %v asc %v h %v, afresh %v %v %v", what, got.width, got.asc, got.h, want.width, want.asc, want.h)
	}
	if cols := int(math.Ceil(want.width / c.cellW())); c.maxCols < cols {
		t.Fatalf("%s: maxCols %d, line has %d", what, c.maxCols, cols)
	}
}

// TestCodeEditorLongLinePatch makes random edits in long lines and
// checks that the row, laid out again only around each edit, matches
// the line laid out afresh (radui-go issue #115), and that the whole
// line was not laid out again.
func TestCodeEditorLongLinePatch(t *testing.T) {
	ins := []string{"x", "語", "\u0301", "=>", "abc def", "👍🏽", " ", strings.Repeat("q", 5000), "a(b)", "\t", "+", ")"}
	// Every edit lays the whole line out afresh to compare: shorter lines
	// under the race detector, still many chunks each.
	n := 60000
	if smallRuns() {
		n = 20000
	}
	for name, src := range map[string]string{
		"ascii":  longLine(n),
		"mixed":  strings.ReplaceAll(mixedLine(n, 5, true), "\t", " "),
		"wide":   strings.Repeat("日本語の文字列", n/20),
		"styled": longLine(n),
	} {
		c, r, h := newTestCode(t, "first\n"+src+"\nlast")
		if name == "styled" {
			// Matches that an edit can grow, shrink, join or split, and
			// a wavy mark, which belongs to the row.
			c.SetStyler(wavyMatches{&MatchStyler{Pattern: regexp.MustCompile(`q+|ret|a\(b|x[^;]*;`)}})
		}
		const ln = 1
		c.row(ln)
		rnd := rand.New(rand.NewSource(7))
		full := 0
		for k := 0; k < 120; k++ {
			ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
			p := ls + rnd.Intn(le-ls+1)
			switch rnd.Intn(6) {
			case 0:
				p = ls
			case 1:
				p = le
			case 2, 3: // at or next to a chunk boundary
				pc := c.row(ln).pieces
				p = ls + pc[rnd.Intn(len(pc))].at + rnd.Intn(3) - 1
			}
			p = c.snapOff(p)
			lays := c.longLays
			s := ins[rnd.Intn(len(ins))]
			switch k % 4 {
			case 0, 1:
				c.Replace(p, p, s)
			case 2:
				q := c.snapOff(min(le, p+rnd.Intn(3000)))
				c.Replace(p, q, "")
			default:
				// Typing, Backspace and undo through the keyboard.
				c.Select(p, p)
				typeText(r, s)
				press(r, window.KeyBackspace, 0)
				if k%8 == 3 {
					press(r, window.KeyZ, window.ModPrimary)
				}
			}
			if strings.Contains(c.lineText(ln), "\t") {
				// A tab: laid out whole from now on; take it out.
				c.SetText(strings.ReplaceAll(c.Text(), "\t", ""))
				c.row(ln)
				continue
			}
			c.row(ln)
			if c.longLays != lays {
				full++
			}
			checkLongRow(t, c, ln, fmt.Sprintf("%s edit %d", name, k))
			if k%16 == 0 {
				benchFrame(nil, r, h)
			}
		}
		// Line ends, wide text and tabs force a few whole layouts; most
		// edits must not.
		t.Logf("%s: %d whole layouts", name, full)
		if full > 12 {
			t.Errorf("%s: %d of 120 edits laid the line out whole", name, full)
		}
	}
}

// TestCodeEditorLongLineWorkEnds checks that typing and deleting at the
// start, middle and end of a long line lays out only chunks near the
// edit, never the whole line.
func TestCodeEditorLongLineWorkEnds(t *testing.T) {
	c, r, h := newTestCode(t, longLine(1<<20))
	for _, p := range []int{0, c.buf.Len() / 2, c.buf.Len()} {
		c.Select(p, p)
		benchFrame(nil, r, h)
		lays, chunks := c.longLays, c.chunkLays
		for i := 0; i < 10; i++ {
			typeText(r, "xy")
			press(r, window.KeyBackspace, 0)
			benchFrame(nil, r, h)
		}
		press(r, window.KeyZ, window.ModPrimary)
		benchFrame(nil, r, h)
		if c.longLays != lays {
			t.Errorf("caret at %d: the line was laid out whole %d times", p, c.longLays-lays)
		}
		if n := c.chunkLays - chunks; n > 40 {
			t.Errorf("caret at %d: %d chunks laid out for 10 keystrokes", p, n)
		}
	}
	checkLongRow(t, c, 0, "after typing")
	// Only about the chunks in view keep their layouts.
	benchFrame(nil, r, h)
	benchFrame(nil, r, h)
	held := 0
	for _, p := range c.row(0).pieces {
		if p.lay != nil {
			held++
		}
	}
	if n := len(c.row(0).pieces); held > codeLaidMax || len(c.laidOut) > codeLaidMax || n < 4*codeLaidMax {
		t.Errorf("%d chunks of %d hold a layout (%d listed)", held, n, len(c.laidOut))
	}
}

// TestCodeEditorLongLineOpenHeld checks that opening a long line, which
// lays out every chunk once for its metrics, does not keep all those
// layouts until a later paint trims them: the first frame would hold
// some 100 KB per chunk, hundreds of megabytes for a 5 MB line.
func TestCodeEditorLongLineOpenHeld(t *testing.T) {
	c, _, _ := newTestCode(t, longLine(1<<20))
	if n := len(c.row(0).pieces); n < 4*codeLaidMax {
		t.Fatalf("only %d chunks", n)
	}
	held := 0
	for _, p := range c.row(0).pieces {
		if p.lay != nil {
			held++
		}
	}
	if held > 2*codeLaidMax+1 || len(c.laidOut) > 2*codeLaidMax+1 {
		t.Errorf("after the first frame %d chunks hold a layout (%d listed)", held, len(c.laidOut))
	}
}

// TestCodeEditorChunkAdvance checks codeAdvance, the caret after a
// chunk's text, against Layout.Caret.
func TestCodeEditorChunkAdvance(t *testing.T) {
	c, _, _ := newTestCode(t, "")
	line := mixedLine(40000, 11, true) + "  \t "
	disp, _ := codeExpandTabs(line, 4)
	b := codeChunkBounds(disp)
	b = append(b, len(disp))
	for k := 0; k+1 < len(b); k++ {
		lay := c.face().Layout(disp[b[k]:b[k+1]], text.Options{Align: text.AlignLeft, Dir: bidi.LeftToRight})
		want, _, _ := lay.Caret(len(lay.Text))
		if got := codeAdvance(lay); math.Abs(got-want) > 1e-9 {
			t.Fatalf("chunk %d: advance %v, Caret %v", k, got, want)
		}
	}
}

// TestCodeEditorMeasure checks the width the editor keeps (maxCols)
// against every line's columns, after SetText and after edits.
func TestCodeEditorMeasure(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	parts := []string{"a", "\t", "語", "e\u0301", "👍🏽", " ", "\r\n", "\n", "xyz", "\x7f"}
	gen := func(n int) string {
		var b strings.Builder
		for b.Len() < n {
			b.WriteString(parts[rnd.Intn(len(parts))])
		}
		return b.String()
	}
	widest := func(c *CodeEditor) int {
		w := 0
		for _, l := range strings.Split(c.Text(), "\n") {
			w = max(w, columns(l, c.tabWidth()))
		}
		return w
	}
	for k := 0; k < 30; k++ {
		c := NewCodeEditor()
		c.TabWidth = 1 + k%8
		c.SetText(gen(2000))
		if got, want := c.maxCols, widest(c); got != want {
			t.Fatalf("text %d: maxCols %d, widest line %d", k, got, want)
		}
		for e := 0; e < 20; e++ {
			p := c.snapOff(rnd.Intn(c.buf.Len() + 1))
			c.Replace(p, c.snapOff(min(c.buf.Len(), p+rnd.Intn(20))), gen(rnd.Intn(60)))
			if got, want := c.maxCols, widest(c); got < want {
				t.Fatalf("text %d edit %d: maxCols %d, widest line %d", k, e, got, want)
			}
		}
	}
}

// TestCodeEditorSnapOffLong checks snapOff in long lines, which
// segments from near the offset, against segmenting from the line
// start.
func TestCodeEditorSnapOffLong(t *testing.T) {
	src := mixedLine(4*codeNavReach, 9, true) + "\n" + strings.Repeat("👍🏽e\u0301", 3000)
	c := NewCodeEditor()
	c.SetText(src)
	rnd := rand.New(rand.NewSource(9))
	for k := 0; k < 2000; k++ {
		i := rnd.Intn(len(src) + 1)
		ls := c.buf.LineStart(c.buf.LineOf(i))
		want := i
		if le := c.buf.LineEnd(c.buf.LineOf(i)); i > ls && i <= le {
			line := src[ls:le]
			p := 0
			for p < i-ls {
				n := segment.FirstGrapheme(line[p:])
				if n == 0 || p+n > i-ls {
					break
				}
				p += n
			}
			want = ls + p
		}
		if got := c.snapOff(i); got != want {
			t.Fatalf("snapOff(%d) = %d, want %d", i, got, want)
		}
	}
}
