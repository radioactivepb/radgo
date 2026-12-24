// Command lists shows two long lists side by side: one that draws its rows
// from their text, with section headers, and one whose rows are widgets, a
// text, a check box and a button each. Step 48c of radui/a11y/VOICEOVER_CHECKLIST.md
// goes through it with a screen reader.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func main() {
	n := flag.Int("rows", 500, "rows in each list")
	flag.Parse()
	err := widget.RunApp(context.Background(), &widget.AppOptions{
		Window: window.Options{Title: "Lists", Width: 640, Height: 480},
	}, func(*widget.Root) widget.Widget { return newView(*n) })
	if err != nil {
		log.Fatal(err)
	}
}

// taskRow is a row of the list of widgets.
type taskRow struct {
	*widget.Flex
	name *widget.Label
	done *widget.Checkbox
	edit *widget.Button
}

func newView(n int) widget.Widget {
	status := widget.NewLabel("Ready")

	lines := widget.NewList(n, func(i int) string {
		if i%100 == 0 {
			return fmt.Sprintf("Section %d", i/100+1)
		}
		return fmt.Sprintf("Line %d", i+1)
	})
	var heads []int
	for i := 0; i < n; i += 100 {
		heads = append(heads, i)
	}
	lines.SetSectionHeaders(heads)
	lines.Label = "Lines"
	lines.OnSelect = func() { status.SetText(fmt.Sprintf("Line %d selected", lines.SelectedIndex()+1)) }

	done := make([]bool, n)
	tasks := widget.NewList(n, func(i int) string { return fmt.Sprintf("Task %d", i+1) })
	tasks.Row = func(i int, reuse widget.Widget) widget.Widget {
		r, ok := reuse.(*taskRow)
		if !ok {
			r = &taskRow{name: widget.NewLabel(""), done: widget.NewCheckbox("", nil), edit: widget.NewButton("Edit", nil)}
			r.Flex = widget.Row(widget.Grow(r.name, 1), r.done, r.edit)
			r.done.SetLabel("Done")
		}
		r.name.SetText(fmt.Sprintf("Task %d", i+1))
		r.done.SetChecked(done[i])
		r.done.OnChange = func(on bool) {
			done[i] = on
			status.SetText(fmt.Sprintf("Task %d: %v", i+1, on))
		}
		r.edit.OnClick = func() { status.SetText(fmt.Sprintf("Edit task %d", i+1)) }
		return r
	}
	tasks.Label = "Tasks"
	tasks.OnSelect = func() { status.SetText(fmt.Sprintf("Task %d selected", tasks.SelectedIndex()+1)) }

	return widget.Column(
		widget.Grow(widget.Row(widget.Grow(lines, 1), widget.Grow(tasks, 1)), 1),
		status,
	).WithPadding(widget.Pad(16))
}
