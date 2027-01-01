package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

func build(r *widget.Root) widget.Widget {
	var data *sheet
	var ids []int
	var active *widget.Task
	var sequence int
	var loading bool
	status := widget.NewStatusBar()
	table := widget.NewTable(nil, 0, func(row, col int) string { return data.rows[ids[row]][col] })
	table.ColumnMenu = true
	table.ReorderColumns = true
	scroll := widget.NewScrollView(table)
	scroll.SetAxes(true, false)
	var search *widget.SearchField

	// Only the newest task can publish results to the window.
	run := func(label string, work func(context.Context) error, done func()) {
		sequence++
		ticket := sequence
		if active != nil {
			active.Cancel()
		}
		status.SetText(label + "…")
		active = r.Go(context.Background(), func(ctx context.Context, _ func(widget.TaskProgress)) error { return work(ctx) }, &widget.TaskOptions{Name: label, OnDone: func(err error) {
			if ticket != sequence {
				return
			}
			active = nil
			if err != nil {
				loading = false
				status.SetText("Could not complete operation")
				r.Alert(label, err.Error(), nil)
				return
			}
			done()
		}})
	}
	refresh := func(q string) {
		if loading || data == nil {
			return
		}
		s := data
		col, asc := table.SortColumn()
		start := time.Now()
		var result []int
		run("Updating rows", func(ctx context.Context) error { result = s.view(ctx, q, col, asc); return ctx.Err() }, func() {
			table.List().SetSelected(nil)
			ids = result
			table.SetCount(len(ids))
			table.Refresh()
			if len(ids) > 0 {
				table.List().ScrollToRow(0)
			}
			status.SetText(fmt.Sprintf("%s     |     %d of %d rows     |     %d columns     |     View updated in %d ms", s.name, len(ids), len(s.rows), len(s.header), time.Since(start).Milliseconds()))
		})
	}
	search = widget.NewSearchField("Filter all columns", refresh)
	table.OnSort = func(col int, asc bool) { table.SetSortColumn(col, asc); refresh(search.Text()) }
	load := func(path string, n int) {
		loading = true
		var next *sheet
		run("Loading table", func(ctx context.Context) error {
			if path == "" {
				next = sample(n)
				return nil
			}
			var err error
			next, err = read(ctx, path)
			return err
		}, func() {
			loading = false
			table.List().SetSelected(nil)
			table.SetCount(0)
			data = next
			ids = nil
			cols := make([]widget.TableColumn, len(data.header))
			order := make([]int, len(cols))
			for i, title := range data.header {
				cols[i] = widget.TableColumn{Title: title, MinWidth: 90}
				order[i] = i
			}
			table.Columns = cols
			table.MinW = float64(160 * len(cols))
			table.SetColumnOrder(order)
			table.SetSortColumn(-1, true)
			table.Relayout()
			search.SetText("")
			refresh("")
		})
	}
	open := widget.NewAction("file.open", "Open CSV / TSV", func() {
		r.ShowFileDialog(window.FileDialog{Title: "Open CSV or TSV"}, func(e window.FileDialogEvent) {
			if e.Err != nil && e.Err != window.ErrDialogCancelled {
				r.Alert("Open", e.Err.Error(), nil)
			}
			if len(e.Paths) > 0 {
				load(e.Paths[0], 0)
			}
		})
	})
	open.SetShortcuts("Primary+O")
	focus := widget.NewAction("view.filter", "Filter", search.Focus)
	focus.SetShortcuts("Primary+F")
	r.AddActions(open, focus)
	table.List().OnActivate = func(i int) {
		var lines []string
		for j, v := range data.rows[ids[i]] {
			lines = append(lines, data.header[j]+"    "+v)
		}
		r.Alert(fmt.Sprintf("Record %d", ids[i]+1), strings.Join(lines, "\n"), nil)
	}
	bar := widget.NewToolbar(open.ToolButton(), widget.NewButton("100k sample", func() { load("", 100000) }), widget.NewSeparator(), widget.Grow(search, 1))
	r.Post(func() {
		path := ""
		if len(os.Args) > 1 {
			path = os.Args[1]
		}
		load(path, 250)
	})
	return widget.Column(bar, widget.Grow(scroll, 1), status)
}

func main() {
	if err := widget.RunApp(context.Background(), &widget.AppOptions{Window: window.Options{Title: "RadTable", Width: 1080, Height: 700}}, build); err != nil {
		log.Fatal(err)
	}
}
