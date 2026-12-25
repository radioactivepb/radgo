package widget_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	. "git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// numberedDoc is n long Markdown paragraphs, each starting with its number.
func numberedDoc(n int) string {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "p%03d the quick brown fox jumps over the lazy dog and runs far away into the deep dark forest at night, where it stays until the sun comes up again and the birds sing\n\n", i)
	}
	return sb.String()
}

var relayouts = []struct {
	name string
	do   func(h *widgettest.Harness)
}{
	{"half width", func(h *widgettest.Harness) { h.Resize(400, 600) }},
	{"wider", func(h *widgettest.Harness) { h.Resize(1400, 600) }},
	{"zoom 150%", func(h *widgettest.Harness) { h.Root().SetUIScale(1.5); h.Frame() }},
	{"font 19", func(h *widgettest.Harness) { setFontSize(h, 19) }},
}

func setFontSize(h *widgettest.Harness, size float64) {
	th := *h.Root().Theme()
	th.FontSize = size
	h.Root().SetTheme(&th)
	h.Frame()
}

type placeEditor interface {
	Widget
	CaretRect() gfx.Rect
}

var placeEditors = []struct {
	name  string
	build func() placeEditor
}{
	{"TextArea", func() placeEditor { a := NewTextArea(); a.SetText(numberedDoc(600)); return a }},
	{"RichEditor", func() placeEditor { a := NewRichEditor(nil); a.SetMarkdown(numberedDoc(600)); return a }},
	{"CodeEditor", func() placeEditor { a := NewCodeEditor(); a.SetText(numberedDoc(600)); return a }},
}

func TestRewrapKeepsCaretInView(t *testing.T) {
	for _, e := range placeEditors {
		for _, c := range relayouts {
			h := widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
			w := e.build()
			h.Root().SetContent(w)
			h.Frame()
			h.Click(100, 100)
			for range 12 {
				h.Press(window.KeyPageDown, 0)
			}
			h.Advance(time.Second)
			in := func() (bool, float64) {
				r := w.CaretRect()
				v := w.WidgetBase().WindowRect()
				return r.Y >= v.Y-1 && r.Y+r.H <= v.Y+v.H+1, r.Y - v.Y
			}
			if ok, y := in(); !ok {
				t.Fatalf("%s: caret not in view to start with: %g", e.name, y)
			}
			c.do(h)
			h.Advance(time.Second)
			if ok, y := in(); !ok {
				t.Errorf("%s, %s: caret left the view: %.0f", e.name, c.name, y)
			}
		}
	}
}

// A reader who only scrolled stays at the same text, and going back to the
// old width goes back to the very same offset.
func TestRewrapKeepsReadingPlace(t *testing.T) {
	// A run of widths, as from dragging an edge, and back.
	drag := func(h *widgettest.Harness) {
		for _, width := range []int{700, 620, 500, 430, 560, 900, 800} {
			h.Resize(width, 600)
		}
	}
	h := widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
	a := NewTextArea()
	a.SetText(numberedDoc(600))
	h.Root().SetContent(a)
	h.Frame()
	at := strings.Index(a.Text(), "p150")
	pad := a.TextRect(0).Y
	a.ScrollTo(gfx.Point{Y: a.TextRect(at).Y - pad})
	h.Frame()
	off := a.Offset()
	for _, c := range relayouts {
		c.do(h)
		// The paragraph's first line still starts the view.
		if y := a.TextRect(at).Y; y < 0 || y > 2*pad {
			t.Errorf("TextArea, %s: the line at the top is now at %.0f", c.name, y)
		}
		h.Resize(800, 600)
		h.Root().SetUIScale(1)
		setFontSize(h, 14)
		if got := a.Offset(); got != off {
			t.Errorf("TextArea, %s: offset %v after going back, was %v", c.name, got, off)
		}
	}
	drag(h)
	if got := a.Offset(); got != off {
		t.Errorf("TextArea: offset %v after a run of widths, was %v", got, off)
	}

	// CodeEditor does not wrap: only its line height moves the lines.
	h = widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
	c := NewCodeEditor()
	c.SetText(numberedDoc(600))
	h.Root().SetContent(c)
	h.Frame()
	lh := c.CaretRect().H
	c.ScrollTo(gfx.Point{Y: 300 * lh})
	h.Frame()
	off = c.Offset()
	setFontSize(h, 19)
	if got := c.Offset().Y / c.CaretRect().H; got < 299.5 || got > 300.5 {
		t.Errorf("CodeEditor, font 19: line %.1f at the top, was 300", got)
	}
	setFontSize(h, 14)
	if got := c.Offset(); got != off {
		t.Errorf("CodeEditor: offset %v after going back, was %v", got, off)
	}
}

