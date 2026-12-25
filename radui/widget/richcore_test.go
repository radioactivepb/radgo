package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// fakeRich is a minimal richHook model: an indent per paragraph and a
// counter that stands for formats, to check the editor's hooks.
type fakeRich struct {
	indent  map[int]float64
	above   float64
	formats int
	changes []string
}

func (f *fakeRich) hook(ed *editor) *richHook {
	return &richHook{
		para: func(i int, para string) *richPara {
			t := ed.owner.Theme()
			sp := []text.Span{{Text: para, Style: text.Style{Face: t.Face(Bold, 0)}}}
			return &richPara{spans: sp, key: "b", indent: f.indent[i], above: f.above}
		},
		changed: func(a, b int, s string) { f.changes = append(f.changes, ed.text[a:a+len(s)]) },
		state:   func() any { return f.formats },
		restore: func(s any) { f.formats = s.(int) },
	}
}

func TestRichHookIndentGeometry(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 300, 200, a)
	f := &fakeRich{indent: map[int]float64{1: 40}, above: 10}
	a.ed.rich = f.hook(&a.ed)
	a.SetText("one\ntwo")
	a.Focus()
	r.Layout()
	l := a.ed.layout(a.ed.layW)
	x0, _, _ := l.Caret(0)
	x1, top1, _ := l.Caret(len("one\n"))
	if x1-x0 < 39 || x1-x0 > 41 {
		t.Errorf("indented paragraph caret at %v, first at %v", x1, x0)
	}
	// Hit test inside the indented paragraph lands in it.
	if i := l.Index(x1+1, top1+2); i != len("one\n") {
		t.Errorf("Index at the indented start = %d", i)
	}
	// Lines and carets are shifted too (a11y and selection painting).
	lines := l.Lines()
	if lines[1].X < 39 {
		t.Errorf("line X %v not indented", lines[1].X)
	}
	if cs := l.LineCarets(1); cs[0] < 39 {
		t.Errorf("line carets %v not indented", cs)
	}
	// The second paragraph starts lower by the extra space.
	f2 := &fakeRich{}
	b := NewTextArea()
	newTestRoot(t, 300, 200, b)
	b.ed.rich = f2.hook(&b.ed)
	b.SetText("one\ntwo")
	lb := b.ed.layout(300)
	_, topb, _ := lb.Caret(len("one\n"))
	l = a.ed.layout(300)
	_, top1, _ = l.Caret(len("one\n"))
	if top1-topb < 9.5 || top1-topb > 10.5 {
		t.Errorf("space above: %v vs %v", top1, topb)
	}
}

func TestRichHookRTLIndent(t *testing.T) {
	a := NewTextArea()
	newTestRoot(t, 300, 200, a)
	f := &fakeRich{indent: map[int]float64{0: 40}}
	a.ed.rich = f.hook(&a.ed)
	a.SetText("שלום")
	l := a.ed.layout(300)
	if l.paras[0].x != 0 {
		t.Errorf("right-to-left paragraph shifted right by %v", l.paras[0].x)
	}
	// Its text ends 40 short of the right edge.
	x, _, _ := l.Caret(0) // the start of an RTL line is at its right
	if x > 300-39 {
		t.Errorf("RTL start caret at %v, want at most 261", x)
	}
}

func TestRichHookUndoState(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 300, 200, a)
	f := &fakeRich{}
	a.ed.rich = f.hook(&a.ed)
	a.Focus()
	typeText(r, "ab")
	// A format-only step.
	before := f.formats
	f.formats = 7
	a.ed.stateStep(before)
	typeText(r, "c")
	f.formats = 9 // as the model would after typing
	press(r, window.KeyZ, window.ModPrimary)
	if a.Text() != "ab" {
		t.Fatalf("undo typing: %q", a.Text())
	}
	if f.formats != 7 {
		t.Errorf("undo typing restored state %d, want 7", f.formats)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if a.Text() != "ab" || f.formats != 0 {
		t.Errorf("undo format: text %q state %d", a.Text(), f.formats)
	}
	press(r, window.KeyZ, window.ModPrimary|window.ModShift)
	if f.formats != 7 {
		t.Errorf("redo format: state %d", f.formats)
	}
	if len(f.changes) == 0 || !strings.Contains(strings.Join(f.changes, ""), "ab") {
		t.Errorf("changed hook saw %q", f.changes)
	}
}

