package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// spellStyler keeps a copy of the text from TextChanged and marks "teh"
// with a red wavy line, like a spelling checker.
type spellStyler struct {
	text  string
	calls int
}

func (s *spellStyler) TextChanged(start, end int, text string) {
	s.text = s.text[:start] + text + s.text[end:]
}

func (s *spellStyler) StyleLine(i int, line string) []TextStyle {
	s.calls++
	var out []TextStyle
	for at := 0; ; {
		j := strings.Index(line[at:], "teh")
		if j < 0 {
			return out
		}
		out = append(out, TextStyle{Start: at + j, End: at + j + 3, Wavy: gfx.RGB(220, 0, 0), Bold: true})
		at += j + 3
	}
}

func TestTextAreaStyler(t *testing.T) {
	a := NewTextArea()
	a.SetText("fix teh typo\nsecond line\n")
	sp := &spellStyler{}
	a.SetStyler(sp)
	r, h := newTestRoot(t, 300, 160, a)
	a.Focus()
	if sp.text != a.Text() {
		t.Fatalf("styler copy %q after SetStyler", sp.text)
	}
	r.Paint(h.Framebuffer())
	snapshot(t, r, "textarea-styler")
	red := 0
	fb := h.Framebuffer()
	for y := 0; y < 40; y++ {
		for x := 0; x < 150; x++ {
			if c := fb.At(x, y); func() bool { r, g, b, _ := c.RGBA(); return r>>8 > 180 && g>>8 < 80 && b>>8 < 80 }() {
				red++
			}
		}
	}
	if red == 0 {
		t.Error("no wavy mark drawn")
	}
	// Every kind of edit reaches the styler: typing, undo, Replace, SetText.
	a.Select(0, 0)
	typeText(r, "x")
	press(r, window.KeyZ, window.ModPrimary)
	a.Replace(4, 7, "the")
	if sp.text != a.Text() {
		t.Fatalf("styler copy %q, text %q", sp.text, a.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if sp.text != a.Text() || !strings.Contains(a.Text(), "teh") {
		t.Fatalf("after undo: styler %q, text %q", sp.text, a.Text())
	}
	a.SetText("new")
	if sp.text != "new" {
		t.Fatalf("after SetText: %q", sp.text)
	}
	// Restyle asks again; removing the styler goes plain.
	before := sp.calls
	a.Restyle()
	r.Paint(h.Framebuffer())
	if sp.calls == before {
		t.Error("Restyle did not ask for styles")
	}
	a.SetStyler(nil)
	r.Paint(h.Framebuffer())
}

type fixedStyler []TextStyle

func (fixedStyler) TextChanged(int, int, string)        {}
func (f fixedStyler) StyleLine(int, string) []TextStyle { return f }

func TestCombineStylers(t *testing.T) {
	red, blue := gfx.RGB(255, 0, 0), gfx.RGB(0, 0, 255)
	syntax := fixedStyler{{Start: 0, End: 5, Color: blue, Bold: true}, {Start: 6, End: 10, Color: red}}
	spell := fixedStyler{{Start: 3, End: 8, Wavy: red}}
	got := CombineStylers(syntax, nil, spell).StyleLine(0, "hello world")
	want := []TextStyle{
		{Start: 0, End: 3, Color: blue, Bold: true},
		{Start: 3, End: 5, Color: blue, Bold: true, Wavy: red},
		{Start: 5, End: 6, Wavy: red},
		{Start: 6, End: 8, Color: red, Wavy: red},
		{Start: 8, End: 10, Color: red},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, got[i], want[i])
		}
	}
	sp := &spellStyler{}
	c := CombineStylers(sp, syntax)
	c.TextChanged(0, 0, "abc")
	if sp.text != "abc" {
		t.Error("edit not passed on")
	}
}

func TestTextAreaEditMenu(t *testing.T) {
	a := NewTextArea()
	a.SetText("one two three")
	r, _ := newTestRoot(t, 300, 120, a)
	a.Focus()
	// A right click on "two" puts the caret there; the default menu
	// offers editing commands.
	rt := a.TextRect(5)
	wr := a.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: true, X: wr.X + rt.X + 2, Y: wr.Y + rt.Y + 3})
	r.Handle(window.ButtonEvent{Button: window.ButtonRight, Pressed: false, X: wr.X + rt.X + 2, Y: wr.Y + rt.Y + 3})
	if s, e := a.Selection(); s != e || s < 4 || s > 7 {
		t.Errorf("caret after right click: %d-%d", s, e)
	}
	items := a.EditMenu()
	var labels []string
	for _, it := range items {
		if !it.Separator {
			labels = append(labels, it.Label)
		}
	}
	if strings.Join(labels, ",") != "Undo,Redo,Cut,Copy,Paste,Select All" {
		t.Errorf("menu %v", labels)
	}
	items[len(items)-1].Action() // Select All
	if s, e := a.Selection(); s != 0 || e != len(a.Text()) {
		t.Errorf("select all: %d-%d", s, e)
	}
	if a.ContextMenu == nil {
		t.Error("no default context menu")
	}
}
