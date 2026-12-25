package widget

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// refMatches lists the matches Find should see in text: each line's
// non-empty matches, as MatchStyler marks them.
func refMatches(re *regexp.Regexp, text string) [][2]int {
	var out [][2]int
	ls := 0
	for _, line := range strings.Split(text, "\n") {
		content := strings.TrimSuffix(line, "\r")
		if ls+len(line) == len(text) {
			content = line // a final "\r" with no "\n" is text
		}
		for _, m := range re.FindAllStringIndex(content, -1) {
			if m[0] < m[1] {
				out = append(out, [2]int{ls + m[0], ls + m[1]})
			}
		}
		ls += len(line) + 1
	}
	return out
}

func randFindText(r *rand.Rand, n int) string {
	words := []string{"foo", "bar", "fo", "o", " ", "  ", "\n", "\r\n", "\n\n", "x=foo(bar);", "日本", "é", "\t", "\r"}
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(words[r.Intn(len(words))])
	}
	if r.Intn(3) == 0 {
		b.WriteString(strings.Repeat("ab foo ", 2000)) // a long line, split across pieces
	}
	return b.String()
}

// TestCodeEditorFind checks Find forward and backward from every
// offset, and ReplaceAll, against matching each line of a copy of the
// text, in texts edited into many pieces (radui-go issue #115).
func TestCodeEditorFind(t *testing.T) {
	pats := []string{`foo`, `o+`, `\bfo\b`, `^ *x`, `r?$`, `o*`, `日本|é`, `(f)(o+)`}
	for seed := int64(0); seed < 6; seed++ {
		r := rand.New(rand.NewSource(seed))
		c, _, _ := newTestCode(t, randFindText(r, 3000))
		// Edits split the buffer's pieces, so lines span pieces.
		for k := 0; k < 40; k++ {
			p := c.snapOff(r.Intn(c.buf.Len() + 1))
			c.Replace(p, p, []string{"foo", "\n", "o", "\r\n"}[r.Intn(4)])
		}
		text := c.Text()
		for _, pat := range pats {
			re := regexp.MustCompile(pat)
			ms := refMatches(re, text)
			step := 1 + len(text)/80
			if smallRuns() {
				step = 1 + len(text)/20
			}
			for from := 0; from <= len(text); from += step {
				want, wok := [2]int{}, false
				for _, m := range ms {
					if m[0] >= from {
						want, wok = m, true
						break
					}
				}
				s, e, ok := c.Find(re, from, false)
				if ok != wok || ok && (s != want[0] || e != want[1]) {
					t.Fatalf("seed %d %q: Find(%d) = %d %d %v, want %v %v", seed, pat, from, s, e, ok, want, wok)
				}
				want, wok = [2]int{}, false
				for _, m := range ms {
					if m[0] < from {
						want, wok = m, true
					}
				}
				s, e, ok = c.Find(re, from, true)
				if ok != wok || ok && (s != want[0] || e != want[1]) {
					t.Fatalf("seed %d %q: Find(%d, backward) = %d %d %v, want %v %v", seed, pat, from, s, e, ok, want, wok)
				}
			}
		}
		// ReplaceAll, with groups, as one undo step.
		re := regexp.MustCompile(`(f)(o+)`)
		var want strings.Builder
		last := 0
		ms := refMatches(re, text)
		for _, m := range ms {
			sub := re.FindStringSubmatch(text[m[0]:m[1]])
			want.WriteString(text[last:m[0]])
			want.WriteString(sub[2] + "<" + sub[1] + ">$")
			last = m[1]
		}
		want.WriteString(text[last:])
		changes := 0
		c.OnChange = func() { changes++ }
		if n := c.ReplaceAll(re, "${2}<$1>$$"); n != len(ms) {
			t.Fatalf("seed %d: ReplaceAll replaced %d, want %d", seed, n, len(ms))
		}
		if got := c.Text(); got != want.String() {
			t.Fatalf("seed %d: ReplaceAll gave a different text", seed)
		}
		if changes != 1 {
			t.Fatalf("seed %d: OnChange called %d times", seed, changes)
		}
		c.Undo()
		if c.Text() != text {
			t.Fatalf("seed %d: one Undo did not undo ReplaceAll", seed)
		}
		if c.ReplaceAll(regexp.MustCompile(`zzz`), "q") != 0 || changes != 2 {
			t.Fatalf("seed %d: ReplaceAll with no match changed something", seed)
		}
	}
}

// TestCodeEditorFindNil checks that a nil pattern finds and replaces
// nothing, without a panic: a find bar with an empty or invalid
// pattern may pass the nil regexp.Compile returns.
func TestCodeEditorFindNil(t *testing.T) {
	const text = "abc\ndef"
	c, _, _ := newTestCode(t, text)
	changes := 0
	c.OnChange = func() { changes++ }
	for _, back := range []bool{false, true} {
		if s, e, ok := c.Find(nil, 3, back); ok || s != 0 || e != 0 {
			t.Errorf("Find(nil, backward %v) = %d, %d, %v", back, s, e, ok)
		}
	}
	if n := c.ReplaceAll(nil, "x"); n != 0 {
		t.Errorf("ReplaceAll(nil) = %d", n)
	}
	if c.Text() != text || changes != 0 || c.CanUndo() {
		t.Errorf("ReplaceAll(nil) changed the text to %q, OnChange %d times", c.Text(), changes)
	}
}

// TestCodeEditorFindNoCopy checks that searching a large file does not
// copy it: Find allocates about nothing for lines inside one piece.
func TestCodeEditorFindNoCopy(t *testing.T) {
	src := bigFile(20000, 1<<20)
	c, _, _ := newTestCode(t, src+"needle")
	re := regexp.MustCompile(`needle`)
	allocs := testing.AllocsPerRun(3, func() {
		if s, _, ok := c.Find(re, 0, false); !ok || s != len(src) {
			t.Fatal("needle not found")
		}
	})
	// A line split across two pieces is copied (about 250 of 20,000).
	if allocs > 1000 {
		t.Errorf("Find allocated %v times over 20,000 lines", allocs)
	}
}

// BenchmarkCodeEditorFind searches a 10 MB file of 200,000 lines for a
// word that is only at its end, as a find bar does on each keystroke:
// Find, and for comparison copying the text and searching the copy.
func BenchmarkCodeEditorFind(b *testing.B) {
	src := bigInput("file10MB", bigCases[0].src) + "needle"
	c, _, _ := newTestCode(b, src)
	for _, pat := range []string{`needle`, `(?i)needle`, `ne+dle\b`} {
		re := regexp.MustCompile(pat)
		b.Run("Find/"+pat, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, _, ok := c.Find(re, 0, false); !ok {
					b.Fatal("not found")
				}
			}
		})
		b.Run("FindBackward/"+pat, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, _, ok := c.Find(re, len(src)-6, true); ok {
					b.Fatal("found")
				}
			}
		})
		b.Run("TextCopy/"+pat, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if re.FindStringIndex(c.Text()) == nil {
					b.Fatal("not found")
				}
			}
		})
	}
	b.Run("ReplaceAll", func(b *testing.B) {
		re := regexp.MustCompile(`return`)
		c, r, h := newTestCode(b, src)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if c.ReplaceAll(re, "RETURN") == 0 {
				b.Fatal("nothing replaced")
			}
			benchFrame(b, r, h)
			b.StopTimer()
			c.Undo()
			benchFrame(b, r, h)
			b.StartTimer()
		}
	})
}