func TestRichHookPreedit(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 300, 200, a)
	f := &fakeRich{indent: map[int]float64{0: 30}}
	a.ed.rich = f.hook(&a.ed)
	a.Focus()
	typeText(r, "ab")
	a.IME(window.IMEEvent{Preedit: "にほ", CursorBegin: -1, CursorEnd: -1})
	r.Layout()
	l := a.ed.layout(a.ed.layW)
	if l.Text != "abにほ" {
		t.Fatalf("display text %q", l.Text)
	}
	cr := a.ed.caretRect()
	x0, _, _ := l.Caret(0)
	if cr.X <= x0 || x0 < 29 {
		t.Errorf("caret %v, line start %v: preedit not inside the indented paragraph", cr.X, x0)
	}
}

func TestRichKeyApart(t *testing.T) {
	a := richKey("foo", &richPara{key: "a"}, false)
	for _, k := range []string{
		paraKey("\x00rfoo", nil), paraKey("foo", nil),
		richKey("b\x00c", &richPara{key: "a"}, false), richKey("c", &richPara{key: "a\x00b"}, false),
		richKey("foo", &richPara{key: "a", indent: 1}, false), richKey("foo", &richPara{key: "a"}, true),
	} {
		if k == a {
			t.Errorf("key %q collides", k)
		}
	}
	if richKey("c", &richPara{key: "a\x00b"}, false) == richKey("b\x00c", &richPara{key: "a"}, false) {
		t.Error("key and text not kept apart")
	}
}

func TestRichSpansFallback(t *testing.T) {
	a := NewTextArea()
	newTestRoot(t, 300, 200, a)
	f := a.ed.face()
	// No spans for an empty paragraph: a line with height.
	if sp, _ := richSpans("", nil, f); len(sp) != 1 || sp[0].Style.Face != f {
		t.Errorf("empty: %+v", sp)
	}
	// Spans that do not spell the paragraph (a model behind the preedit).
	if sp, fell := richSpans("abc", []text.Span{{Text: "ab"}}, f); !fell || len(sp) != 1 || sp[0].Text != "abc" {
		t.Errorf("mismatch: %+v", sp)
	}
	// Spans without a face get the base face.
	if sp, _ := richSpans("ab", []text.Span{{Text: "a"}, {Text: "b"}}, f); sp[0].Style.Face != f {
		t.Errorf("no face: %+v", sp)
	}
	a.ed.rich = &richHook{
		para:    func(int, string) *richPara { return &richPara{} },
		changed: func(int, int, string) {}, state: func() any { return nil }, restore: func(any) {},
	}
	a.SetText("\nx")
	l := a.ed.layout(300)
	if _, top, bot := l.Caret(0); bot-top < 5 {
		t.Errorf("empty rich paragraph caret height %v", bot-top)
	}
}

func TestRichHookVerticalAcrossSpace(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 300, 200, a)
	f := &fakeRich{above: 12}
	a.ed.rich = f.hook(&a.ed)
	a.SetText("one\ntwo\nthree")
	a.Focus()
	r.Layout()
	a.Select(len("one\nt"), len("one\nt"))
	press(r, window.KeyUp, 0)
	if _, c := a.Selection(); c > len("one") {
		t.Errorf("up from paragraph 2 went to %d", c)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	if _, c := a.Selection(); c < len("one\ntwo\n") {
		t.Errorf("down twice went to %d", c)
	}
}
