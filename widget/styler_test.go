package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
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
	press(r, window.KeyZ, ModCommand)
	a.Replace(4, 7, "the")
	if sp.text != a.Text() {
		t.Fatalf("styler copy %q, text %q", sp.text, a.Text())
	}
	press(r, window.KeyZ, ModCommand)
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
