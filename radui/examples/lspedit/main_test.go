package main

import (
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// The syntax colours are those of the window's light or dark scheme,
// from the start and after the desktop changes it (#179).
func TestColorsFollowScheme(t *testing.T) {
	for _, start := range []widget.Scheme{widget.Light, widget.Dark} {
		th, err := widgettest.Theme(start)
		if err != nil {
			t.Skip(err)
		}
		h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Theme: th})
		r := h.Root()
		r.SetFollowSystem(true) // as in RunApp; widgettest turns it off
		ed := newEditor(r, "main.go", sample)
		r.SetContent(ed)
		check := func(when string, dark bool) {
			t.Helper()
			h.Frame()
			hl, ok := ed.Styler().(*syntax.Highlighter)
			if !ok {
				t.Fatal("no highlighter")
			}
			if got := hl.Theme().Dark; got != dark {
				t.Errorf("start %v, %s: dark syntax theme = %v, want %v", start, when, got, dark)
			}
		}
		check("at the start", start == widget.Dark)
		for _, c := range []struct {
			scheme window.ColorScheme
			dark   bool
		}{{window.PreferDark, true}, {window.PreferLight, false}, {window.PreferDark, true}} {
			h.Send(window.AppearanceEvent{Scheme: c.scheme})
			check("after a change", c.dark)
		}
	}
}
