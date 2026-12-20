package main

import (
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/widget"
)

// taskBoxes returns the task boxes under w, in order.
func taskBoxes(w widget.Widget) []*widget.Checkbox {
	var out []*widget.Checkbox
	if b, ok := w.(*widget.Checkbox); ok {
		out = append(out, b)
	}
	for _, k := range w.WidgetBase().Children() {
		out = append(out, taskBoxes(k)...)
	}
	return out
}

func tick(t *testing.T, a *App, i int, on bool) {
	t.Helper()
	boxes := taskBoxes(a.preview)
	if i >= len(boxes) {
		t.Fatalf("the preview has %d task boxes, want box %d", len(boxes), i)
	}
	boxes[i].SetChecked(on)
	boxes[i].OnChange(on)
}

// Ticking a task box while the preview still shows the source from
// before the last edit (it follows 120 ms after typing) must change
// that task in the editor's text, not whatever is at the old offset
// (#258).
func TestIssue258StaleTaskTick(t *testing.T) {
	for _, c := range []struct {
		name, src string
		edit      func(a *App)
		box       int
		want      string
	}{
		{"in step", "- [ ] milk\n", func(*App) {}, 0, "- [x] milk\n"},
		{"text put before", "- [ ] milk\n", func(a *App) { a.editor.Replace(0, 0, "Shopping\n") }, 0,
			"Shopping\n- [x] milk\n"},
		{"text cut before", "Shopping list\n\n- [ ] milk\n", func(a *App) { a.editor.Replace(0, 9, "") }, 0,
			"list\n\n- [x] milk\n"},
		{"text put after", "- [ ] milk\n- [ ] eggs\n", func(a *App) { a.editor.Replace(22, 22, "- [ ] tea\n") }, 0,
			"- [x] milk\n- [ ] eggs\n- [ ] tea\n"},
		{"task put between", "- [ ] a\n- [ ] b\n", func(a *App) { a.editor.Replace(8, 8, "- [ ] new\n") }, 1,
			"- [ ] a\n- [ ] new\n- [x] b\n"},
		{"earlier task ticked in the editor", "- [ ] a\n- [ ] b\n", func(a *App) { a.editor.Replace(3, 4, "x") }, 1,
			"- [x] a\n- [x] b\n"},
		// The task's own line changed: the tick is dropped.
		{"its line edited", "- [ ] milk\n", func(a *App) { a.editor.Replace(10, 10, " and eggs") }, 0,
			"- [ ] milk and eggs\n"},
		{"its line removed", "intro\n- [ ] milk\n", func(a *App) { a.editor.Replace(6, 17, "") }, 0, "intro\n"},
		{"all replaced", "- [ ] milk\n", func(a *App) { a.editor.Replace(0, 11, "other text, longer than before\n") }, 0,
			"other text, longer than before\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, _ := newTestApp(t, map[string]string{"A.md": c.src})
			a.open("A.md")
			c.edit(a)
			tick(t, a, c.box, true)
			if got := a.editor.Text(); got != c.want {
				t.Fatalf("editor after ticking: %q, want %q", got, c.want)
			}
			// The preview catches up with the editor, ticked or not.
			time.Sleep(150 * time.Millisecond)
			a.root.Frame()
			if got := a.preview.Markdown(); got != c.want {
				t.Fatalf("preview after the pause: %q, want %q", got, c.want)
			}
		})
	}
}

// Two ticks before the preview catches up both land.
func TestIssue258TwoStaleTicks(t *testing.T) {
	a, _ := newTestApp(t, map[string]string{"A.md": "- [ ] a\n- [x] b\n"})
	a.open("A.md")
	a.editor.Replace(0, 0, "# List\n\n")
	tick(t, a, 0, true)
	tick(t, a, 1, false)
	if got, want := a.editor.Text(), "# List\n\n- [x] a\n- [ ] b\n"; got != want {
		t.Fatalf("editor after two ticks: %q, want %q", got, want)
	}
}

func TestRebase(t *testing.T) {
	for _, c := range []struct {
		cur, before, after string
		n, at              int
		ok                 bool
	}{
		{"- [ ] a\n", "- [", "] a\n", 1, 3, true},
		{"x\n- [ ] a\n", "- [", "] a\n", 1, 5, true},
		{"- [ ] a\nmore", "- [", "] a\n", 1, 3, true},
		{"- [ ] a", "- [", "] a", 1, 3, true},
		{"- [ ] a", "- [", "] a\n", 1, 3, true}, // the text after its line went
		{"- [ ] ab\n", "- [", "] a\n", 1, 0, false},
		{"x- [ ] a\n", "- [", "] a\n", 1, 0, false}, // its line now starts differently
		{"- [abc] a\n", "- [", "] a\n", 1, 0, false},
		{"- [] a\n", "- [", "] a\n", 1, 0, false},
		{"", "- [", "] a\n", 1, 0, false},
		{"] a\n", "- [", "] a\n", 1, 0, false},
		{"- [", "- [", "] a\n", 1, 0, false},
		{"abc", "", "", 3, 0, true},
		{"abcd", "", "", 3, 0, false}, // its line grew
		{"abc\nd", "", "", 3, 0, true},
		{"ab", "", "", 3, 0, false},
		// The same line twice: the first that fits.
		{"- [ ] a\n- [ ] a\n", "- [", "] a\n", 1, 3, true},
	} {
		at, ok := rebase(c.cur, c.before, c.after, c.n)
		if at != c.at || ok != c.ok {
			t.Errorf("rebase(%q, %q, %q, %d) = %d, %v; want %d, %v", c.cur, c.before, c.after, c.n, at, ok, c.at, c.ok)
		}
	}
}
