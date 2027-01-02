package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/chart"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

func demoList(g *gallery) widget.Widget {
	row := func(i int) string { return fmt.Sprintf("Row %d", i+1) }
	list := widget.NewList(10_000, row)
	list.OnSelect = func() { g.say("Selected " + row(list.SelectedIndex())) }
	list.OnActivate = func(i int) { g.say("Opened " + row(i)) }
	list.Label = "Rows"
	list.MinH, list.MaxH = 150, 150
	return list
}

func demoListOf(g *gallery) widget.Widget {
	type city struct {
		name    string
		country string
	}
	cities := []city{{"Kyoto", "Japan"}, {"Lima", "Peru"}, {"Oslo", "Norway"}, {"Quito", "Ecuador"}}
	list := widget.NewListOf(cities, func(c city) string { return c.name + ", " + c.country })
	list.OnSelect = func() {
		if c, ok := list.SelectedItem(); ok {
			g.say(c.name)
		}
	}
	reverse := widget.NewButton("Reverse the order", func() {
		slices.Reverse(cities)
		list.SetItems(cities) // the same city stays selected
	})
	reverse.AlignSelf = widget.AlignStart
	list.Label = "Cities"
	list.MinH, list.MaxH = 120, 120
	return widget.Column(list, reverse)
}

func demoGridView(g *gallery) widget.Widget {
	grid := widget.NewGridView(200, func(i int) string { return fmt.Sprintf("Photo %d", i+1) })
	grid.Icon = func(i int) widget.Icon { return icon.Image }
	grid.OnActivate = func(i int) { g.say(fmt.Sprintf("Opened photo %d", i+1)) }
	grid.Label = "Photos"
	grid.MinH, grid.MaxH = 180, 180
	return grid
}

func demoTable(g *gallery) widget.Widget {
	type file struct {
		name string
		size int
	}
	files := []file{{"notes.txt", 2}, {"photo.jpg", 2400}, {"plan.md", 14}, {"song.opus", 3100}}
	table := widget.NewTable([]widget.TableColumn{
		{Title: "Name"},
		{Title: "Size (kB)", Width: 110, Align: text.AlignEnd},
	}, len(files), func(row, col int) string {
		if col == 0 {
			return files[row].name
		}
		return fmt.Sprint(files[row].size)
	})
	table.ReorderColumns = true
	table.OnSort = func(col int, ascending bool) {
		slices.SortFunc(files, func(a, b file) int {
			c := strings.Compare(a.name, b.name)
			if col == 1 {
				c = cmp.Compare(a.size, b.size)
			}
			if !ascending {
				c = -c
			}
			return c
		})
		table.Refresh()
	}
	table.Label = "Files"
	table.MinH, table.MaxH = 150, 150
	return table
}

func demoTableOf(g *gallery) widget.Widget {
	type task struct {
		id   int
		what string
		done bool
	}
	tasks := []task{{1, "Write the notes", true}, {2, "Review them", false}, {3, "Send them", false}}
	table := widget.NewTableOf(
		[]widget.TableColumn{{Title: "Task"}, {Title: "State", Width: 90}},
		func(t task) int { return t.id }, // what keeps a row selected
		func(t task, col int) string {
			if col == 0 {
				return t.what
			}
			return map[bool]string{true: "Done", false: "Open"}[t.done]
		},
	)
	table.SetItems(tasks)
	table.Label = "Tasks"
	table.MinH, table.MaxH = 130, 130
	return table
}

func demoTree(g *gallery) widget.Widget {
	folders := map[string][]string{
		"project": {"cmd", "docs", "go.mod"},
		"cmd":     {"main.go", "flags.go"},
		"docs":    {"guide.md"},
	}
	tree := widget.NewTree([]string{"project"},
		func(name string) []string { return folders[name] },
		func(name string) string { return name })
	tree.Checkable = true
	tree.SetExpanded("project", true)
	tree.SetExpanded("cmd", true)
	tree.SetChecked("main.go", true) // so cmd and project are mixed
	tree.OnCheck = func(name string, on bool) { g.say(fmt.Sprintf("%s: %v", name, on)) }
	tree.Label = "Files to include"
	tree.MinH, tree.MaxH = 180, 180
	return tree
}

func demoTreeTable(g *gallery) widget.Widget {
	parts := map[string][]string{
		"Bicycle": {"Frame", "Wheel"},
		"Wheel":   {"Rim", "Spoke", "Tyre"},
	}
	grams := map[string]int{"Bicycle": 11200, "Frame": 2100, "Wheel": 1800, "Rim": 480, "Spoke": 6, "Tyre": 280}
	table := widget.NewTreeTable(
		[]widget.TableColumn{{Title: "Part"}, {Title: "Grams", Width: 90, Align: text.AlignEnd}},
		[]string{"Bicycle"},
		func(part string) []string { return parts[part] },
		func(part string, col int) string {
			if col == 0 {
				return part
			}
			return fmt.Sprint(grams[part])
		},
	)
	table.Tree().SetExpanded("Bicycle", true)
	table.Label = "Parts"
	table.MinH, table.MaxH = 160, 160
	return table
}

func demoLineChart(g *gallery) widget.Widget {
	in := chart.NewSeries("In", nil)
	out := chart.NewSeries("Out", nil)
	for i := range 60 {
		x := float64(i)
		in.Append(x, 40+25*math.Sin(x/8))
		out.Append(x, 20+10*math.Cos(x/5))
	}
	lines := chart.NewLineChart(in, out)
	lines.SetDescription("Traffic in and out")
	lines.MinH = 180
	return lines
}

func demoBarDonut(g *gallery) widget.Widget {
	bars := chart.NewBarChart([]string{"Q1", "Q2", "Q3", "Q4"},
		chart.BarSeries{Name: "2025", Values: []float64{12, 18, 15, 22}},
		chart.BarSeries{Name: "2026", Values: []float64{16, 21, 24, 27}},
	)
	bars.SetDescription("Sales by quarter")
	bars.Grow = 1

	donut := chart.NewDonut(
		chart.Slice{Label: "Video", Value: 48},
		chart.Slice{Label: "Pictures", Value: 31},
		chart.Slice{Label: "Other files", Value: 21},
	)
	donut.SetCenterText("64 GB")
	donut.SetDescription("What fills the disk")

	row := widget.Row(bars, donut)
	row.MinH = 200
	return row
}

func demoGauge(g *gallery) widget.Widget {
	gauge := chart.NewGauge(0, 100, 72)
	gauge.Label = "Disk used"
	gauge.SetThresholds([]chart.Threshold{{From: 90, Level: chart.LevelDanger, Label: "Full"}})

	load := chart.NewSeries("Load", nil)
	for i := range 40 {
		load.Append(float64(i), 3+math.Sin(float64(i)/3)+math.Sin(float64(i)/7))
	}
	spark := chart.NewSparkline(load)
	spark.Label = "Load over the last minute"
	spark.Grow = 1
	return widget.Row(gauge, spark)
}