// A MarkdownView in a ScrollView keeps its reader's place too.
func TestScrollViewKeepsDocumentPlace(t *testing.T) {
	for _, end := range []bool{false, true} {
		for _, c := range relayouts {
			h := widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
			md := NewMarkdownView(numberedDoc(300))
			sv := NewScrollView(md)
			h.Root().SetContent(sv)
			h.Frame()
			y := 6000.0
			if end {
				y = 1e9
			}
			sv.ScrollTo(gfx.Point{Y: y})
			h.Frame()
			// The paragraph at the top of the view.
			top := func() int {
				for i, w := range md.Children() {
					r := w.WidgetBase().WindowRect()
					if r.Y+r.H > sv.WindowRect().Y {
						return i
					}
				}
				return -1
			}
			last := func() bool {
				r := md.Children()[len(md.Children())-1].WidgetBase().WindowRect()
				return r.Y+r.H <= sv.WindowRect().H+1
			}
			was, off := top(), sv.Offset()
			c.do(h)
			switch {
			case end && !last():
				t.Errorf("at the end, %s: no longer at the end", c.name)
			case !end && top() != was:
				t.Errorf("%s: paragraph %d at the top, was %d", c.name, top(), was)
			}
			// And back.
			h.Resize(800, 600)
			h.Root().SetUIScale(1)
			setFontSize(h, 14)
			if got := sv.Offset(); got != off {
				t.Errorf("%s: offset %v after going back, was %v", c.name, got, off)
			}
		}
	}
}

// Code lenses that arrive are not a font change: a resize after them
// does not move the view.
func TestCodeLensesDoNotMoveTheView(t *testing.T) {
	h := widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
	c := NewCodeEditor()
	c.SetText(numberedDoc(600))
	h.Root().SetContent(c)
	h.Frame()
	c.ScrollTo(gfx.Point{Y: 300 * c.CaretRect().H})
	h.Frame()
	c.SetCodeLenses([]CodeLens{{Line: 0, Title: "run"}, {Line: 2, Title: "run"}})
	h.Frame()
	off := c.Offset()
	h.Resize(700, 600)
	if got := c.Offset(); got != off {
		t.Errorf("offset %v after a resize, was %v", got, off)
	}
}

// A read-only log at its end stays at its end, also when a line in view
// was clicked: an app that adds lines while the end shows goes on so.
func TestRewrapKeepsLogAtEnd(t *testing.T) {
	h := widgettest.New(t, nil, &widgettest.Options{Width: 800, Height: 600})
	a := NewTextArea()
	a.SetText(numberedDoc(600))
	a.SetReadOnly(true)
	h.Root().SetContent(a)
	h.Frame()
	a.ScrollTo(gfx.Point{Y: 1e9})
	h.Frame()
	h.Click(100, 30)
	for _, c := range relayouts {
		c.do(h)
		off := a.Offset()
		a.ScrollTo(gfx.Point{Y: 1e9})
		if got := a.Offset(); got != off {
			t.Errorf("%s: at %v, the end is %v", c.name, off, got)
		}
	}
}
