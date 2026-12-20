package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// focusProbe is a button that counts its FocusEvents.
type focusProbe struct {
	*Button
	gains, losses int
}

func (p *focusProbe) Event(e Event) bool {
	if f, ok := e.(*FocusEvent); ok {
		if f.Focused {
			p.gains++
		} else {
			p.losses++
		}
	}
	return p.Button.Event(e)
}

// focusedName returns the name of the node the accessibility tree says
// has the focus, or "" when none has it.
func focusedName(t *a11y.Tree) string {
	if n := t.Nodes[t.Focus]; n != nil && n.States&a11y.Focused != 0 {
		return n.Name
	}
	for _, n := range t.Nodes {
		if n.States&a11y.Focused != 0 {
			return n.Name
		}
	}
	return ""
}

// Root.Pop restores the focus only when the popped layer had it (or it
// is nil for a reason other than the user clearing it), hands a popped
// lower layer's saved focus to the layer above it, and skips a saved
// widget that can no longer take the keyboard. The accessibility tree
// and the widgets' FocusEvents follow every move (issue #10).
func TestPopFocus(t *testing.T) {
	type env struct {
		r      *Root
		main   *focusProbe
		other  *Button
		col    *Flex
		layers []*Layer
		btns   []*Button
	}
	// layer pushes a layer holding one button named name.
	layer := func(e *env, name string, modal bool) {
		b := NewButton(name, nil)
		l := &Layer{Widget: b, Pos: gfx.Point{X: 50 + 20*float64(len(e.layers)), Y: 50}, Modal: modal, Dismiss: func() {}}
		e.r.Push(l)
		e.layers = append(e.layers, l)
		e.btns = append(e.btns, b)
	}
	tests := []struct {
		name string
		run  func(e *env)
		want string // label of the focused button at the end, "" for none
	}{
		{"modal never focused restores", func(e *env) {
			layer(e, "A", true)
			e.r.Pop(e.layers[0])
		}, "Main"},
		{"modal focus inside restores", func(e *env) {
			layer(e, "A", true)
			e.btns[0].Focus()
			e.r.Pop(e.layers[0])
		}, "Main"},
		{"clear focus then pop modal", func(e *env) {
			layer(e, "A", true)
			e.btns[0].Focus()
			e.r.SetFocus(nil)
			e.r.Pop(e.layers[0])
		}, ""},
		{"clear focus then pop non-modal", func(e *env) {
			layer(e, "A", false)
			e.r.SetFocus(nil)
			e.r.Pop(e.layers[0])
		}, ""},
		{"clear then refocus in layer then pop", func(e *env) {
			layer(e, "A", true)
			e.r.SetFocus(nil)
			e.btns[0].Focus()
			e.r.Pop(e.layers[0])
		}, "Main"},
		{"focus moved below non-modal layer stays", func(e *env) {
			layer(e, "A", false)
			e.btns[0].Focus()
			e.other.Focus()
			e.r.Pop(e.layers[0])
		}, "Other"},
		{"modal A over B, close B first then A", func(e *env) {
			layer(e, "B", true)
			e.btns[0].Focus()
			layer(e, "A", true)
			e.btns[1].Focus()
			e.r.Pop(e.layers[0])
			if e.r.Focus() != e.btns[1] {
				e.r.SetFocus(e.main) // fail below
			}
			e.r.Pop(e.layers[1])
		}, "Main"},
		{"modal A pushed with no focus over B, close B then A", func(e *env) {
			layer(e, "B", true)
			layer(e, "A", true)
			e.r.Pop(e.layers[0])
			e.r.Pop(e.layers[1])
		}, "Main"},
		{"nested three layers in order", func(e *env) {
			for i, n := range []string{"L1", "L2", "L3"} {
				layer(e, n, true)
				e.btns[i].Focus()
			}
			for i, want := range []Widget{e.btns[1], e.btns[0]} {
				e.r.Pop(e.layers[2-i])
				if e.r.Focus() != want {
					e.r.SetFocus(e.other) // fail below
					return
				}
			}
			e.r.Pop(e.layers[0])
		}, "Main"},
		{"nested three layers, middle first", func(e *env) {
			for i, n := range []string{"L1", "L2", "L3"} {
				layer(e, n, true)
				e.btns[i].Focus()
			}
			e.r.Pop(e.layers[1])
			if e.r.Focus() != e.btns[2] {
				e.r.SetFocus(e.other)
				return
			}
			e.r.Pop(e.layers[2])
			if e.r.Focus() != e.btns[0] {
				e.r.SetFocus(e.other)
				return
			}
			e.r.Pop(e.layers[0])
		}, "Main"},
		{"nested three layers, bottom first", func(e *env) {
			for i, n := range []string{"L1", "L2", "L3"} {
				layer(e, n, true)
				e.btns[i].Focus()
			}
			e.r.Pop(e.layers[0])
			e.r.Pop(e.layers[2])
			if e.r.Focus() != e.btns[1] {
				e.r.SetFocus(e.other)
				return
			}
			e.r.Pop(e.layers[1])
		}, "Main"},
		{"overlay between layers is skipped", func(e *env) {
			layer(e, "B", true)
			e.btns[0].Focus()
			ov := &Layer{Widget: NewLabel("toast"), Pos: gfx.Point{X: 5, Y: 5}, Overlay: true}
			e.r.Push(ov)
			layer(e, "A", true)
			e.btns[1].Focus()
			e.r.Pop(e.layers[0])
			e.r.Pop(ov)
			e.r.Pop(e.layers[1])
		}, "Main"},
		{"saved widget removed", func(e *env) {
			layer(e, "A", true)
			e.btns[0].Focus()
			e.col.Remove(e.main)
			e.r.Pop(e.layers[0])
		}, ""},
		{"saved widget disabled", func(e *env) {
			layer(e, "A", true)
			e.btns[0].Focus()
			e.main.SetDisabled(true)
			e.r.Pop(e.layers[0])
		}, ""},
		{"saved widget hidden", func(e *env) {
			layer(e, "A", true)
			e.main.SetHidden(true)
			e.r.Pop(e.layers[0])
		}, ""},
		{"dialog closed restores", func(e *env) {
			d := NewDialog("T", NewLabel("body"))
			e.r.ShowDialog(d)
			d.Close()
		}, "Main"},
		{"dialog focus cleared then closed", func(e *env) {
			d := NewDialog("T", NewLabel("body"))
			e.r.ShowDialog(d)
			e.r.SetFocus(nil)
			d.Close()
		}, ""},
		{"click on dialog body then close restores", func(e *env) {
			body := NewLabel("body")
			d := NewDialog("T", body)
			e.r.ShowDialog(d)
			e.r.Frame()
			br := body.WindowRect()
			click(e.r, br.X+2, br.Y+2)
			if e.r.Focus() != nil {
				e.r.SetFocus(e.other) // the click should clear it; fail below
			}
			d.Close()
		}, "Main"},
		{"popping a layer not shown does nothing", func(e *env) {
			e.r.Pop(&Layer{Widget: NewLabel("x")})
		}, "Main"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := &env{main: &focusProbe{Button: NewButton("Main", nil)}, other: NewButton("Other", nil)}
			e.col = Column(e.main, e.other)
			e.r, _ = newTestRoot(t, 400, 300, e.col)
			e.main.Focus()
			if e.r.Focus() != e.main || e.main.gains != 1 {
				t.Fatalf("setup: focus %T, %d focus events", e.r.Focus(), e.main.gains)
			}
			e.main.gains = 0
			tc.run(e)
			if len(e.r.Layers()) != 0 {
				t.Fatalf("%d layers left", len(e.r.Layers()))
			}
			focusedNow := e.r.Focus()
			got := ""
			if b, ok := focusedNow.(interface{ Text() string }); ok {
				got = b.Text()
			} else if focusedNow != nil {
				t.Fatalf("focus on %T", focusedNow)
			}
			if got != tc.want {
				t.Fatalf("focus on %q, want %q", got, tc.want)
			}
			// Main gets one blur per focus it had and, when it ends up
			// focused, exactly one more focus than blurs.
			wantDiff := 0
			if tc.want == "Main" {
				wantDiff = 1
			}
			if d := e.main.gains - (e.main.losses - 1); d != wantDiff {
				t.Errorf("Main got %d focus and %d blur events", e.main.gains, e.main.losses)
			}
			if focusedNow != nil && !focusedNow.WidgetBase().Focused() {
				t.Errorf("focused widget does not know it")
			}
			e.r.Frame()
			if n := focusedName(e.r.AccessTree("w")); n != tc.want {
				t.Errorf("accessibility focus %q, want %q", n, tc.want)
			}
		})
	}
}
