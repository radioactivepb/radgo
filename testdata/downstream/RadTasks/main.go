package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func (s *store) build(r *widget.Root) widget.Widget {
	input := widget.NewTextField("Add a task and press Enter")
	search := widget.NewSearchField("Search tasks", nil)
	states := []string{"All", "Open", "Done"}
	tabs := widget.NewSegmentedControl(nil, states...)
	tabs.Select(0)
	status := widget.NewStatusBar()
	var rows []task
	grid := widget.NewTable([]widget.TableColumn{{Title: "Status", Width: 110}, {Title: "Task"}}, 0, func(i, j int) string {
		if j == 0 {
			return rows[i].state()
		}
		return rows[i].Title
	})
	problem := func(err error) bool {
		if err != nil {
			r.Alert("RadTasks", err.Error(), nil)
			return true
		}
		return false
	}
	refresh := func() {
		items, err := s.list(states[tabs.Selected()], search.Text())
		if problem(err) {
			return
		}
		grid.List().SetSelected(nil)
		rows = items
		grid.SetCount(len(rows))
		grid.Refresh()
		status.SetText(fmt.Sprintf("%d shown    ·    Double-click a task to complete or reopen it", len(rows)))
	}
	tabs.OnChange = func(int) { refresh() }
	search.OnSearch = func(string) { refresh() }
	add := func() {
		if problem(s.save(task{Title: input.Text()})) {
			return
		}
		input.SetText("")
		search.SetText("")
		tabs.Select(0)
		refresh()
		if len(rows) > 0 {
			grid.List().ScrollToRow(0)
		}
		input.Focus()
	}
	input.OnSubmit = func(string) { add() }
	selected := func(fn func(task)) func() {
		return func() {
			i := grid.List().SelectedIndex()
			if i < 0 || i >= len(rows) {
				r.Alert("Select a task", "Choose a row first.", nil)
				return
			}
			fn(rows[i])
		}
	}
	update := func(t task) {
		if !problem(s.save(t)) {
			refresh()
		}
	}
	toggle := func(t task) { t.Done = !t.Done; update(t) }
	grid.List().OnActivate = func(i int) { toggle(rows[i]) }
	rename := selected(func(t task) {
		r.Prompt("Rename task", "Title", t.Title, "Save", func(title string, ok bool) {
			if ok {
				t.Title = title
				update(t)
			}
		})
	})
	remove := selected(func(t task) {
		r.Confirm("Delete task?", t.Title, "Delete", "Cancel", func(ok bool) {
			if ok && !problem(s.remove(t.ID)) {
				refresh()
			}
		})
	})
	r.Post(func() { refresh(); input.Focus() })
	return widget.Column(widget.NewToolbar(widget.Grow(input, 1), widget.NewPrimaryButton("Add", add)), widget.NewToolbar(tabs, widget.Grow(search, 1)), widget.Grow(grid, 1), widget.NewToolbar(widget.NewButton("Complete / reopen", selected(toggle)), widget.NewButton("Rename", rename), widget.NewSpacer(), widget.NewButton("Delete", remove)), status)
}
func run() error {
	path := flag.String("db", "", "Path to a RadTasks database")
	flag.Parse()
	if *path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(dir, "RadTasks")
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		*path = filepath.Join(dir, "tasks.db")
	}
	s, err := open(*path)
	if err != nil {
		return err
	}
	defer s.Close()
	return widget.RunApp(context.Background(), &widget.AppOptions{Window: window.Options{Title: "RadTasks", Width: 720, Height: 560}}, s.build)
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
