package highlight

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// TestHighlighterStaleAfterPartialRepaint (#335): an edit that changes a line's end state,
// read back only as far as that line, leaves the lines after it marked
// as up to date; a later edit on an earlier line then skips over them.
func TestHighlighterStaleAfterPartialRepaint(t *testing.T) {
	reg := NewRegistry()
	scope, err := reg.Add([]byte(`{"scopeName":"source.t335","patterns":[{"name":"comment.block.t335","begin":"/\\*","end":"\\*/"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	g, err := reg.Grammar(scope)
	if err != nil {
		t.Fatal(err)
	}
	buf := buffer.NewString(strings.Repeat("x = 1\n", 8))
	h := NewHighlighter(g, buf)
	defer h.Close()
	last := buf.LineCount() - 1
	h.Line(last) // everything tokenized

	// Open a block comment on line 3 and repaint only down to line 3
	// (the bottom of the editor's view).
	buf.Insert(buf.LineStart(3), []byte("/*"))
	h.Line(3)
	// Type on line 0, then scroll to the end of the file.
	buf.Insert(0, []byte(" "))

	fresh := NewHighlighter(g, buffer.New(buf.Bytes()))
	defer fresh.Close()
	for i := 0; i <= last; i++ {
		if got, want := h.Line(i), fresh.Line(i); !reflect.DeepEqual(got, want) {
			t.Errorf("line %d %q: stale tokens\n got  %v\n want %v", i, buf.Line(i), got, want)
		}
	}
}

// TestHighlighterRandomEdits (#335) checks the incremental tokens
// against a fresh highlighter after random edits, partial repaints and
// scrolls. The seeds are fixed, so a failure repeats.
func TestHighlighterRandomEdits(t *testing.T) {
	reg := NewRegistry()
	scope, err := reg.Add([]byte(`{"scopeName":"source.t335","patterns":[` +
		`{"name":"comment.block.t335","begin":"/\\*","end":"\\*/"},` +
		`{"name":"string.t335","begin":"\"","end":"\"|$"},` +
		`{"name":"meta.block.t335","begin":"\\{","end":"\\}","patterns":[{"include":"$self"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	g, err := reg.Grammar(scope)
	if err != nil {
		t.Fatal(err)
	}
	pieces := []string{"/*", "*/", "\"", "{", "}", "\n", "x", " ", "a\nb\n", "/*\n", "}\n{"}
	for seed := uint64(0); seed < 40; seed++ {
		r := rand.New(rand.NewPCG(seed, 335))
		buf := buffer.NewString(strings.Repeat("x = 1\n", 12))
		h := NewHighlighter(g, buf)
		for step := 0; step < 120; step++ {
			switch r.IntN(5) {
			case 0, 1:
				buf.Insert(r.IntN(buf.Len()+1), []byte(pieces[r.IntN(len(pieces))]))
			case 2:
				if n := buf.Len(); n > 0 {
					at := r.IntN(n)
					buf.Delete(at, min(1+r.IntN(8), n-at))
				}
			case 3:
				h.Line(r.IntN(buf.LineCount())) // repaint part of the text
			case 4:
				h.Advance(1 + r.IntN(3))
			}
			if step%7 != 0 {
				continue
			}
			// Compare a window of lines only, so the lines after it stay
			// as lazily tokenized as an editor leaves them.
			fresh := NewHighlighter(g, buffer.New(buf.Bytes()))
			from := r.IntN(buf.LineCount())
			for i := from; i < min(from+4, buf.LineCount()); i++ {
				if got, want := h.Line(i), fresh.Line(i); !reflect.DeepEqual(got, want) {
					t.Fatalf("seed %d step %d line %d %q:\n got  %v\n want %v", seed, step, i, buf.Line(i), got, want)
				}
			}
			fresh.Close()
		}
		fresh := NewHighlighter(g, buffer.New(buf.Bytes()))
		for i := 0; i < buf.LineCount(); i++ {
			if got, want := h.Line(i), fresh.Line(i); !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d end, line %d %q:\n got  %v\n want %v", seed, i, buf.Line(i), got, want)
			}
		}
		fresh.Close()
		h.Close()
	}
}

// TestHighlighterEditCost (#335): an edit that keeps the tokenizer state
// re-tokenizes the edited lines only, whether or not the lines after
// them were up to date.
func TestHighlighterEditCost(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.json")
	buf := buffer.NewString(strings.Repeat("{\"a\": 1}\n", 5000))
	h := NewHighlighter(g, buf)
	h.Line(buf.LineCount() - 1)
	// count runs edit, repaints lines 0 to upTo and returns how many of
	// them were tokenized again.
	count := func(upTo int, edit func()) int {
		before := make([]*Token, upTo+1)
		for i := range before {
			before[i] = &h.lines[i].toks[0]
		}
		edit()
		h.Line(upTo)
		n := 0
		for i := range before {
			if &h.lines[i].toks[0] != before[i] {
				n++
			}
		}
		return n
	}
	last := buf.LineCount() - 1
	if n := count(last, func() { buf.InsertString(buf.LineStart(100)+1, "x") }); n != 1 {
		t.Errorf("an edit inside a line re-tokenized %d lines, want 1", n)
	}
	// A new line break makes two lines to tokenize, and no more.
	buf.InsertString(buf.LineStart(200)+4, "\n")
	if h.ValidLines() != 200 {
		t.Fatalf("ValidLines = %d after an edit on line 200", h.ValidLines())
	}
	h.Line(201)
	if h.ValidLines() != buf.LineCount() {
		t.Errorf("a line break re-tokenized past its two lines: ValidLines = %d, want %d", h.ValidLines(), buf.LineCount())
	}
	// A state change repainted part-way, then an edit above it: the
	// edited line is redone and the lines up to the change are kept.
	buf.InsertString(buf.LineStart(300), "[")
	h.Line(300)
	if h.ValidLines() != 301 {
		t.Errorf("ValidLines = %d after a state change on line 300, want 301", h.ValidLines())
	}
	if n := count(300, func() { buf.InsertString(buf.LineStart(50)+1, "y") }); n != 1 {
		t.Errorf("an edit above a part-way repaint re-tokenized %d lines, want 1", n)
	}
	if h.ValidLines() != 301 {
		t.Errorf("ValidLines = %d: skipped past the stale line 301", h.ValidLines())
	}
}

// BenchmarkHighlighterEdit is one keystroke in the middle of a
// 20,000-line file followed by a repaint of the 40 lines in view.
func BenchmarkHighlighterEdit(b *testing.B) {
	reg := NewRegistry()
	scope, err := reg.Add([]byte(`{"scopeName":"source.b335","patterns":[{"name":"comment.block.b335","begin":"/\\*","end":"\\*/"},{"name":"constant.numeric.b335","match":"\\d+"}]}`))
	if err != nil {
		b.Fatal(err)
	}
	g, err := reg.Grammar(scope)
	if err != nil {
		b.Fatal(err)
	}
	buf := buffer.NewString(strings.Repeat("x = 1 + 22 + 333\n", 20000))
	h := NewHighlighter(g, buf)
	defer h.Close()
	h.Line(buf.LineCount() - 1)
	at := buf.LineStart(10000) + 3
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			buf.InsertString(at, "y")
		} else {
			buf.Delete(at, 1)
		}
		for l := 10000; l < 10040; l++ {
			h.Line(l)
		}
	}
}
