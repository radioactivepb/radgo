package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

func TestRichText(t *testing.T) {
	var links []any
	rt := NewRichText(Plain("Read the "), Link("manual", "https://example.com/manual"),
		Plain(" before you press "), Code("Ctrl+Q"), Plain(". "), B("Bold"), Plain(" and "), I("italic"), Plain(" words wrap."))
	rt.OnLink = func(v any) { links = append(links, v) }
	rt.Selectable = true
	rt.SetFocusable(true)
	r, host := newTestRoot(t, 220, 200, Column(rt).WithPadding(Pad(10)))
	snapshot(t, r, "richtext")
	if len(rt.lay.Lines) < 2 {
		t.Fatalf("did not wrap: %d lines", len(rt.lay.Lines))
	}
	if rt.Rect().W > 200 {
		t.Errorf("wider than its column: %v", rt.Rect().W)
	}
	// Hover over the link: hand cursor; click: OnLink.
	i := strings.Index(rt.Text(), "manual") + 2
	x, top, bottom := rt.lay.Caret(i)
	wr := rt.WindowRect()
	px, py := wr.X+x, wr.Y+(top+bottom)/2
	move(r, px, py)
	if host.cursor != window.CursorPointer {
		t.Errorf("cursor over the link = %v", host.cursor)
	}
	click(r, px, py)
	if len(links) != 1 || links[0] != "https://example.com/manual" {
		t.Errorf("links = %v", links)
	}
	// Away from links: the text cursor.
	j := strings.Index(rt.Text(), "press")
	x, top, bottom = rt.lay.Caret(j + 1)
	move(r, wr.X+x, wr.Y+(top+bottom)/2)
	if host.cursor != window.CursorText {
		t.Errorf("cursor over text = %v", host.cursor)
	}
	// Double click selects the word; Ctrl+C copies it.
	click(r, wr.X+x, wr.Y+(top+bottom)/2)
	click(r, wr.X+x, wr.Y+(top+bottom)/2)
	if got := rt.SelectedText(); got != "press" {
		t.Errorf("double click selected %q", got)
	}
	press(r, window.KeyC, window.ModPrimary)
	if r.Clipboard() != "press" {
		t.Errorf("clipboard %q", r.Clipboard())
	}
	press(r, window.KeyA, window.ModPrimary)
	if rt.SelectedText() != rt.Text() {
		t.Error("Ctrl+A did not select everything")
	}
	// Accessibility: the paragraph and its link.
	tr := r.AccessTree("rt")
	n := find(tr, a11y.RoleLink, "manual")
	if n == nil {
		t.Fatalf("no link node:\n%s", dump(tr))
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if len(links) != 2 {
		t.Errorf("a11y click: links %v", links)
	}
	// New content resets the selection.
	rt.SetSpans(Plain("short"))
	if a, b := rt.Selection(); a != 0 || b != 0 {
		t.Errorf("selection after SetSpans: %d-%d", a, b)
	}
}

// A superscript link (a footnote reference) is shaped smaller and
// raised, and a click on the raised digit follows it.
func TestRichTextSuperscript(t *testing.T) {
	var links []any
	ref := Link("1", "footnote:1")
	ref.Position = text.Superscript
	rt := NewRichText(Plain("A claim"), ref, Plain(" and more."))
	rt.OnLink = func(v any) { links = append(links, v) }
	r, _ := newTestRoot(t, 220, 100, Column(rt).WithPadding(Pad(10)))
	var sup, body *text.Run
	ln := rt.lay.Lines[0]
	for i := range ln.Runs {
		switch ln.Runs[i].Span {
		case 0:
			body = &ln.Runs[i]
		case 1:
			sup = &ln.Runs[i]
		}
	}
	if sup == nil || body == nil {
		t.Fatalf("runs %+v", ln.Runs)
	}
	if sup.Size >= body.Size || len(sup.Glyphs) == 0 || sup.Glyphs[0].Y >= 0 {
		t.Fatalf("superscript run size %v (body %v), glyphs %+v", sup.Size, body.Size, sup.Glyphs)
	}
	wr := rt.WindowRect()
	px := wr.X + ln.X + sup.X + sup.Advance/2
	py := wr.Y + ln.Y + sup.Glyphs[0].Y - sup.Size*0.3 // inside the raised digit
	click(r, px, py)
	if len(links) != 1 || links[0] != "footnote:1" {
		t.Errorf("links = %v", links)
	}
}
