package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// Popovers and popup menus give the focus back through Root.Pop, so the
// saved widget gets it only when it can still take it and the user has
// not moved the focus elsewhere (issue #23, the #10 rules for layers).
func TestPopupFocus(t *testing.T) {
	type env struct {
		r     *Root
		main  *focusProbe
		other *Button
		inner *Button // the popover's content
		ran   []string
	}
	openPopover := func(t *testing.T, e *env) func() {
		e.inner = NewButton("Inner", nil)
		c := e.main.ShowPopover(e.inner, window.PopupBelow, nil)
		if e.r.Focus() != e.inner {
			t.Fatalf("popover did not take the focus: %T", e.r.Focus())
		}
		return c
	}
	items := func(e *env) []*MenuItem {
		act := func(s string) func() { return func() { e.ran = append(e.ran, s) } }
		return []*MenuItem{
			{Label: "Sub", Submenu: []*MenuItem{{Label: "Deep", Action: act("Deep")}}},
			{Label: "Plain", Action: act("Plain")},
		}
	}
	openMenu := func(t *testing.T, e *env) func() {
		c := e.r.PopupMenu(items(e), gfx.Point{X: 10, Y: 10}, nil)
		if _, ok := e.r.Focus().(*menu); !ok {
			t.Fatalf("menu did not take the focus: %T", e.r.Focus())
		}
		return c
	}
	outside := func(t *testing.T, e *env) {
		e.r.Frame()
		click(e.r, 395, 295)
	}
	tests := []struct {
		name string
		run  func(t *testing.T, e *env)
		want string
	}{
		{"popover close restores", func(t *testing.T, e *env) { openPopover(t, e)() }, "Main"},
		{"popover Escape restores", func(t *testing.T, e *env) {
			openPopover(t, e)
			press(e.r, window.KeyEscape, 0)
		}, "Main"},
		{"popover click outside restores", func(t *testing.T, e *env) {
			openPopover(t, e)
			outside(t, e)
		}, "Main"},
		{"popover focus cleared stays cleared", func(t *testing.T, e *env) {
			c := openPopover(t, e)
			e.r.SetFocus(nil)
			c()
		}, ""},
		{"popover focus moved out stays", func(t *testing.T, e *env) {
			c := openPopover(t, e)
			e.other.Focus()
			c()
		}, "Other"},
		{"popover saved widget disabled", func(t *testing.T, e *env) {
			c := openPopover(t, e)
			e.main.SetDisabled(true)
			c()
		}, ""},
		{"popover saved widget hidden", func(t *testing.T, e *env) {
			c := openPopover(t, e)
			e.main.SetHidden(true)
			c()
		}, ""},
		{"popover saved widget below a modal", func(t *testing.T, e *env) {
			c := openPopover(t, e)
			d := NewDialog("T", NewLabel("body"))
			e.r.ShowDialog(d)
			c()
			if f := e.r.Focus(); f != nil {
				t.Fatalf("closing the popover under a dialog focused %T", f)
			}
			e.r.Pop(d.layer)
		}, "Main"},
		{"menu close restores", func(t *testing.T, e *env) { openMenu(t, e)() }, "Main"},
		{"menu Escape restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyEscape, 0)
		}, "Main"},
		{"menu item activated restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyEnter, 0)
			if len(e.ran) != 1 || e.ran[0] != "Plain" {
				t.Fatalf("actions run: %v", e.ran)
			}
		}, "Main"},
		{"menu click outside restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			outside(t, e)
		}, "Main"},
		{"nested menu Escape twice restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyRight, 0)
			if len(e.r.Layers()) != 2 {
				t.Fatalf("%d layers, want the submenu open", len(e.r.Layers()))
			}
			press(e.r, window.KeyEscape, 0)
			if m, ok := e.r.Focus().(*menu); !ok || m.parent != nil {
				t.Fatalf("Escape in submenu left focus on %T", e.r.Focus())
			}
			press(e.r, window.KeyEscape, 0)
		}, "Main"},
		{"nested menu item activated restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyRight, 0)
			press(e.r, window.KeyEnter, 0)
			if len(e.ran) != 1 || e.ran[0] != "Deep" {
				t.Fatalf("actions run: %v", e.ran)
			}
		}, "Main"},
		{"nested menu click outside restores", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyRight, 0)
			outside(t, e)
		}, "Main"},
		{"menu saved widget disabled", func(t *testing.T, e *env) {
			openMenu(t, e)
			e.main.SetDisabled(true)
			press(e.r, window.KeyEscape, 0)
		}, ""},
		{"nested menu saved widget hidden", func(t *testing.T, e *env) {
			openMenu(t, e)
			press(e.r, window.KeyDown, 0)
			press(e.r, window.KeyRight, 0)
			e.main.SetHidden(true)
			press(e.r, window.KeyEnter, 0)
		}, ""},
		{"menu focus cleared stays cleared", func(t *testing.T, e *env) {
			c := openMenu(t, e)
			e.r.SetFocus(nil)
			c()
		}, ""},
		{"menu focus moved out stays", func(t *testing.T, e *env) {
			c := openMenu(t, e)
			e.other.Focus()
			c()
		}, "Other"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := &env{main: &focusProbe{Button: NewButton("Main", nil)}, other: NewButton("Other", nil)}
			e.r, _ = newTestRoot(t, 400, 300, Column(e.main, e.other))
			e.main.Focus()
			e.main.gains = 0
			tc.run(t, e)
			if n := len(e.r.Layers()); n != 0 {
				t.Fatalf("%d layers left", n)
			}
			got := ""
			if b, ok := e.r.Focus().(interface{ Text() string }); ok {
				got = b.Text()
			} else if e.r.Focus() != nil {
				t.Fatalf("focus on %T", e.r.Focus())
			}
			if got != tc.want {
				t.Fatalf("focus on %q, want %q", got, tc.want)
			}
			wantDiff := 0
			if tc.want == "Main" {
				wantDiff = 1
			}
			if d := e.main.gains - (e.main.losses - 1); d != wantDiff {
				t.Errorf("Main got %d focus and %d blur events", e.main.gains, e.main.losses)
			}
			e.r.Frame()
			if n := focusedName(e.r.AccessTree("w")); n != tc.want {
				t.Errorf("accessibility focus %q, want %q", n, tc.want)
			}
		})
	}
}
