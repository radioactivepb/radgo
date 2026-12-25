package widget_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	. "git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// sameAfterFontChange runs open twice, with larger fonts and controls
// set before and after it opens what it opens, and compares what report
// says about the two windows.
func sameAfterFontChange(t *testing.T, open func(h *widgettest.Harness), report func(h *widgettest.Harness) string) {
	t.Helper()
	run := func(changeFirst bool) string {
		h := widgettest.New(t, nil, nil)
		change := func() {
			th := *h.Root().Theme()
			th.FontSize, th.ControlHeight = 22, 48
			h.Root().SetTheme(&th)
			h.Advance(time.Second)
		}
		if changeFirst {
			change()
		}
		open(h)
		if !changeFirst {
			change()
		}
		return report(h)
	}
	after, fresh := run(false), run(true)
	t.Log(fresh)
	if after != fresh || fresh == "" {
		t.Errorf("after a font change %s, opened afresh %s", after, fresh)
	}
}

// boundsOf lists where the accessibility nodes named name are.
func boundsOf(h *widgettest.Harness, names ...string) string {
	var out []string
	for _, n := range h.Tree().Nodes {
		for _, name := range names {
			if n.Name == name {
				out = append(out, fmt.Sprintf("%s %.0f", name, n.Bounds))
			}
		}
	}
	slices.Sort(out) // the tree's nodes are in no order
	return strings.Join(out, ", ")
}

func TestCompletionRowsFollowFont(t *testing.T) {
	sameAfterFontChange(t, func(h *widgettest.Harness) {
		c := NewCodeEditor()
		c.SetText("fo\nbar\n")
		h.Root().SetContent(c)
		h.Frame()
		h.Root().SetFocus(c)
		h.Press(window.KeyEnd, 0)
		c.ShowCompletions(2, []CompletionItem{{Label: "foo"}, {Label: "format"}, {Label: "for"}})
		h.Frame()
	}, func(h *widgettest.Harness) string { return boundsOf(h, "foo", "format", "for") })
}

func TestPopupsFollowFont(t *testing.T) {
	filler := func() Widget { return NewLabel("above") }
	t.Run("date picker", func(t *testing.T) {
		sameAfterFontChange(t, func(h *widgettest.Harness) {
			d := NewDatePicker(time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC), nil)
			h.Root().SetContent(Column(filler(), d))
			h.Frame()
			d.Open()
			h.Frame()
		}, func(h *widgettest.Harness) string { return boundsOf(h, "February 2026") })
	})
	t.Run("menu bar and submenu", func(t *testing.T) {
		sameAfterFontChange(t, func(h *widgettest.Harness) {
			bar := NewMenuBar()
			bar.AddMenu("First menu", &MenuItem{Label: "one"})
			bar.AddMenu("Second", &MenuItem{Label: "two"},
				&MenuItem{Label: "more", Submenu: []*MenuItem{{Label: "inner"}}})
			h.Root().SetContent(Column(bar))
			h.Frame()
			click := func(name string) {
				for _, n := range h.Tree().Nodes {
					if n.Name == name {
						h.Click(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
						return
					}
				}
				t.Fatalf("no %q", name)
			}
			click("Second")
			click("more")
		}, func(h *widgettest.Harness) string { return boundsOf(h, "two", "inner") })
	})
	t.Run("dropdown", func(t *testing.T) {
		sameAfterFontChange(t, func(h *widgettest.Harness) {
			opts := make([]string, 60)
			for i := range opts {
				opts[i] = fmt.Sprintf("option %d", i)
			}
			d := NewDropdown(opts, 40, nil)
			h.Root().SetContent(Column(filler(), d))
			h.Frame()
			h.Root().SetFocus(d)
			h.Press(window.KeySpace, 0)
		}, func(h *widgettest.Harness) string {
			// The highlighted option is still in the list's view.
			return boundsOf(h, "option 40")
		})
	})
}
